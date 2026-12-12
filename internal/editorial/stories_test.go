package editorial

import (
	"testing"
	"time"

	"github.com/pders01/fwrd/internal/storage"
	"github.com/pders01/fwrd/internal/stories"
	"github.com/stretchr/testify/require"
)

func TestGlobalStoriesRespectSubscriptionIdentity(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	feeds := []*storage.Feed{
		{ID: "a", DeskID: DeskWorld, SubscribedURL: "https://www.wire.test/city", URL: "https://host.test/1"},
		{ID: "b", DeskID: DeskWorld, SubscribedURL: "https://wire.test/world", URL: "https://other.test/2"},
		{ID: "c", DeskID: DeskBusiness, URL: "https://business.test/rss"},
	}
	const title = "Baltic ferry strike shuts passenger terminals"
	articles := []*storage.Article{article("a1", "a", title, now), article("b1", "b", title, now), article("c1", "c", title, now)}
	opts := DefaultOptions()
	opts.Now = now
	one := Build(articles[:2], feeds, &opts)
	require.Len(t, one.ClusterStories(feeds, stories.Options{Now: now}).Stories, 2)
	e := Build(articles, feeds, &opts)
	m := e.ClusterStories(feeds, stories.Options{Now: now})
	require.Len(t, m.Stories, 1)
	require.Equal(t, 2, m.Stories[0].SourceCount)
	require.Equal(t, []string{DeskBusiness, DeskWorld}, m.Stories[0].Desks)
	require.Equal(t, Build(articles, feeds, &opts), e)
}
