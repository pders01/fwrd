package stories

import "slices"

// NearMiss is an ungrouped cross-source pair, never a proposed merge.
type NearMiss struct {
	Left, Right Item
	Evidence    Evidence
}

// Only review pairs inside the window with at least two common terms.
// Keep the highest raw scores, breaking ties by the existing document ID
// order. Retained memory is bounded even for repetitive syndication feeds.
func (m *Model) findNearMisses(docs []document, weights map[string]int, limit int) {
	for i := range docs {
		for j := 0; j < i; j++ {
			a, b := &docs[j], &docs[i]
			if a.Source == "" || b.Source == "" || a.Source == b.Source || m.ByArticle(a.Article.ID) == m.ByArticle(b.Article.ID) {
				continue
			}
			if a.Article.Published.Sub(b.Article.Published).Abs() > m.Window {
				continue
			}
			if n, _ := overlap(a.title, b.title, nil, nil); n < 2 {
				continue
			}
			e := similarity(a, b, m.Window, weights, true)
			if e.Score < 35 {
				continue
			}
			if e.accepted() {
				e.Rejection = "not compatible with every group member"
			}
			pos := len(m.NearMisses)
			for pos > 0 && m.NearMisses[pos-1].Evidence.Score < e.Score {
				pos--
			}
			if pos >= limit {
				continue
			}
			if len(m.NearMisses) == limit {
				m.NearMisses = m.NearMisses[:limit-1]
			}
			m.NearMisses = slices.Insert(m.NearMisses, pos, NearMiss{a.Item, b.Item, e})
		}
	}
}
