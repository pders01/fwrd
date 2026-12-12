package web

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/control"
	"github.com/pders01/fwrd/internal/feed"
	"github.com/pders01/fwrd/internal/search"
	"github.com/pders01/fwrd/internal/storage"
)

func newTestServer(t *testing.T) (*Server, *storage.Store) {
	t.Helper()
	store, err := storage.NewStore(storage.MemoryPath)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	srv, err := NewServer(store, nil, nil, &config.Config{}, nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, store
}

func seed(t *testing.T, store *storage.Store) (feedID, articleID string) {
	t.Helper()
	feedID = "feed1"
	if err := store.SaveFeed(&storage.Feed{ID: feedID, URL: "http://example.com/feed", Title: "Example"}); err != nil {
		t.Fatalf("SaveFeed: %v", err)
	}
	// Article ID mimics the real composite scheme: feedID:articleURL.
	articleID = feedID + ":http://example.com/post?id=1"
	art := &storage.Article{
		ID:      articleID,
		FeedID:  feedID,
		Title:   "Hello",
		Content: `<p>safe</p><script>alert(1)</script>`,
		URL:     "http://example.com/post",
	}
	if err := store.SaveArticles([]*storage.Article{art}); err != nil {
		t.Fatalf("SaveArticles: %v", err)
	}
	return feedID, articleID
}

func TestIndexAndFeed(t *testing.T) {
	srv, store := newTestServer(t)
	feedID, _ := seed(t, store)
	h := srv.Handler()

	for _, path := range []string{"/", "/feeds/" + feedID} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d, want 200", path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "Example") {
			t.Errorf("%s: body missing feed title", path)
		}
	}
}

func TestArticleSanitizesAndRoutesByQuery(t *testing.T) {
	srv, store := newTestServer(t)
	_, articleID := seed(t, store)
	h := srv.Handler()

	target := "/article?id=" + url.QueryEscape(articleID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, http.NoBody))

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<p>safe</p>") {
		t.Error("expected safe content to survive sanitization")
	}
	if strings.Contains(body, "<script>") {
		t.Error("script tag must be stripped by sanitizer")
	}
}

func TestArticleMissing(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	for _, path := range []string{"/article", "/article?id=nope", "/feeds/nope"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
		}
	}
}

func postForm(t *testing.T, h http.Handler, path string, form url.Values, sameOrigin bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if sameOrigin {
		req.Header.Set("Origin", "http://"+req.Host)
	} else {
		req.Header.Set("Origin", "http://evil.example")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestToggleRead(t *testing.T) {
	srv, store := newTestServer(t)
	_, articleID := seed(t, store)
	h := srv.Handler()

	rec := postForm(t, h, "/read", url.Values{
		"id":     {articleID},
		"read":   {"1"},
		"return": {"/article?id=" + articleID},
	}, true)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, want 303", rec.Code)
	}
	got, err := store.GetArticle(articleID)
	if err != nil {
		t.Fatalf("GetArticle: %v", err)
	}
	if !got.Read {
		t.Error("article should be marked read")
	}
}

func TestSetFeedDesk(t *testing.T) {
	srv, store := newTestServer(t)
	feedID, _ := seed(t, store)
	h := srv.Handler()

	rec := postForm(t, h, "/feeds/"+feedID+"/desk", url.Values{"desk": {"technology"}}, true)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, want 303", rec.Code)
	}
	got, err := store.GetFeed(feedID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DeskID != "technology" {
		t.Fatalf("DeskID = %q, want technology", got.DeskID)
	}

	rec = postForm(t, h, "/feeds/"+feedID+"/desk", url.Values{"desk": {"made-up"}}, true)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("invalid desk status %d, want graceful 303", rec.Code)
	}
	got, err = store.GetFeed(feedID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DeskID != "technology" {
		t.Fatalf("invalid assignment changed DeskID to %q", got.DeskID)
	}
}

func TestDeleteFeed(t *testing.T) {
	srv, store := newTestServer(t)
	feedID, _ := seed(t, store)
	h := srv.Handler()

	rec := postForm(t, h, "/feeds/"+feedID+"/delete", url.Values{}, true)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, want 303", rec.Code)
	}
	if _, err := store.GetFeed(feedID); err == nil {
		t.Error("feed should be deleted")
	}
}

func TestCrossOriginRejected(t *testing.T) {
	srv, store := newTestServer(t)
	_, articleID := seed(t, store)
	h := srv.Handler()

	rec := postForm(t, h, "/read", url.Values{"id": {articleID}, "read": {"1"}}, false)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403 for cross-origin POST", rec.Code)
	}
}

