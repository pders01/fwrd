package feed

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pders01/fwrd/internal/storage"
	"github.com/stretchr/testify/require"
)

type streamListener struct{ first chan struct{} }

func (l streamListener) OnDataUpdated(f *storage.Feed, _ []*storage.Article) {
	if f.ID == "a" {
		close(l.first)
	}
}
func TestRefreshStreamsCommittedFeeds(t *testing.T) {
	m, s := persistenceManager(t)
	m.config.Feed.MaxConcurrentRefreshes = 2
	first := make(chan struct{})
	m.RegisterDataListener(streamListener{first})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/b" {
			select {
			case <-first:
			case <-time.After(3 * time.Second):
				t.Error("listener waited for all workers")
			}
		}
		fmt.Fprint(w, persistenceFeed("story"))
	}))
	defer srv.Close()
	for _, id := range []string{"a", "b"} {
		require.NoError(t, s.SaveFeed(&storage.Feed{ID: id, URL: srv.URL + "/" + id}))
	}
	result, err := m.RefreshAllFeeds()
	require.NoError(t, err)
	require.Equal(t, 2, result.AddedArticles)
}
