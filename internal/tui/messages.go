package tui

import (
	"github.com/pders01/fwrd/internal/storage"
)

type feedsLoadedMsg struct {
	feeds []*storage.Feed
	seq   uint64
}

type articlesLoadedMsg struct {
	feedID     string
	seq        uint64
	err        error
	articles   []*storage.Article
	cursor     string
	appendPage bool
	hasMore    bool
}

// articleReadToggledMsg reports the result of an in-place read-state
// flip. The handler mutates the article's Read field on the Update
// goroutine; the list re-reads it on the next render frame so no
// SetItem call is needed and the user's selection / scroll position
// stays put — unlike a full loadArticles reload which resets both.
type articleReadToggledMsg struct {
	articleID string
	seq       uint64
	err       error
	read      bool
}

// articleStarToggledMsg reports the result of an in-place star-state flip,
// mirroring articleReadToggledMsg: the article's Starred field is mutated
// on the Update goroutine and re-read on the next render frame, so the
// list updates without a reload and the selection stays put.
type articleStarToggledMsg struct {
	articleID string
	seq       uint64
	err       error
	starred   bool
}

type articleRenderedMsg struct {
	articleID string
	seq       uint64
	content   string
	err       error
}

type feedAddedMsg struct {
	seq          uint64
	err          error
	added        int
	title        string
	notAttempted bool // local validation/unavailable operations cannot have committed
}

type errorMsg struct {
	err           error
	refreshSeq    uint64 // nonzero only for bulk-refresh failures
	feedsSeq      uint64 // nonzero only for feed-metadata read failures
	preserveError bool   // a failed mutation's reconciliation must not displace errors
}

type feedDeletedMsg struct {
	seq          uint64
	id           string
	err          error
	notAttempted bool
}

type searchResultsMsg struct {
	seq       int
	articleID string
	results   []searchResultItem
	err       error
}

type feedRenamedMsg struct {
	seq          uint64
	id           string
	err          error
	notAttempted bool
}

// refreshDoneMsg summarizes a refresh operation outcome
type refreshDoneMsg struct {
	seq           uint64
	updatedFeeds  int
	addedArticles int
	errors        int
	docCount      int
}

// searchDebounceFireMsg is emitted after a short delay to trigger a debounced search.
type searchDebounceFireMsg struct {
	seq int
}
