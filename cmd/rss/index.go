package main

import (
	"fmt"
	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/search"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/spf13/cobra"
)

func init() {
	index := &cobra.Command{Use: "index", Short: "Inspect or rebuild the local search index (stop serve first)"}
	for _, op := range []string{"status", "verify", "rebuild"} {
		index.AddCommand(&cobra.Command{Use: op, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			return withStoreAndConfig(func(store *storage.Store, cfg *config.Config) error {
				status, err := search.Maintain(store, cfg.Database.SearchIndex, op)
				if err != nil {
					return err
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Index: %q · exists: %t · current: %t · documents: %d\n", cfg.Database.SearchIndex, status.Exists, status.Current, status.Documents)
				return err
			})
		}})
	}
	rootCmd.AddCommand(index)
}
