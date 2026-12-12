package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/pders01/fwrd/internal/control"
	"github.com/pders01/fwrd/internal/editorial"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/pders01/fwrd/internal/stories"
	"github.com/spf13/cobra"
)

func runReplay(cmd *cobra.Command, opts stories.Options, days int, asJSON, explain bool) error {
	return withSession(false, func(sess *control.Session) error {
		feeds, err := sess.Store.GetAllFeeds()
		if err != nil {
			return fmt.Errorf("get feeds: %w", err)
		}
		reports := make([]stories.Report, 0, days)
		err = replayCandidates(cmd.Context(), sess.Store, opts.Now, days, func(cutoff time.Time, articles []*storage.Article) {
			policy := editorial.DefaultOptions()
			policy.Now = cutoff
			opts.Now = cutoff
			edition := editorial.Build(articles, feeds, &policy)
			report := stories.NewReport(edition.ClusterStories(feeds, opts), explain)
			report.Replay = &stories.Replay{AsOf: cutoff, Candidates: len(articles)}
			reports = append(reports, report)
		})
		if err != nil {
			return err
		}
		w := cmd.OutOrStdout()
		if asJSON {
			enc := json.NewEncoder(w)
			enc.SetIndent("", "  ")
			return enc.Encode(reports)
		}
		for i := range reports {
			if writeErr := reports[i].WriteText(w, explain); writeErr != nil {
				return writeErr
			}
		}
		return nil
	})
}

type articlePages interface {
	GetArticlesWithCursor(feedID string, limit int, cursor string) ([]*storage.Article, error)
}

// Walk the newest-first index once, not once per edition. Retain at most
// one candidate window plus one page. Publication time is inclusive; we
// cannot reconstruct when a feed was fetched or what text it contained then.
func replayCandidates(ctx context.Context, store articlePages, cutoff time.Time, days int, emit func(time.Time, []*storage.Article)) error {
	const pageSize = 256
	const scanLimit = 50000
	var candidates []*storage.Article
	var cursor string
	scanned := 0
	advance := func() {
		emit(cutoff, candidates)
		days--
		cutoff = cutoff.Add(-24 * time.Hour)
		for len(candidates) > 0 && candidates[0].Published.After(cutoff) {
			candidates[0] = nil
			candidates = candidates[1:]
		}
	}
	for days > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if scanned >= scanLimit {
			return fmt.Errorf("replay exceeds %d stored articles; choose a more recent cutoff", scanLimit)
		}
		limit := min(pageSize, scanLimit-scanned)
		page, err := store.GetArticlesWithCursor("", limit, cursor)
		if err != nil {
			return fmt.Errorf("read replay candidates: %w", err)
		}
		scanned += len(page)
		for _, a := range page {
			if a.Published.IsZero() || a.Published.After(cutoff) {
				continue
			}
			// Keep large reader bodies out of the sliding window.
			candidate := *a
			candidate.Content = ""
			candidate.MediaURLs = nil
			candidates = append(candidates, &candidate)
			for days > 0 && len(candidates) == editorial.DefaultCandidateLimit {
				advance()
			}
			if days == 0 {
				return nil
			}
		}
		if len(page) < limit {
			for days > 0 {
				advance()
			}
			return nil
		}
		next := page[len(page)-1].ID
		if next == "" || next == cursor {
			return fmt.Errorf("invalid replay cursor")
		}
		cursor = next
	}
	return nil
}
