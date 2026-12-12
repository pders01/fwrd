package stories

import (
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pders01/fwrd/internal/topics"
)

// Event matching keeps short names, actions and numbers that would make poor
// topic labels. In particular, "Go 1.26.12" and "Go 1.27" are not equivalent.
var wordPattern = regexp.MustCompile(`[\pL\pN]+(?:[.-]\d+)*`)

var stopWords = func() map[string]bool {
	m := map[string]bool{}
	for _, word := range strings.Fields(`
 a an and are as at be been by can did do does for from had has have he her here him his how i if in into is it its
 of on or our she that the their they this to was we were what when where which who why will with would you your
 after also amid about before could more new now out over says say than these through today under up via while
 article blog click comments feed here link news page post read share subscribe update updates video watch
 daily weekly roundup edition monday tuesday wednesday thursday friday saturday sunday
 `) {
		m[word] = true
	}
	return m
}()

type features struct {
	title, description, phrases, names, identifiers []string
	permalink                                       string
	negative                                        bool
	anchors                                         []string // capitalized words, including sentence-initial names
	events                                          []string
	subject                                         string
	directions                                      direction
}

func extract(item Item) features {
	var f features
	a := item.Article
	f.permalink = normalizeURL(a.URL)
	words := terms(a.Title, 40, &f)
	// Preserve the actor in common “X launches Y” headline templates.
	if len(words) > 1 {
		switch words[1] {
		case "beaten", "defeated":
			// The tokenizer removes “by”; use the winner for passive results.
			if len(words) > 2 && strings.Contains(strings.ToLower(a.Title[:min(len(a.Title), 4096)]), words[1]+" by ") {
				f.subject = words[2]
			}
		case "beat", "defeat", "launch", "release", "approve", "adopt", "announce", "reject", "unveil", "introduce", "sign", "win", "cut", "ban", "buy", "acquire", "report":
			f.subject = words[0]
		}
	}
	// Adjacent significant words in the original order, before deduplication.
	for n := 2; n <= 3; n++ {
		for i := 0; i+n <= len(words); i++ {
			f.phrases = append(f.phrases, strings.Join(words[i:i+n], " "))
		}
	}
	f.title = unique(words)
	f.names = unique(f.names)
	f.anchors = unique(f.anchors)
	f.events = unique(f.events)
	f.identifiers = unique(f.identifiers)
	f.phrases = unique(f.phrases)
	f.description = unique(terms(a.Description, 64, nil))
	return f
}

func unique(words []string) []string {
	slices.Sort(words)
	return slices.Compact(words)
}

func terms(text string, limit int, title *features) []string {
	// Bound feature extraction independently of body size and ignore URL and tag noise.
	text = topics.PlainText(html.UnescapeString(text[:min(len(text), 4096)]))
	var result []string
	for _, original := range wordPattern.FindAllString(text, limit*2) {
		word := strings.ToLower(original)
		if len(word) > 96 || stopWords[word] || utf8.RuneCountInString(word) == 1 && !strings.ContainsFunc(word, unicode.IsDigit) {
			continue
		}
		word = normalizeWord(word)
		if title != nil {
			title.directions |= directionOf(word)
			if strings.ContainsFunc(word, unicode.IsDigit) || calendarTerm(word) {
				title.identifiers = append(title.identifiers, word)
			}
			// Capitalization is a hint, not proof of an entity. Ignore ordinary
			// sentence-initial capitalization while retaining acronyms and CamelCase.
			first, size := utf8.DecodeRuneInString(original)
			switch word {
			case "died", "earthquake", "explosion", "resign", "bankruptcy", "recall", "arrest", "evacuation", "blackout":
				title.events = append(title.events, word)
			default:
				if unicode.IsUpper(first) && !calendarTerm(word) {
					title.anchors = append(title.anchors, nameKey(word))
				}
				if strings.ContainsFunc(original[size:], unicode.IsUpper) || len(result) > 0 && unicode.IsUpper(first) {
					title.names = append(title.names, word)
				}
			}
			switch word {
			case "no", "not", "never", "reject", "rejected", "deny", "cancel", "cancelled", "canceled":
				title.negative = true
			}
		}
		result = append(result, word)
		if len(result) == limit {
			break
		}
	}
	return result
}

// Keep event vocabulary separate from broad topic stemming. Prefer
// conservative inflections to aggressive prefix or substring matching.
func normalizeWord(word string) string {
	switch word {
	case "dies", "death", "died", "rip":
		return "died"
	case "blast", "blasts", "explosions":
		return "explosion"
	case "resigned":
		return "resign"
	case "won":
		return "win"
	case "unveiled":
		return "unveil"
	case "acquired":
		return "acquire"
	case "blocked":
		return "block"
	case "vetoes", "vetoed":
		return "veto"
	case "passes", "passed":
		return "pass"
	case "fined":
		return "fine"
	case "arrested":
		return "arrest"
	case "denies", "denied":
		return "deny"
	case "released", "releases":
		return "release"
	case "announces", "announced":
		return "announce"
	case "approves", "approved":
		return "approve"
	case "adopts", "adopted":
		return "adopt"
	case "launches", "launched":
		return "launch"
	}

	if len(word) >= 4 && strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss") && !strings.HasSuffix(word, "us") && !strings.HasSuffix(word, "is") {
		return strings.TrimSuffix(word, "s")
	}
	return word
}

// Direction cues only veto contradictory reports. A single shared verb is
// not positive evidence for grouping, and a headline may give both sides.
type direction uint8

const (
	opening direction = 1 << iota
	closing
	increasing
	decreasing
	accepted
	blocked
)

func directionOf(term string) direction {
	switch term {
	case "open", "opened", "reopen", "reopened":
		return opening
	case "close", "closed", "closure", "shut", "shutdown":
		return closing
	case "raise", "raised", "increase", "increased", "rise", "rose", "hike":
		return increasing
	case "cut", "lower", "lowered", "decrease", "decreased", "fall", "fell", "drop":
		return decreasing
	case "approve", "adopt", "pass", "allow", "allowed":
		return accepted
	case "block", "veto", "reject", "rejected", "ban":
		return blocked
	}
	return 0
}

func (d direction) conflicts(other direction) bool {
	for _, axis := range [...]direction{opening | closing, increasing | decreasing, accepted | blocked} {
		if d&axis != 0 && other&axis != 0 && d&other&axis == 0 {
			return true
		}
	}
	return false
}

// Compare possible place/adjective pairs (Australia, Australian) only
// as capitalized name hints. Never change words in the lexical score.
func nameKey(word string) string {
	if len(word) > 5 && strings.HasSuffix(word, "ian") {
		return strings.TrimSuffix(word, "n")
	}
	return word
}

func calendarTerm(word string) bool {
	switch word {
	case "january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november", "december":
		return true
	}
	return !strings.ContainsFunc(word, unicode.IsLetter)
}

// Normalize only known tracking variations. Retain meaningful query IDs,
// path case and escaping; a publication's root is not an article permalink.
func normalizeURL(raw string) string {
	if len(raw) > 4096 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return ""
	}
	for key := range q {
		k := strings.ToLower(key)
		if strings.HasPrefix(k, "utm_") || k == "fbclid" || k == "gclid" {
			q.Del(key)
		}
	}
	if (u.Path == "" || u.Path == "/") && len(q) == 0 {
		return ""
	}
	u.RawQuery = q.Encode()
	u.ForceQuery = false
	u.Fragment = ""
	u.Host = strings.ToLower(u.Host)
	return u.String()
}
