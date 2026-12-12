package stories

import (
	"math"
	"slices"
	"strings"
	"time"
)

// Evidence is an inspectable similarity score, not a probability that the
// reports are true or independent. Components are normalized to 0–100 before weighting.
type Evidence struct {
	Concepts    *[2]ConceptEvidence `json:"concepts,omitempty"`
	Rejection   string              `json:"rejection,omitempty"`
	Score       int                 `json:"score"`
	Title       int                 `json:"title_similarity"`
	Phrase      int                 `json:"phrase_similarity"`
	Name        int                 `json:"name_similarity"`
	Description int                 `json:"description_similarity"`
	Time        int                 `json:"time_similarity"`
	Signature   string              `json:"event_signature,omitempty"`
	SameURL     bool                `json:"same_permalink"`
	Anchors     []string            `json:"shared_name_hints,omitempty"`
	Terms       []string            `json:"shared_terms,omitempty"`
	Phrases     []string            `json:"shared_phrases,omitempty"`
}

// Weights are quantized once so scoring and tie breaks never depend on map
// iteration order. Boilerplate shared by most titles contributes very little.
func titleWeights(docs []document) map[string]int {
	weights := map[string]int{}
	for i := range docs {
		for _, term := range docs[i].title {
			weights[term]++
		}
	}
	for term, n := range weights {
		weights[term] = 1 + int(4*math.Log2(float64(len(docs)+1)/float64(n+1)))
	}
	return weights
}

// overlap walks sorted sets without allocating a per-pair intersection.
func overlap(a, b []string, weights map[string]int, shared *[]string) (count, weight int) {
	for len(a) > 0 && len(b) > 0 {
		switch {
		case a[0] < b[0]:
			a = a[1:]
		case a[0] > b[0]:
			b = b[1:]
		default:
			count++
			weight += weights[a[0]]
			if shared != nil {
				*shared = append(*shared, a[0])
			}
			a = a[1:]
			b = b[1:]
		}
	}
	return count, weight
}

func dice(common, total int) int {
	if total == 0 {
		return 0
	}
	return (200*common + total/2) / total
}

func (e *Evidence) accepted() bool {
	return e.Rejection == "" && (e.Score >= MinScore || e.Signature != "")
}

// A rejected pair may still have high textual similarity. Only the optional
// review pass needs a raw score after a veto; never use it to merge groups.
func similarity(a, b *document, window time.Duration, weights map[string]int, explain bool) Evidence {
	var e Evidence
	gap := a.Article.Published.Sub(b.Article.Published).Abs()
	if gap > window {
		return e
	}
	e.Rejection = conflict(a, b)
	if explain && a.hint != nil && b.hint != nil {
		e.Concepts = &[2]ConceptEvidence{a.hint.ConceptEvidence, b.hint.ConceptEvidence}
	}
	if !explain && e.Rejection != "" {
		return e
	}
	var terms, phrases *[]string
	if explain {
		terms, phrases = &e.Terms, &e.Phrases
	}
	common, weight := overlap(a.title, b.title, weights, terms)
	e.SameURL = a.permalink != "" && a.permalink == b.permalink
	if e.SameURL && common > 0 {
		e.Score = 100
		return e
	}
	if common < 2 {
		return e
	}
	e.Title = dice(weight, a.titleWeight+b.titleWeight)
	if e.Rejection == "" && conflictingNames(a, b, common) && (gap > 24*time.Hour || !sharedNameDeath(a, b)) {
		e.Rejection = "different names in the same headline template"
	}
	weakTitle := e.Title < 35 && (gap > 24*time.Hour || len(a.events) == 0 || len(b.events) == 0)
	semantic := gap <= 24*time.Hour && e.Rejection == "" && vocabularyMatch(a, b)
	if !explain && (e.Rejection != "" || weakTitle && !semantic) {
		return Evidence{}
	}
	pairs, _ := overlap(a.phrases, b.phrases, nil, phrases)
	desc, _ := overlap(a.description, b.description, nil, nil)
	names, _ := overlap(a.names, b.names, nil, nil)
	if explain {
		overlap(a.anchors, b.anchors, nil, &e.Anchors)
	}
	if gap <= 24*time.Hour && e.Rejection == "" {
		e.Signature = eventSignature(a, b, pairs)
		if e.Signature == "" && semantic {
			e.Signature = "shared concept, name and context"
		}
	}
	if e.Rejection == "" && e.Signature == "" {
		switch {
		case weakTitle:
			e.Rejection = "weak title overlap"
		case desc < 3 && divergingDetails(a, b, common, e.Title):
			e.Rejection = "different details around a shared subject"
		case common < 3 && (pairs == 0 || desc < 3), common < 4 && pairs == 0 && desc < 3:
			e.Rejection = "insufficient shared context"
		}
	}
	e.Phrase = min(100, pairs*50)
	e.Description = dice(desc, len(a.description)+len(b.description))
	e.Name = dice(names, len(a.names)+len(b.names))
	e.Time = int(100 * (1 - float64(gap)/float64(window)))
	// Omit unavailable signals rather than treating a missing description or
	// missing names as disagreement.
	total := 45 + 15 + 10
	if len(a.description) > 0 && len(b.description) > 0 {
		total += 20
	}
	if len(a.names) > 0 && len(b.names) > 0 {
		total += 10
	}
	e.Score = (45*e.Title + 15*e.Phrase + 10*e.Name + 20*e.Description + 10*e.Time + total/2) / total
	if e.Rejection == "" && e.Score >= MinScore {
		// Matching dates alone are not coverage, even for near-identical digests.
		var shared []string
		overlap(a.title, b.title, nil, &shared)
		if !slices.ContainsFunc(shared, func(term string) bool { return !calendarTerm(term) }) {
			e.Rejection = "only calendar terms in common"
		}
	}
	if e.Rejection == "" && e.Signature == "" && e.Score < MinScore {
		e.Rejection = "below score threshold"
	}
	return e
}