func TestFeedManagementDisabled(t *testing.T) {
	srv, _ := newTestServer(t) // nil manager
	h := srv.Handler()

	rec := postForm(t, h, "/feeds", url.Values{"url": {"http://example.com/f"}}, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503 when manager is nil", rec.Code)
	}
}

func TestFeedPagination(t *testing.T) {
	srv, store := newTestServer(t)
	feedID := "pager"
	if err := store.SaveFeed(&storage.Feed{ID: feedID, URL: "http://example.com/f"}); err != nil {
		t.Fatalf("SaveFeed: %v", err)
	}
	arts := make([]*storage.Article, 0, articlesPerPage+1)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range articlesPerPage + 1 {
		arts = append(arts, &storage.Article{
			ID:        feedID + ":" + strings.Repeat("x", i+1),
			FeedID:    feedID,
			Title:     "A",
			Published: base.Add(time.Duration(i) * time.Minute),
		})
	}
	if err := store.SaveArticles(arts); err != nil {
		t.Fatalf("SaveArticles: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/feeds/"+feedID, http.NoBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "cursor=") {
		t.Error("expected a pagination link when articles exceed one page")
	}
	page := "/feeds/" + feedID + "?cursor=" + url.QueryEscape(arts[1].ID)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, page, http.NoBody))
	if n := strings.Count(rec.Body.String(), `name="return" value="`+page+`"`); n != 2 {
		t.Fatalf("expected both toggles to preserve %q; got %d", page, n)
	}
}

// stubDeleteListener is a Searcher whose OnFeedDeleted writes an
// unsynchronized map. If the server fails to serialize index-touching
// mutations, concurrent deletes race this map and -race fails the test.
type stubDeleteListener struct {
	deleted map[string]int
}

func (s *stubDeleteListener) Search(string, int) ([]*search.Result, error) { return nil, nil }
func (s *stubDeleteListener) SearchInArticle(*storage.Article, string) ([]*search.Result, error) {
	return nil, nil
}
func (s *stubDeleteListener) OnFeedDeleted(id string) { s.deleted[id]++ }

func TestConcurrentMutationsSerialized(t *testing.T) {
	store, err := storage.NewStore(storage.MemoryPath)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	stub := &stubDeleteListener{deleted: map[string]int{}}
	srv, err := NewServer(store, nil, stub, &config.Config{}, nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	h := srv.Handler()

	const n = 50
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			postForm(t, h, "/feeds/f/delete", url.Values{}, true)
			_ = i
		}(i)
	}
	wg.Wait()

	if stub.deleted["f"] != n {
		t.Errorf("OnFeedDeleted called %d times, want %d", stub.deleted["f"], n)
	}
}

func TestSearchUnavailable(t *testing.T) {
	srv, _ := newTestServer(t) // nil searcher
	h := srv.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/search?q=x", http.NoBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "unavailable") {
		t.Error("expected 'unavailable' notice when searcher is nil")
	}
}

func TestServeContextDrainsActiveMutationAfterListenerFailure(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>Drain</title><item><title>One</title><link>https://example.com/one</link><guid>one</guid></item></channel></rss>`))
	}))
	defer backend.Close()

	store, err := storage.NewStore(storage.MemoryPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := config.TestConfig()
	manager := feed.NewManager(store, cfg)
	manager.SetPermissiveValidation(true)
	coordinator := control.NewMutationCoordinator(&control.LocalOps{Store: store, Manager: manager})
	server, err := NewServer(store, manager, nil, cfg, coordinator)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.ServeContext(context.Background(), listener) }()

	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	postDone := make(chan error, 1)
	go func() {
		response, postErr := client.PostForm("http://"+listener.Addr().String()+"/feeds", url.Values{"url": {backend.URL}})
		if response != nil {
			_ = response.Body.Close()
		}
		postDone <- postErr
	}()
	<-started
	if closeErr := listener.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	select {
	case serveErr := <-serveDone:
		t.Fatalf("ServeContext returned before active mutation drained: %v", serveErr)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if postErr := <-postDone; postErr != nil {
		t.Fatalf("POST /feeds: %v", postErr)
	}
	if serveErr := <-serveDone; serveErr == nil {
		t.Fatal("ServeContext did not report the forced listener failure")
	}
	feeds, err := store.GetAllFeeds()
	if err != nil || len(feeds) != 1 {
		t.Fatalf("mutation after drain: feeds=%v err=%v", feeds, err)
	}
}
