//go:build storybench

package stories

import "time"

// BenchmarkGuards returns eligible pair indices and the subset passing
// deterministic conflict checks. Only the optional experiment uses this API.
func BenchmarkGuards(items []Item, v *Vocabulary) (eligible, guarded, named [][2]int) {
	docs := make([]document, len(items))
	for i, x := range items {
		docs[i] = document{Item: x, features: extract(x), hint: v.recognize(x.Article.Title)}
		for j := 0; j < i; j++ {
			a, b := &docs[j], &docs[i]
			gap := a.Article.Published.Sub(b.Article.Published).Abs()
			if gap > DefaultWindow {
				continue
			}
			pair := [2]int{j, i}
			eligible = append(eligible, pair)
			if gap > 24*time.Hour || conflict(a, b) != "" {
				continue
			}
			common, _ := overlap(a.title, b.title, nil, nil)
			if conflictingNames(a, b, common) {
				continue
			}
			// At least one shared name hint or identifier; do not require English
			// token overlap beyond this (test the language boundary explicitly).
			names, _ := overlap(a.anchors, b.anchors, nil, nil)
			ids, _ := overlap(a.identifiers, b.identifiers, nil, nil)
			if names+ids > 0 {
				guarded = append(guarded, pair)
			}
			if names >= 2 {
				named = append(named, pair)
			}
		}
	}
	return eligible, guarded, named
}
