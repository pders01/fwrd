package stories

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNearMissReview(t *testing.T) {
	items := []Item{
		item("a", "one", "Go 1.26.3 released with important security fixes for servers", 0),
		item("b", "two", "Go 1.26.4 released with important security fixes for servers", time.Hour),
		item("c", "three", "Go 1.26.3 released with important security fixes for servers", time.Hour),
		item("d", "two", "Go 1.26.5 released with important security fixes for servers", DefaultWindow+2*time.Hour),
	}
	before := Build(items, Options{Now: now})
	require.Empty(t, before.NearMisses)
	opts := Options{Now: now, NearMissLimit: 1}
	m := Build(items, opts)
	require.Equal(t, before.Stories, m.Stories)
	require.Len(t, m.NearMisses, 1)
	miss := m.NearMisses[0]
	require.Contains(t, miss.Evidence.Rejection, "conflicting dates")
	require.Contains(t, miss.Evidence.Terms, "security")
	require.NotSame(t, m.ByArticle(miss.Left.Article.ID), m.ByArticle(miss.Right.Article.ID))
	slices.Reverse(items)
	require.Equal(t, m, Build(items, opts))
	for _, jsonMode := range []bool{false, true} {
		var out bytes.Buffer
		require.NoError(t, WriteReport(&out, m, jsonMode, true))
		require.Contains(t, out.String(), "conflicting dates")
		require.Contains(t, out.String(), "1.26.4")
	}
	opts.NearMissLimit = 50
	require.Len(t, Build(items, opts).NearMisses, 2)
}

func TestNearMissBridge(t *testing.T) {
	const title = "Baltic ferry strike shuts passenger terminals"
	items := []Item{item("a", "one", title, 0), item("b", "two", title, 48*time.Hour), item("c", "three", title, 96*time.Hour)}
	m := Build(items, Options{Now: now, NearMissLimit: 5})
	require.Len(t, m.NearMisses, 1)
	require.Contains(t, m.NearMisses[0].Evidence.Rejection, "group member")
}
