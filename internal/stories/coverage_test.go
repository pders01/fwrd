package stories

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOtherReports(t *testing.T) {
	const title = "Baltic ferry strike shuts passenger terminals"
	items := []Item{item("a", "wire", title, 0), item("b", "daily", title, time.Hour), item("c", "daily", title, 2*time.Hour), item("d", "radio", title, 3*time.Hour)}
	m := Build(items, Options{Now: now})
	require.Equal(t, []Item{items[1], items[3]}, m.OtherReports("a"))
	require.Equal(t, []Item{items[0], items[3]}, m.OtherReports("c"))
	require.Empty(t, m.OtherReports("outside"))
	require.Empty(t, m.Related("a", 3))
}

func TestRelatedIsBoundedAndDistinct(t *testing.T) {
	const title = "Baltic ferry strike shuts passenger terminals"
	a := item("a", "one", title, 0)
	b := item("b", "two", "How Baltic ferry workers negotiate wages", time.Hour)
	c := item("c", "three", "Baltic ferry routes mapped for summer", time.Hour)
	items := []Item{a, b, c,
		item("report", "wire", title, 0),
		item("duplicate", "four", b.Article.Title, 2*time.Hour),
		item("same-host", "one", "Baltic ferry safety inspection", 0),
		item("old", "five", "Baltic ferry passengers plan alternative routes", 8*24*time.Hour),
		item("later", "six", "Baltic ferry schedule published", -time.Hour),
		item("other", "seven", "A guide to ferry tickets", 0),
		item("another", "two", "Baltic ferry museums reopen for visitors", 5*time.Hour)}
	m := Build(items, Options{Now: now})
	require.Equal(t, []Item{b, c}, m.Related("a", 3))
	require.Equal(t, []Item{b}, m.Related("a", 1))
	require.Empty(t, m.Related("a", 0))
	require.Empty(t, m.Related("outside", 3))
	require.Empty(t, m.Related("later", 3))
	slices.Reverse(items)
	require.Equal(t, m.Related("a", 3), Build(items, Options{Now: now}).Related("a", 3))
}

func TestRelatedRequiresSubjectEvidence(t *testing.T) {
	a := item("a", "wire", "Weekly London books for September 10 2026", 0)
	b := item("b", "daily", "Albums of September 10 2026", time.Hour)
	c := item("c", "journal", "Books to take on vacation in London", time.Hour)
	a.Article.Description = "Fiction writers discuss contemporary literature"
	c.Article.Description = "Writers recommend contemporary fiction and literature"
	m := Build([]Item{a, b, c}, Options{Now: now})
	require.Equal(t, []Item{c}, m.Related("a", 3))
	require.Empty(t, m.Related("b", 3))
	a.Article.Title = "How companies learn from each other"
	b.Article.Title = "Twin cyclones orbit each other"
	require.Empty(t, Build([]Item{a, b}, Options{Now: now}).Related("a", 3))
}
