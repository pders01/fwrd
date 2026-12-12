package stories

import (
	"slices"
	"testing"
	"time"

	"github.com/pders01/fwrd/internal/storage"
	"github.com/stretchr/testify/require"
)

var now = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

func item(id, source, title string, age time.Duration) Item {
	return Item{Article: &storage.Article{ID: id, FeedID: source, Title: title, Published: now.Add(-age)}, Source: source, Desk: "technology"}
}

func TestCrossDeskCoverage(t *testing.T) {
	a := item("a", "wire", "EU approves AI transparency rules", time.Hour)
	b := item("b", "daily", "EU approves new AI transparency requirements", 2*time.Hour)
	c := item("c", "wire", "EU approved AI transparency rules", 3*time.Hour)
	b.Desk = "business"
	a.Article.Starred = true
	b.Article.Read = true
	items := []Item{b, item("d", "tech", "EU lawmakers discuss AI research grants", 0), a, c}
	opts := Options{Now: now}
	m := Build(items, opts)
	require.Len(t, m.Stories, 2)
	s := m.ByArticle("a")
	require.Same(t, s, m.ByID(s.ID))
	require.Same(t, s, m.ByArticle("b"))
	require.Same(t, s, m.ByArticle("c"))
	require.Len(t, s.Coverage, 3)
	require.Equal(t, 2, s.SourceCount)
	require.Equal(t, []string{"business", "technology"}, s.Desks)
	require.Equal(t, "a", s.Headline.Article.ID)
	require.Equal(t, now.Add(-3*time.Hour), s.FirstPublished)
	require.Equal(t, now.Add(-time.Hour), s.LastPublished)
	require.GreaterOrEqual(t, s.MinSimilarity, MinScore)
	require.Contains(t, s.Evidence["b"].Terms, "transparency")
	require.Contains(t, s.Evidence["b"].Phrases, "ai transparency")
	require.True(t, a.Article.Starred)
	require.True(t, b.Article.Read)
	require.Equal(t, b, items[0])
	slices.Reverse(items)
	require.Equal(t, m, Build(items, opts))
}

func TestEventPairs(t *testing.T) {
	for _, tc := range []struct {
		name, left, right string
		match             bool
	}{
		{"policy", "EU approves new AI transparency rules", "EU approved AI transparency rules", true},
		{"software", "Go 1.26.12 released with six security fixes", "Go 1.26.12 release fixes six security issues", true},
		{"quake", "Powerful earthquake strikes northern Japan", "Earthquake strikes northern Japan", true},
		{"version", "Go 1.26.12 released with security fixes", "Go 1.26.11 released with security fixes", false},
		{"models", "OpenAI launches GPT-6 model for developers", "OpenAI launches GPT-5 model for developers", false},
		{"date", "Port strike planned for 2026-03-01", "Port strike planned for 2026-03-02", false},
		{"different month", "Rail strike scheduled for April 17", "Rail strike scheduled for July 17", false},
		{"opposite", "Senate approves historic railway funding bill", "Senate rejects historic railway funding bill", false},
		{"veto", "Council passes new downtown parking bill", "Council vetoes new downtown parking bill", false},
		{"topic", "SQLite query planner changes explained", "SQLite extension guide for developers", false},
		{"same subject", "OpenAI introduces new model for developers", "OpenAI cuts prices for developers", false},
		{"unrelated launches", "Apple launches new privacy controls for developers", "Google launches new privacy controls for developers", false},
		{"different locations", "Major earthquake strikes northern Greece", "Major earthquake strikes northern Italy", false},
		{"boilerplate", "The week in review", "The week in review", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := item("a", "one", tc.left, 0), item("b", "two", tc.right, 2*time.Hour)
			m := Build([]Item{a, b}, Options{Now: now})
			require.Equal(t, tc.match, len(m.Stories) == 1)
		})
	}
}

