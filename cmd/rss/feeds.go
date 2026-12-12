package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/pders01/fwrd/internal/control"
	"github.com/pders01/fwrd/internal/editorial"
	"github.com/pders01/fwrd/internal/opml"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/pders01/fwrd/internal/terminaltext"
	"github.com/spf13/cobra"
)

func listFeeds(_ *cobra.Command, _ []string) error {
	return withSession(false, func(sess *control.Session) error {
		feeds, err := sess.Store.GetAllFeeds()
		if err != nil {
			return fmt.Errorf("failed to get feeds: %w", err)
		}

		if len(feeds) == 0 {
			fmt.Println("No feeds found.")
			return nil
		}

		stats, err := sess.Store.FeedStats()
		if err != nil {
			return fmt.Errorf("failed to get feed stats: %w", err)
		}
		fmt.Printf("Found %d feeds:\n\n", len(feeds))
		for _, feed := range feeds {
			fmt.Printf("Title: %s\n", terminaltext.Safe(feed.Title))
			fmt.Printf("URL:   %s\n", terminaltext.Safe(feed.SubscriptionURL()))
			if feed.URL != feed.SubscriptionURL() {
				fmt.Printf("Fetch: %s\n", terminaltext.Safe(feed.URL))
			}
			fmt.Printf("ID:    %s\n", terminaltext.Safe(feed.ID))
			desk, _ := editorial.DeskByID(feed.DeskID)
			fmt.Printf("Desk:  %s (%s)\n", desk.Label, desk.ID)
			if !feed.SubscribedAt.IsZero() {
				fmt.Printf("Subscribed: %s\n", feed.SubscribedAt.Format("2006-01-02 15:04:05"))
			}

			fmt.Printf("Articles: %d\n", stats[feed.ID].Total)

			fmt.Printf("Last Fetched: %s\n", feed.LastFetched.Format("2006-01-02 15:04:05"))
			if feed.ETag != "" {
				fmt.Printf("ETag: %s\n", terminaltext.Safe(feed.ETag))
			}
			if feed.LastModified != "" {
				fmt.Printf("Last-Modified: %s\n", terminaltext.Safe(feed.LastModified))
			}
			fmt.Println()
		}
		return nil
	})
}

func setFeedDesk(cmd *cobra.Command, args []string) error {
	return withSession(false, func(sess *control.Session) error {
		feed, desk, err := assignFeedDesk(commandContext(cmd), sess, args[0], args[1])
		if err != nil {
			return err
		}
		fmt.Printf("Filed %s under %s (%s).\n", terminaltext.Safe(feed.Title), desk.Label, desk.ID)
		return nil
	})
}

func assignFeedDesk(ctx context.Context, sess *control.Session, urlOrID, deskID string) (*storage.Feed, editorial.Desk, error) {
	desk, ok := editorial.DeskByID(deskID)
	if !ok {
		valid := make([]string, 0, len(editorial.Desks()))
		for _, candidate := range editorial.Desks() {
			valid = append(valid, candidate.ID)
		}
		return nil, editorial.Desk{}, fmt.Errorf("unknown desk %q (choose: %s)", deskID, strings.Join(valid, ", "))
	}
	feeds, err := sess.Store.GetAllFeeds()
	if err != nil {
		return nil, editorial.Desk{}, fmt.Errorf("get feeds: %w", err)
	}
	var target *storage.Feed
	for _, feed := range feeds {
		if feed.ID == urlOrID || feed.MatchesURL(urlOrID) {
			target = feed
			break
		}
	}
	if target == nil {
		return nil, editorial.Desk{}, fmt.Errorf("feed not found: %s", urlOrID)
	}
	updated, err := sess.Feeds.SetFeedDesk(ctx, target.ID, desk.ID)
	if err != nil {
		return nil, editorial.Desk{}, fmt.Errorf("set feed desk: %w", err)
	}
	return updated, desk, nil
}

func reportEditionDiagnostics(_ *cobra.Command, _ []string) error {
	return withSession(false, func(sess *control.Session) error {
		articles, err := sess.Store.GetArticles("", editorial.DefaultCandidateLimit)
		if err != nil {
			return fmt.Errorf("get diagnostic candidates: %w", err)
		}
		feeds, err := sess.Store.GetAllFeeds()
		if err != nil {
			return fmt.Errorf("get feeds: %w", err)
		}
		opts := editorial.DefaultOptions()
		opts.Now = time.Now()
		edition := editorial.Build(articles, feeds, &opts)
		if err := editorial.WriteDiagnostics(os.Stdout, edition, &opts, editionJSON); err != nil {
			return fmt.Errorf("write diagnostics: %w", err)
		}
		return nil
	})
}