func conflict(a, b *document) string {
	if a.hint != nil && b.hint != nil {
		if a.hint.Concept != b.hint.Concept {
			return "different event concepts"
		}
		if a.hint.Assertion != b.hint.Assertion {
			return "incompatible event assertions"
		}
	}
	if a.negative != b.negative {
		return "different polarity"
	}
	if a.directions.conflicts(b.directions) {
		return "opposing actions"
	}
	if a.subject != "" && b.subject != "" && a.subject != b.subject {
		return "different headline actors"
	}
	if len(a.identifiers) > 0 && len(b.identifiers) > 0 {
		n, _ := overlap(a.identifiers, b.identifiers, nil, nil)
		if n < min(len(a.identifiers), len(b.identifiers)) {
			return "conflicting dates, numbers or versions"
		}
	}
	return ""
}

// Two reports can repeat an entire subject verbatim while the remaining
// words describe separate developments. Use both weighted and unweighted
// overlap because IDF can overvalue rare words in small editions.
func divergingDetails(a, b *document, common, titleScore int) bool {
	if common == len(a.title) || common == len(b.title) {
		return false
	}
	return titleScore < 70 && dice(common, len(a.title)+len(b.title)) < 75 || changedModifier(a, b, common)
}

// Detect a single substitution before the same word, for instance
// “butterfly exhibit” versus “photography exhibit”.
func changedModifier(a, b *document, common int) bool {
	if len(a.title) != common+1 || len(b.title) != common+1 {
		return false
	}
	for _, phrase := range a.phrases {
		left, right, _ := strings.Cut(phrase, " ")
		if !slices.Contains(a.title, right) || slices.Contains(b.title, left) {
			continue
		}
		for _, term := range b.title {
			if !slices.Contains(a.title, term) && slices.Contains(b.phrases, term+" "+right) {
				return true
			}
		}
	}
	return false
}

// A recurring template can score nearly perfectly even though the only
// changed wording identifies a different city, person or organization.
func conflictingNames(a, b *document, common int) bool {
	if len(a.title) == common || len(b.title) == common || len(a.title) > common+2 || len(b.title) > common+2 {
		return false
	}
	unmatched := func(left, right *document) bool {
		return slices.ContainsFunc(left.title, func(term string) bool {
			key := nameKey(term)
			return !slices.Contains(right.title, term) && slices.Contains(left.anchors, key) && !slices.Contains(right.anchors, key)
		})
	}
	return unmatched(a, b) && unmatched(b, a)
}

func sharedNameDeath(a, b *document) bool {
	if !slices.Contains(a.events, "died") || !slices.Contains(b.events, "died") {
		return false
	}
	for _, phrase := range a.phrases {
		left, right, _ := strings.Cut(phrase, " ")
		if left != right && slices.Contains(a.anchors, left) && slices.Contains(a.anchors, right) &&
			slices.Contains(b.anchors, left) && slices.Contains(b.anchors, right) && slices.Contains(b.phrases, phrase) &&
			(slices.Contains(a.phrases, phrase+" died") || slices.Contains(b.phrases, phrase+" died")) {
			return true
		}
	}
	return false
}

// Long headlines dilute similarity. Within one day, a specific event cue,
// name and separate corroboration can qualify even below the normal threshold.
// Keep the original score visible rather than inflating it to the cutoff.
// A name phrase alone is too weak for most events. For obituaries, require
// at least one headline to tie the name directly to the death.
func eventSignature(a, b *document, pairs int) string {
	events, _ := overlap(a.events, b.events, nil, nil)
	if events == 0 {
		return ""
	}
	var names, terms []string
	overlap(a.anchors, b.anchors, nil, &names)
	if len(names) == 0 {
		return ""
	}
	if sharedNameDeath(a, b) {
		return "shared event and name phrase"
	}
	overlap(a.title, b.title, nil, &terms)
	if !slices.ContainsFunc(terms, func(w string) bool {
		return !calendarTerm(w) && !slices.Contains(a.events, w) && !slices.Contains(names, nameKey(w))
	}) {
		return ""
	}
	if pairs >= 2 && len(terms) >= 5 {
		return "shared event, name and phrases"
	}
	var context []string
	overlap(a.description, b.description, nil, &context)
	if slices.ContainsFunc(context, func(w string) bool {
		return len(w) >= 5 && !calendarTerm(w) && !slices.Contains(terms, w) && !slices.Contains(names, nameKey(w))
	}) {
		return "shared event, name and supporting description"
	}
	return ""
}
