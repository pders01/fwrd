package stories

import (
	"cmp"
	"slices"
	"time"
)

// OtherReports returns the newest report per other publication. Multiple
// subscriptions on the same host do not count as additional publications.
func (m *Model) OtherReports(id string) []Item {
	story := m.ByArticle(id)
	if story == nil || story.SourceCount < 2 {
		return nil
	}
	seen := map[string]bool{"": true}
	for _, item := range story.Coverage {
		if item.Article.ID == id {
			seen[item.Source] = true
			break
		}
	}
	var out []Item
	for _, item := range story.Coverage {
		if !seen[item.Source] {
			out = append(out, item)
			seen[item.Source] = true
		}
	}
	return out
}

// Related suggests further reading, not additional evidence for a story.
// Reuse the bounded edition's extracted features. Never fetch the archive
// or relax the event matcher's conflict rules to create more links.
func (m *Model) Related(id string, limit int) []Item {
	pos, ok := slices.BinarySearchFunc(m.docs, id, func(d document, id string) int { return cmp.Compare(d.Article.ID, id) })
	if !ok || limit <= 0 {
		return nil
	}
	anchor := &m.docs[pos]
	type candidate struct {
		index, score int
		gap          time.Duration
	}
	var ranked []candidate
	current := m.ByArticle(id)
	for i := range m.docs {
		d := &m.docs[i]
		if d.Source == "" || d.Source == anchor.Source || m.ByArticle(d.Article.ID) == current {
			continue
		}
		gap := anchor.Article.Published.Sub(d.Article.Published).Abs()
		if gap > 7*24*time.Hour || d.permalink != "" && d.permalink == anchor.permalink {
			continue
		}
		if score := relatedScore(anchor, d, m.weights); score > 0 {
			ranked = append(ranked, candidate{i, score, gap})
		}
	}
	slices.SortFunc(ranked, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.gap, b.gap), cmp.Compare(a.index, b.index))
	})
	var out []Item
	sources := map[string]bool{}
	stories := map[*Story]bool{}
	for _, c := range ranked {
		d := &m.docs[c.index]
		story := m.ByArticle(d.Article.ID)
		if sources[d.Source] || stories[story] {
			continue
		}
		sources[d.Source], stories[story] = true, true
		out = append(out, d.Item)
		if len(out) == limit {
			break
		}
	}
	return out
}

// Dates and list numbering aren't evidence of a shared subject. Require
// two significant title terms and corroboration. A shared noun plus feed
// boilerplate is especially prone to producing unrelated suggestions.
func relatedScore(a, b *document, weights map[string]int) int {
	var shared []string
	overlap(a.title, b.title, nil, &shared)
	shared = slices.DeleteFunc(shared, func(term string) bool {
		switch term {
		case "each", "other", "best", "top", "year", "day", "win":
			return true
		}
		return calendarTerm(term)
	})
	count := len(shared)
	weight, names := 0, 0
	for _, term := range shared {
		weight += weights[term]
		if slices.Contains(a.anchors, term) && slices.Contains(b.anchors, term) {
			names++
		}
	}
	if count < 2 {
		return 0
	}
	desc, _ := overlap(a.description, b.description, nil, nil)
	if count == 2 && names < 2 {
		if names == 0 {
			return 0
		}
		if desc < 3 {
			phrase := func(x, y string) bool {
				p := x + " " + y
				return slices.Contains(a.phrases, p) && slices.Contains(b.phrases, p)
			}
			if !phrase(shared[0], shared[1]) && !phrase(shared[1], shared[0]) {
				return 0
			}
		}
	}
	// Blend in raw overlap: in a small edition the subject itself can be ubiquitous.
	score := (dice(weight, a.titleWeight+b.titleWeight) + dice(count, len(a.title)+len(b.title))) / 2
	if score < 15 {
		return 0
	}
	return score + min(20, desc*4)
}
