package main

import (
	"fmt"
	"time"

	"github.com/pders01/fwrd/internal/control"
	"github.com/pders01/fwrd/internal/editorial"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/pders01/fwrd/internal/stories"
	"github.com/spf13/cobra"
)

// Both reports inspect the same source-balanced selection and publication
// cutoff. A remote session reads via IPC without opening the owner's index.
func withEdition(fn func(*editorial.Edition, []*storage.Feed, editorial.Options) error) error {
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
		return fn(editorial.Build(articles, feeds, &opts), feeds, opts)
	})
}

func reportEditionDiagnostics(cmd *cobra.Command, _ []string) error {
	return withEdition(func(e *editorial.Edition, _ []*storage.Feed, opts editorial.Options) error {
		if err := editorial.WriteDiagnostics(cmd.OutOrStdout(), e, &opts, editionJSON); err != nil {
			return fmt.Errorf("write diagnostics: %w", err)
		}
		return nil
	})
}

func newStoriesCommand() *cobra.Command {
	var asJSON, explain bool
	var window time.Duration
	var nearMisses int
	cmd := &cobra.Command{
		Use:   "stories",
		Short: "Inspect experimental cross-source story groups without changing the edition",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if nearMisses < 0 || nearMisses > 50 {
				return fmt.Errorf("--near-misses must be between 0 and 50")
			}
			if window <= 0 {
				return fmt.Errorf("--window must be positive")
			}
			return withEdition(func(e *editorial.Edition, feeds []*storage.Feed, opts editorial.Options) error {
				model := e.ClusterStories(feeds, stories.Options{Now: opts.Now, Window: window, NearMissLimit: nearMisses})
				return stories.WriteReport(cmd.OutOrStdout(), model, asJSON, explain)
			})
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit machine-readable JSON")
	cmd.Flags().BoolVar(&explain, "explain", false, "show why articles matched the representative headline")
	cmd.Flags().IntVar(&nearMisses, "near-misses", 0, "show up to N similar but ungrouped pairs (0–50)")
	cmd.Flags().DurationVar(&window, "window", stories.DefaultWindow, "maximum time between any two articles in a story")
	return cmd
}
