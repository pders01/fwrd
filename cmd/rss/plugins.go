package main

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/pders01/fwrd/internal/plugins"
	pluginlua "github.com/pders01/fwrd/internal/plugins/lua"
	"github.com/pders01/fwrd/internal/terminaltext"
	"github.com/spf13/cobra"
)

func listPlugins(_ *cobra.Command, _ []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	dir := pluginlua.DefaultPluginDir()
	if seedErr := pluginlua.EnsureDefaults(dir); seedErr != nil {
		logger.Warn("seeding default lua plugins", "dir", dir, "err", seedErr)
	}

	reg := plugins.NewRegistry(cfg.Feed.HTTPTimeout)
	bindings := pluginlua.Bindings{Logger: pluginLogger{}}
	if _, err := pluginlua.LoadAndRegister(reg, dir, bindings); err != nil {
		return fmt.Errorf("loading plugins (%s): %w", dir, err)
	}

	loaded := reg.ListPlugins()
	fmt.Printf("Plugin directory: %s\n\n", dir)
	if len(loaded) == 0 {
		fmt.Println("No plugins loaded. Drop *.lua files into the directory and rerun.")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tPRIORITY\tPATH")
	for _, p := range loaded {
		path := ""
		if pp, ok := p.(interface{ Path() string }); ok {
			path = pp.Path()
		}
		fmt.Fprintf(w, "%s\t%d\t%s\n", terminaltext.Safe(p.Name()), p.Priority(), terminaltext.Safe(path))
	}
	return w.Flush()
}