func TestBoundariesAndSourceIdentity(t *testing.T) {
	const title = "Baltic ferry strike shuts passenger terminals"
	a, b := item("a", "daily", title, 0), item("b", "radio", title, DefaultWindow)
	opts := Options{Now: now}
	pair := func() int { return len(Build([]Item{a, b}, opts).Stories) }
	require.Equal(t, 1, pair())
	opts.Window = time.Hour
	require.Equal(t, 2, pair())
	opts.Window = DefaultWindow
	b.Article.Published = time.Time{}
	require.Equal(t, 2, pair())
	b.Article.Published = now.Add(time.Minute)
	require.Equal(t, 2, pair())
	b.Article.Published = now
	b.Source = a.Source
	require.Equal(t, 2, pair())
	b.Source = ""
	require.Equal(t, 2, pair())
	require.Empty(t, Build([]Item{{}}, opts).Stories)
}

func TestTemporalBridgeDoesNotMerge(t *testing.T) {
	const title = "Baltic ferry strike shuts passenger terminals"
	a, b, c := item("a", "one", title, 0), item("b", "two", title, 48*time.Hour), item("c", "three", title, 96*time.Hour)
	m := Build([]Item{c, b, a}, Options{Now: now})
	require.Len(t, m.Stories, 2)
	require.NotSame(t, m.ByArticle("a"), m.ByArticle("c"))
	for _, s := range m.Stories {
		require.LessOrEqual(t, s.LastPublished.Sub(s.FirstPublished), DefaultWindow)
	}
}

func TestPermalinksAndHTML(t *testing.T) {
	a, b := item("a", "one", "Saturn flyby", 0), item("b", "two", "Saturn image gallery", time.Hour)
	a.Article.Description = `<a href="https://example.com/hidden">Orbital imagery</a>`
	a.Article.URL = "https://Example.com/photo?utm_source=a&id=2#images"
	b.Article.URL = "https://example.com/photo?id=2"
	require.Equal(t, []string{"imagery", "orbital"}, extract(a).description)
	pair := func() *Model { return Build([]Item{a, b}, Options{Now: now}) }
	require.True(t, pair().ByArticle("a").Evidence["b"].SameURL)
	b.Article.URL = "https://example.com/photo?id=1"
	require.Len(t, pair().Stories, 2)
	a.Article.URL, b.Article.URL = "https://example.com/", "https://example.com/"
	require.Len(t, pair().Stories, 2)
}

func TestLongHeadlineSignatures(t *testing.T) {
	for _, tc := range []struct {
		name, title, other, description, otherDescription string
		want                                              bool
	}{
		{"named person", "Avery Silva, novelist and winner of the Linden prize, dies at 89", "Remembering Avery Silva, who died this morning", "", "", true},
		{"different person", "Police arrest Morgan Kerr after hearing", "Police arrest Jamie Kerr in separate investigation", "", "", false},
		{"tribute", "Avery Silva, novelist and winner of the Linden prize, dies at 89", "Avery Silva, RIP", "", "", true},
		{"different victims", "Local swimmer dies in Los Angeles", "Actor dies in Los Angeles after long illness", "", "", false},
		{"location", "Australia: forest explosion forces evacuation", "Several injured after huge explosion in Australian forest", "Authorities closed roads near the valley", "Officials report injuries in the valley", true},
		{"location only", "Australia: forest explosion forces evacuation", "Several injured after huge explosion in Australian forest", "", "", false},
		{"calendar", "Daily roundup: December 11, 2026", "Weekly edition: December 11, 2026", "", "", false},
		{"different games", "World Tennis Championship: Lee beats Lane", "Jensen upsets Patel in World Tennis Championship match", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := item("a", "left", tc.title, 0), item("b", "right", tc.other, 2*time.Hour)
			a.Article.Description = tc.description
			b.Article.Description = tc.otherDescription
			m := Build([]Item{a, b}, Options{Now: now})
			require.Equal(t, tc.want, len(m.Stories) == 1)
			if tc.want {
				require.NotEmpty(t, m.Stories[0].Evidence["b"].Signature)
				b.Article.Published = now.Add(-25 * time.Hour)
				require.Len(t, Build([]Item{a, b}, Options{Now: now}).Stories, 2)
			}
		})
	}
}
