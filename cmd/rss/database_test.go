package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/search"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/stretchr/testify/require"
)

func TestDatabaseIndexIdentity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	old := dbPath
	defer func() { dbPath = old }()
	path := filepath.Join(home, ".fwrd", "fwrd.db")
	cfg, err := config.Load("")
	require.NoError(t, err)
	for _, dbPath = range []string{"", path, "~/.fwrd/fwrd.db"} {
		require.NoError(t, resolveDatabase(cfg))
		require.Equal(t, filepath.Join(home, ".fwrd", "index.bleve"), cfg.Database.SearchIndex)
	}
	selected := filepath.Join(home, ".fwrd", "custom.bleve")
	cfg.Database.ExplicitIndex = true
	cfg.Database.SearchIndex = selected
	require.NoError(t, resolveDatabase(cfg))
	require.Equal(t, selected, cfg.Database.SearchIndex)
	dbPath = storage.MemoryPath
	store, err := getStore(cfg)
	require.NoError(t, err)
	defer store.Close()
	engine, err := search.Open(store, cfg.Database)
	require.NoError(t, err)
	require.IsType(t, &search.Engine{}, engine)
	_, err = os.Stat(filepath.Join(home, ".fwrd", "index.bleve"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