func addFeed(cmd *cobra.Command, args []string) error {
	url := args[0]

	return withSession(true, func(sess *control.Session) error {
		fmt.Printf("Adding feed: %s\n", terminaltext.Safe(url))
		feed, err := sess.Feeds.AddFeed(commandContext(cmd), url)
		if err != nil {
			return fmt.Errorf("failed to add feed: %w", err)
		}

		fmt.Printf("Successfully added feed: %s (%s)\n", terminaltext.Safe(feed.Title), terminaltext.Safe(feed.URL))
		fmt.Printf("Feed ID: %s\n", terminaltext.Safe(feed.ID))

		stats, err := sess.Store.FeedStats()
		if err != nil {
			return fmt.Errorf("failed to get feed stats: %w", err)
		}
		fmt.Printf("Articles fetched: %d\n", stats[feed.ID].Total)

		return nil
	})
}

func deleteFeed(cmd *cobra.Command, args []string) error {
	urlOrID := args[0]

	return withSession(true, func(sess *control.Session) error {
		// Find feed by URL or ID
		feeds, err := sess.Store.GetAllFeeds()
		if err != nil {
			return fmt.Errorf("failed to get feeds: %w", err)
		}

		var targetFeed *storage.Feed
		for _, feed := range feeds {
			if feed.ID == urlOrID || feed.MatchesURL(urlOrID) {
				targetFeed = feed
				break
			}
		}

		if targetFeed == nil {
			return fmt.Errorf("feed not found: %s", urlOrID)
		}

		fmt.Printf("Deleting feed: %s (%s)\n", terminaltext.Safe(targetFeed.Title), terminaltext.Safe(targetFeed.URL))

		if err := sess.Feeds.DeleteFeed(commandContext(cmd), targetFeed.ID); err != nil {
			return fmt.Errorf("failed to delete feed: %w", err)
		}

		fmt.Println("Feed deleted successfully.")
		return nil
	})
}

func exportFeeds(_ *cobra.Command, args []string) error {
	path := args[0]
	return withSession(false, func(sess *control.Session) error {
		feeds, err := sess.Store.GetAllFeeds()
		if err != nil {
			return fmt.Errorf("failed to get feeds: %w", err)
		}
		data, err := opml.Export(feeds, time.Now())
		if err != nil {
			return fmt.Errorf("failed to render OPML: %w", err)
		}
		if path == "-" {
			_, err = os.Stdout.Write(data)
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return fmt.Errorf("failed to write %s: %w", path, err)
		}
		fmt.Printf("Exported %d feed(s) to %s\n", len(feeds), path)
		return nil
	})
}

func importFeeds(cmd *cobra.Command, args []string) error {
	path := args[0]
	return withSession(true, func(sess *control.Session) error {
		var data []byte
		var err error
		if path == "-" {
			data, err = io.ReadAll(os.Stdin)
		} else {
			data, err = os.ReadFile(path)
		}
		if err != nil {
			return fmt.Errorf("failed to read %s: %w", path, err)
		}

		feeds, err := opml.Parse(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("failed to parse OPML: %w", err)
		}
		if len(feeds) == 0 {
			fmt.Println("No feeds found in OPML file.")
			return nil
		}

		summary, err := control.ImportOPML(commandContext(cmd), sess.Feeds, feeds)
		if err != nil {
			return fmt.Errorf("failed to import: %w", err)
		}
		for _, failure := range summary.Failures {
			fmt.Fprintf(os.Stderr, "  %s failed: %s\n", terminaltext.Safe(failure.URL), terminaltext.Safe(failure.Error))
		}
		fmt.Printf("Imported %d feed(s); %d skipped (already present); %d failed.\n", summary.Added, summary.Skipped, summary.Failed)
		return nil
	})
}

func refreshFeeds(cmd *cobra.Command, _ []string) error {
	return withSession(true, func(sess *control.Session) error {
		if forceRefresh {
			fmt.Println("Force refresh enabled - bypassing refresh interval and HTTP validators")
		}

		fmt.Println("Refreshing all feeds...")
		summary, err := sess.Feeds.RefreshAllFeeds(commandContext(cmd), forceRefresh)
		return writeRefreshSummary(cmd.OutOrStdout(), summary, err)
	})
}
