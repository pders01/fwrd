// Package control provides the shared FeedOperations interface and the
// session abstraction that CLI commands use to access storage and feed
// lifecycle operations, whether locally or over IPC.
package control

import (
	"context"
	"fmt"
	"github.com/pders01/fwrd/internal/opml"
	"time"

	"github.com/pders01/fwrd/internal/feed"
	"github.com/pders01/fwrd/internal/storage"
)

// FeedOperations groups feed lifecycle methods that must run in the
// database-owning process so that plugins, Bleve notifications, and
// audit logging are all driven by the serve-side manager.
type FeedOperations interface {
	AddFeed(ctx context.Context, url string) (*storage.Feed, error)
	RefreshFeed(ctx context.Context, id string, force bool) error
	RefreshAllFeeds(ctx context.Context, force bool) (feed.RefreshSummary, error)
	DeleteFeed(ctx context.Context, id string) error
	ImportFeeds(ctx context.Context, urls []string) (ImportSummary, error)
}

// Subscriptions is the application contract supplied by both session types.
type Subscriptions interface {
	FeedOperations
	SetFeedDesk(context.Context, string, string) (*storage.Feed, error)
	RenameFeed(context.Context, string, string) (*storage.Feed, error)
}

// ImportSummary reports the outcome of ImportFeeds.
type ImportSummary struct {
	FeedIDs  []string `json:"feed_ids,omitempty"` // aligned with request URLs; empty on failure
	Added    int
	Skipped  int
	Failed   int
	Failures []ImportFailure `json:"failures,omitempty"`
}

// ImportFailure identifies a URL that could not be added.
type ImportFailure struct {
	URL   string `json:"url"`
	Error string `json:"error"`
}

// LocalOps is the local (non-IPC) FeedOperations implementation that
// delegates directly to feed.Manager and storage.Store.
type LocalOps struct {
	Store   *storage.Store
	Manager *feed.Manager
}

func (l *LocalOps) AddFeed(ctx context.Context, url string) (*storage.Feed, error) {
	return l.Manager.AddFeedContext(ctx, url)
}

func (l *LocalOps) RefreshFeed(ctx context.Context, id string, force bool) error {
	previous := l.Manager.ForceRefresh()
	l.Manager.SetForceRefresh(force)
	defer l.Manager.SetForceRefresh(previous)
	return l.Manager.RefreshFeedContext(ctx, id)
}

func (l *LocalOps) RefreshAllFeeds(ctx context.Context, force bool) (feed.RefreshSummary, error) {
	previous := l.Manager.ForceRefresh()
	l.Manager.SetForceRefresh(force)
	defer l.Manager.SetForceRefresh(previous)
	return l.Manager.RefreshAllFeedsContext(ctx)
}

func (l *LocalOps) DeleteFeed(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.Manager.DeleteFeed(id)
}

// SaveFeed performs a primitive storage mutation and emits the same search
// notification as a manager-driven operation.
func (l *LocalOps) SaveFeed(value *storage.Feed) error {
	if err := l.Store.SaveFeed(value); err != nil {
		return err
	}
	l.Manager.NotifyDataUpdated(value, nil)
	return nil
}

// SaveArticles performs a primitive storage mutation and updates search.
func (l *LocalOps) SaveArticles(articles []*storage.Article) error {
	if err := l.Store.SaveArticles(articles); err != nil {
		return err
	}
	l.Manager.NotifyDataUpdated(nil, articles)
	return nil
}

// MergeArticles refreshes article content and indexes the committed records.
func (l *LocalOps) MergeArticles(articles []*storage.Article) ([]*storage.Article, error) {
	saved, err := l.Store.MergeArticles(articles)
	if err != nil {
		return nil, err
	}
	l.Manager.NotifyDataUpdated(nil, saved)
	return saved, nil
}

