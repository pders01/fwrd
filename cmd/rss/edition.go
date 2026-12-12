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
	var nearMisses, days int
	var asOf, language string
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
			if days < 1 || days > 14 {
				return fmt.Errorf("--days must be between 1 and 14")
			}
			options := stories.Options{Window: window, NearMissLimit: nearMisses}
			if cmd.Flags().Changed("vocabulary") {
				vocab, err := stories.LoadVocabulary(language)
				if err != nil {
					return err
				}
				options.Vocabulary = vocab
			}
			if cmd.Flags().Changed("as-of") || cmd.Flags().Changed("days") {
				cutoff := time.Now()
				if cmd.Flags().Changed("as-of") {
					parsed, err := time.Parse(time.RFC3339, asOf)
					if err != nil || parsed.After(cutoff) || !parsed.Add(-time.Duration(days-1)*24*time.Hour).After(time.Time{}) {
						return fmt.Errorf("--as-of must be a past RFC3339 timestamp")
					}
					cutoff = parsed
				}
				options.Now = cutoff.UTC()
				return runReplay(cmd, options, days, asJSON, explain)
			}
			return withEdition(func(e *editorial.Edition, feeds []*storage.Feed, opts editorial.Options) error {
				options.Now = opts.Now
				model := e.ClusterStories(feeds, options)
				return stories.WriteReport(cmd.OutOrStdout(), model, asJSON, explain)
			})
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit machine-readable JSON")
	cmd.Flags().BoolVar(&explain, "explain", false, "show why articles matched the representative headline")
	cmd.Flags().StringVar(&language, "vocabulary", "", "try an embedded event vocabulary (en only; off by default)")
	cmd.Flags().StringVar(&asOf, "as-of", "", "reconstruct by publication time at this RFC3339 cutoff")
	cmd.Flags().IntVar(&days, "days", 1, "reconstruct 1–14 daily editions ending at --as-of (default now)")
	cmd.Flags().IntVar(&nearMisses, "near-misses", 0, "show up to N similar but ungrouped pairs (0–50)")
	cmd.Flags().DurationVar(&window, "window", stories.DefaultWindow, "maximum time between any two articles in a story")
	return cmd
}
