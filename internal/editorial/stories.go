package editorial

import (
	"github.com/pders01/fwrd/internal/storage"
	"github.com/pders01/fwrd/internal/stories"
)

// ClusterStories runs after selection, across desks. It intentionally does
// not change this edition's headlines, diversity limits or lead score.
func (e *Edition) ClusterStories(feeds []*storage.Feed, opts stories.Options) *stories.Model {
	sources := make(map[string]string, len(feeds))
	for _, f := range feeds {
		if f != nil {
			sources[f.ID] = sourceKey(f, f.ID)
		}
	}
	items := make([]stories.Item, 0, e.Diagnostics.Selected)
	for _, section := range e.Desks {
		for _, a := range section.Articles {
			items = append(items, stories.Item{Article: a, Desk: section.Desk.ID, Source: sources[a.FeedID]})
		}
	}
	return stories.Build(items, opts)
}