// CommitFeed publishes only committed feed/article state to search listeners.
func (l *LocalOps) CommitFeed(value *storage.Feed, articles []*storage.Article, createOnly bool) ([]*storage.Article, error) {
	saved, err := l.Store.CommitFeed(value, articles, createOnly)
	if err != nil {
		return nil, err
	}
	committed, err := l.Store.GetFeed(value.ID)
	if err != nil {
		return nil, err
	}
	l.Manager.NotifyDataUpdated(committed, saved)
	return saved, nil
}

// CommitFeedCounted publishes all merged records, not just new insertions.
func (l *LocalOps) CommitFeedCounted(value *storage.Feed, articles []*storage.Article, createOnly bool) (storage.FeedCommitResult, error) {
	result, err := l.Store.CommitFeedCounted(value, articles, createOnly)
	if err != nil {
		return storage.FeedCommitResult{}, err
	}
	committed, err := l.Store.GetFeed(value.ID)
	if err != nil {
		return storage.FeedCommitResult{}, err
	}
	l.Manager.NotifyDataUpdated(committed, result.Articles)
	return result, nil
}

// SetFeedError records health without publishing a failed refresh to listeners.
func (l *LocalOps) SetFeedError(id, message string, at time.Time) (*storage.Feed, error) {
	return l.Store.SetFeedError(id, message, at)
}

// SetFeedDesk atomically changes a feed's desk and updates search.
func (l *LocalOps) SetFeedDesk(id, deskID string) (*storage.Feed, error) {
	value, err := l.Store.SetFeedDesk(id, deskID)
	if err != nil {
		return nil, err
	}
	l.Manager.NotifyDataUpdated(value, nil)
	return value, nil
}

// RenameFeed atomically changes a feed's title override and updates search.
func (l *LocalOps) RenameFeed(id, title string) (*storage.Feed, error) {
	value, err := l.Store.RenameFeed(id, title)
	if err != nil {
		return nil, err
	}
	l.Manager.NotifyDataUpdated(value, nil)
	return value, nil
}

func (l *LocalOps) ImportFeeds(ctx context.Context, urls []string) (ImportSummary, error) {
	if err := ctx.Err(); err != nil {
		return ImportSummary{}, err
	}
	// Snapshot existing URLs so already-subscribed feeds are skipped.
	existing, err := l.Store.GetAllFeeds()
	if err != nil {
		return ImportSummary{}, err
	}
	have := make(map[string]string, 2*len(existing))
	for _, f := range existing {
		have[f.URL] = f.ID
		have[f.SubscriptionURL()] = f.ID
	}
	summary := ImportSummary{FeedIDs: make([]string, len(urls))}
	for i, u := range urls {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		if id := have[u]; id != "" {
			summary.FeedIDs[i] = id
			summary.Skipped++
			continue
		}
		f, created, err := l.Manager.Subscribe(ctx, u)
		if err != nil {
			if ctx.Err() != nil {
				return summary, ctx.Err()
			}
			summary.Failed++
			summary.Failures = append(summary.Failures, ImportFailure{URL: u, Error: err.Error()})
			continue
		}
		have[u], have[f.URL], have[f.SubscriptionURL()] = f.ID, f.ID, f.ID
		summary.FeedIDs[i] = f.ID
		if created {
			summary.Added++
		} else {
			summary.Skipped++
		}
	}
	return summary, nil
}

// ImportOPML applies desk assignments to the identities returned by the
// database owner, including normalized and plugin-resolved duplicates.
func ImportOPML(ctx context.Context, ops Subscriptions, entries []opml.Feed) (ImportSummary, error) {
	urls := make([]string, len(entries))
	for i, f := range entries {
		urls[i] = f.URL
	}
	summary, err := ops.ImportFeeds(ctx, urls)
	if err != nil {
		return summary, err
	}
	for i, item := range entries {
		if item.DeskID == "" {
			continue
		}
		if len(summary.FeedIDs) != len(entries) {
			return summary, fmt.Errorf("cannot restore desks: missing subscription identities; upgrade serve")
		}
		if id := summary.FeedIDs[i]; id != "" {
			if _, err := ops.SetFeedDesk(ctx, id, item.DeskID); err != nil {
				return summary, fmt.Errorf("restore desk: %w", err)
			}
		}
	}
	return summary, nil
}
