package stories

import (
	"math"
	"time"
)

// Evidence is an inspectable similarity score, not a probability that the
// reports are true or independent. Components are normalized to 0–100 before weighting.
type Evidence struct {
	Score       int      `json:"score"`
	Title       int      `json:"title_similarity"`
	Phrase      int      `json:"phrase_similarity"`
	Name        int      `json:"name_similarity"`
	Description int      `json:"description_similarity"`
	Time        int      `json:"time_similarity"`
	SameURL     bool     `json:"same_permalink"`
	Terms       []string `json:"shared_terms,omitempty"`
	Phrases     []string `json:"shared_phrases,omitempty"`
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

func similarity(a, b *document, window time.Duration, weights map[string]int, explain bool) Evidence {
	var e Evidence
	gap := a.Article.Published.Sub(b.Article.Published).Abs()
	if gap > window || a.negative != b.negative || (a.subject != "" && b.subject != "" && a.subject != b.subject) {
		return e
	}
	// Conflicting version, model, date or quantity markers are a veto even
	// when the rest of a recurring headline is identical.
	if len(a.identifiers) > 0 && len(b.identifiers) > 0 {
		n, _ := overlap(a.identifiers, b.identifiers, nil, nil)
		if n < min(len(a.identifiers), len(b.identifiers)) {
			return e
		}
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
	if e.Title < 35 {
		return Evidence{}
	}
	pairs, _ := overlap(a.phrases, b.phrases, nil, phrases)
	desc, _ := overlap(a.description, b.description, nil, nil)
	names, _ := overlap(a.names, b.names, nil, nil)
	if common < 3 && (pairs == 0 || desc < 3) {
		return Evidence{}
	}
	// A shared name or phrase by itself is not enough to establish an event.
	if common < 4 && pairs == 0 && desc < 3 {
		return Evidence{}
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
	return e
}
