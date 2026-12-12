package feed

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRefreshPolicy(t *testing.T) {
	m, store := persistenceManager(t)
	m.config.Feed.RefreshInterval = time.Hour
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if n == 1 {
			w.Header().Set("ETag", `"old"`)
			w.Header().Set("Last-Modified", "Wed, 01 Jan 2025 00:00:00 GMT")
		} else if r.Header.Get("If-None-Match") != "" || r.Header.Get("If-Modified-Since") != "" {
			t.Errorf("unexpected validators on request %d", n)
		}
		fmt.Fprint(w, `<rss version="2.0"><channel><title>demo</title><item><guid>original</guid></item>`)
		if n > 1 {
			fmt.Fprint(w, `<item><guid>new</guid></item>`)
		}
		fmt.Fprint(w, "</channel></rss>")
	}))
	defer server.Close()
	f, err := m.AddFeed(server.URL)
	require.NoError(t, err)
	require.NoError(t, m.RefreshFeed(f.ID))
	require.EqualValues(t, 1, requests.Load())
	m.SetForceRefresh(true)
	require.NoError(t, m.RefreshFeed(f.ID))
	require.EqualValues(t, 2, requests.Load())
	m.SetForceRefresh(false)
	m.config.Feed.RefreshInterval = 0
	require.NoError(t, m.RefreshFeed(f.ID))
	require.EqualValues(t, 3, requests.Load())
	stats, err := store.FeedStats()
	require.NoError(t, err)
	require.Equal(t, 2, stats[f.ID].Total)
	require.Equal(t, 1, stats[f.ID].Unread)
}
