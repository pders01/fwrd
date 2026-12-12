package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pders01/fwrd/internal/storage"
	"github.com/stretchr/testify/require"
)

func coveragePage(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	return rec.Body.String()
}

func TestWebCoverageAcrossDesks(t *testing.T) {
	s, store := newTestServer(t)
	h := s.Handler()
	now := time.Now().UTC().Truncate(time.Second)
	feeds := []*storage.Feed{
		{ID: "a", Title: "Wire", URL: "https://wire.example/rss", DeskID: "world"},
		{ID: "b", Title: "<Daily> & Times", URL: "https://daily.example/rss", DeskID: "business"},
		{ID: "c", Title: "Maritime Review", URL: "https://review.example/rss", DeskID: "world"},
	}
	for _, f := range feeds {
		require.NoError(t, store.SaveFeed(f))
	}
	const title = "Baltic ferry strike shuts passenger terminals"
	a := &storage.Article{ID: "a:123", FeedID: "a", Title: title, Published: now, Starred: true}
	b := &storage.Article{ID: "b:https://daily.example/?x=1&y=two+three#end", FeedID: "b", Title: title, Published: now.Add(-time.Hour), Read: true}
	c := &storage.Article{ID: "c:789", FeedID: "c", Title: "Baltic ferry workers negotiate wages <script>alert(1)</script>", Published: now.Add(-2 * time.Hour)}
	require.NoError(t, store.SaveArticles([]*storage.Article{a, b, c}))
	gen := store.WriteGen()
	front := coveragePage(t, h, "/")
	require.Contains(t, front, "3</strong> stories")
	require.Contains(t, front, "2</strong> unread")
	require.Equal(t, 2, strings.Count(front, `<details class="also-reported">`))
	require.Contains(t, front, "<summary>Also reported by &lt;Daily&gt; &amp; Times</summary>")
	require.Contains(t, front, "<summary>Also reported by Wire</summary>")
	require.Contains(t, front, `class="lead-link" href="/article?id=a%3a123"`)
	link := "/article?id=" + url.QueryEscape(b.ID)
	require.Equal(t, 2, strings.Count(strings.ToLower(front), strings.ToLower(link)))
	require.NotContains(t, front, "Related coverage")
	reader := coveragePage(t, h, "/article?id=a%3A123")
	reports, related, found := strings.Cut(reader, "<h2>Related coverage</h2>")
	require.True(t, found)
	require.Contains(t, reports, "<h2>Also reported by</h2>")
	require.Contains(t, strings.ToLower(reports), strings.ToLower(link))
	require.NotContains(t, reports, "Maritime Review")
	require.NotContains(t, related, "Daily")
	require.Contains(t, related, "Maritime Review")
	require.Contains(t, related, "&lt;script&gt;")
	require.NotContains(t, reader, "<script>alert")
	require.Contains(t, coveragePage(t, h, link), "<h2>Also reported by</h2>")
	require.Equal(t, gen, store.WriteGen())
	original, err := store.GetArticle(a.ID)
	require.NoError(t, err)
	require.True(t, original.Starred)
	require.False(t, original.Read)
	require.NoError(t, store.DeleteFeed("b"))
	require.NotContains(t, coveragePage(t, h, "/"), "Also reported by")
	require.NotContains(t, coveragePage(t, h, "/article?id=a%3A123"), "Also reported by")
}

func TestNoEmptyCoverageBlocks(t *testing.T) {
	s, store := newTestServer(t)
	_, id := seed(t, store)
	for _, path := range []string{"/", "/article?id=" + url.QueryEscape(id)} {
		page := coveragePage(t, s.Handler(), path)
		require.NotContains(t, page, "Also reported by")
		require.NotContains(t, page, "Related coverage")
		require.NotContains(t, page, `class="coverage-links"`)
	}
}

func TestFrontCoverageKeepsCompactHeadlines(t *testing.T) {
	s, store := newTestServer(t)
	now := time.Now()
	for i, source := range []string{"one", "two", "three"} {
		require.NoError(t, store.SaveFeed(&storage.Feed{ID: source, URL: "https://" + source + ".example/feed", Title: source}))
		require.NoError(t, store.SaveArticles([]*storage.Article{{ID: source, FeedID: source, Title: "Baltic ferry strike shuts passenger terminals", Published: now.Add(-time.Duration(i) * time.Hour)}}))
	}
	body := coveragePage(t, s.Handler(), "/")
	require.Equal(t, 3, strings.Count(body, "<summary>Also reported by 2 other sources</summary>"))
	require.Equal(t, 3, strings.Count(body, `href="/article?id=three"`))
	require.Contains(t, body, `<ul class="headlines compact">`)
	require.Contains(t, body, "3</strong> unread")
}
