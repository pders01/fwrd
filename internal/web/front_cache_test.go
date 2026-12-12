package web

import (
	"testing"
	"time"

	"github.com/pders01/fwrd/internal/storage"
)

// TestFrontView_CachesUntilStoreChanges verifies frontView memoizes the topic
// model and rebuilds only after a store mutation bumps WriteGen.
func TestFrontView_CachesUntilStoreChanges(t *testing.T) {
	srv, store := newTestServer(t)

	if err := store.SaveFeed(&storage.Feed{ID: "f1", URL: "http://example.com/feed", Title: "Example"}); err != nil {
		t.Fatalf("SaveFeed: %v", err)
	}
	if err := store.SaveArticles([]*storage.Article{
		{ID: "f1:a1", FeedID: "f1", Title: "Alpha story", Published: time.Now()},
	}); err != nil {
		t.Fatalf("SaveArticles: %v", err)
	}

	e1, en1 := srv.editorialView()
	e2, _ := srv.editorialView()
	if e1 != e2 {
		t.Fatalf("expected cached editorial edition on second call")
	}
	if en1["f1"] != "Example" {
		t.Fatalf("editorial feed name not resolved: %q", en1["f1"])
	}

	m1, n1 := srv.frontView()
	m2, _ := srv.frontView()
	if m1 != m2 {
		t.Fatalf("expected cached model on second call, got rebuild")
	}
	if n1["f1"] != "Example" {
		t.Fatalf("feed name not resolved: %q", n1["f1"])
	}

	// A new article advances WriteGen and must invalidate the cache.
	if err := store.SaveArticles([]*storage.Article{
		{ID: "f1:a2", FeedID: "f1", Title: "Beta story", Published: time.Now()},
	}); err != nil {
		t.Fatalf("SaveArticles 2: %v", err)
	}
	e3, _ := srv.editorialView()
	if e3 == e1 {
		t.Fatalf("expected editorial rebuild after store change")
	}
	m3, _ := srv.frontView()
	if m3 == m1 {
		t.Fatalf("expected rebuild after store change, got cached model")
	}

	// Stable again with no further writes.
	m4, _ := srv.frontView()
	if m4 != m3 {
		t.Fatalf("expected cached model after rebuild, got another rebuild")
	}
}

func TestEditorialCacheAgesWithoutStoreChanges(t *testing.T) {
	s, store := newTestServer(t)
	seed(t, store)
	first, _ := s.editorialView()
	topics, _ := s.frontView()
	now := time.Now()
	soon := now.Add(10 * time.Second)
	if nextEditionChange(now, []*storage.Article{{Published: soon}}) != soon {
		t.Fatal("missed publication boundary")
	}
	s.frontExpires, s.editionExpires = now, now
	updated, _ := s.editorialView()
	fresh, _ := s.frontView()
	if first == updated || topics == fresh {
		t.Fatal("expired ranking returned without a write")
	}
}
