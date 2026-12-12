package topics

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// tokenize splits text into a bag of significant word counts: lowercased
// alphabetic runs of length >= 3 that are not stopwords and not purely
// numeric. The returned map is term -> count within this one document.
func tokenize(text string) map[string]int {
	counts := map[string]int{}
	var b strings.Builder
	flush := func() {
		if b.Len() == 0 {
			return
		}
		w := b.String()
		b.Reset()
		if len(w) < 3 || stopwords[w] {
			return
		}
		// Fold a regular plural to its singular so "model"/"models" cluster as
		// one topic instead of two. Re-check length and stopwords on the stem
		// (e.g. a stemmed form could become a stopword).
		w = singular(w)
		if len(w) < 3 || stopwords[w] {
			return
		}
		counts[w]++
	}
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) {
			b.WriteRune(r)
			continue
		}
		// Keep digits inside a token (e.g. "gpt4", "ipv6") but a token that
		// is all digits is dropped by the letter check below.
		if unicode.IsDigit(r) && b.Len() > 0 {
			b.WriteRune(r)
			continue
		}
		flush()
	}
	flush()

	// Drop tokens with no letters at all (pure digit runs that slipped in).
	for w := range counts {
		if !hasLetter(w) {
			delete(counts, w)
		}
	}
	return counts
}

// singular folds a regular English plural to its singular by dropping a
// single trailing "s", so plural/singular forms of a term cluster together
// (model/models, agent/agents, gpu/gpus). It is deliberately conservative:
// only a plain trailing "s" is stripped, and "-ss/-us/-is/-as/-es" endings
// are left intact. That guard avoids mangling non-plurals — "status",
// "analysis", "bias", "class", and Greek/Latin "-es" words like "kubernetes"
// and "series" would otherwise stem to nonsense (and "kubernetes" → "kubernete"
// would split, not merge). Words shorter than 5 runes are left untouched, as
// the saving is small and the over-stem risk higher.
//
// Derivational variants (russia vs russian, plural "-es"/"-ies") are out of
// scope: a general rule that catches them also mangles common words
// (human → huma), so they would need a curated synonym map instead.
func singular(w string) string {
	// Stem only when the singular keeps at least 3 runes (the token floor);
	// a 4-rune plural like "pods"/"gpus" folds, "is"/"as" cannot.
	if len(w) < 4 || !strings.HasSuffix(w, "s") {
		return w
	}
	switch {
	case strings.HasSuffix(w, "ss"),
		strings.HasSuffix(w, "us"),
		strings.HasSuffix(w, "is"),
		strings.HasSuffix(w, "as"),
		strings.HasSuffix(w, "es"):
		return w
	default:
		return w[:len(w)-1]
	}
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// PlainText strips HTML tags and decodes a handful of common entities so feed
// descriptions tokenize as prose rather than markup. It is intentionally
// lightweight — exact HTML parsing is unnecessary for a bag-of-words.
func PlainText(s string) string {
	if s == "" {
		return ""
	}
	s = stripURLs(s)
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
			b.WriteByte(' ')
		case !inTag:
			b.WriteRune(r)
		}
	}
	out := b.String()
	for _, e := range []struct{ from, to string }{
		{"&amp;", " "}, {"&lt;", " "}, {"&gt;", " "}, {"&quot;", " "},
		{"&#39;", " "}, {"&nbsp;", " "}, {"&mdash;", " "}, {"&ndash;", " "},
	} {
		out = strings.ReplaceAll(out, e.from, e.to)
	}
	return out
}

// stripURLs removes http(s):// and www. URL runs so link text does not
// tokenize into domain words ("tildes", "ycombinator", "github") that
// would otherwise cluster as bogus topics. A URL run ends at whitespace or
// an angle bracket.
func stripURLs(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		// Only fold the ASCII scheme, not the whole string: Unicode case
		// folding can change byte lengths (e.g. İ), invalidating offsets.
		rest := s[i:]
		if asciiPrefixFold(rest, "http://") ||
			asciiPrefixFold(rest, "https://") ||
			asciiPrefixFold(rest, "www.") {
			j := i
			for j < len(s) {
				r, size := utf8.DecodeRuneInString(s[j:])
				if isURLBoundary(r) {
					break
				}
				j += size
			}
			b.WriteByte(' ')
			i = j
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func asciiPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := range prefix {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

func isURLBoundary(r rune) bool {
	return unicode.IsSpace(r) || r == '<' || r == '>' || r == '"' || r == '\''
}

// stopwords is a compact English + web/blog boilerplate list. It does not
// aim to be exhaustive; TF-IDF already suppresses corpus-wide common terms.
// This trims the highest-frequency function words that would otherwise eat
// a per-document signature slot.
var stopwords = func() map[string]bool {
	words := strings.Fields(`
the and for are but not you all any can had her was one our out day get has him his how man new now old see two way who boy did its let put say she too use
this that with have from they will would there their what about which when make like time just know take people into year your good some could them than then
been being over also after most other such only very even back even where these those while should each both being does done upon
http https www com org net html htm rss feed blog post posts read more comment comments share tweet email subscribe newsletter via using used use uses
article articles page pages site website link links click here today week month
url uri utc gmt est pst edt pdt cet cest jst time date update updates updated new news
january february march april may june july august september october november december
mon tue wed thu fri sat sun jan feb mar apr jun jul aug sep sept oct nov dec
points score scored comments scheduled maintenance posted published author
completed resolved investigating monitoring identified degraded operational incident outage status
release released releases releasing version versions reply replies announce announced announces announcement announcing
launch launched launches launching introducing introduces introduction available availability beta alpha preview snapshot initial
access accessing accessed building understanding getting making writing creating adding removing fixing improving
`)
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}()
