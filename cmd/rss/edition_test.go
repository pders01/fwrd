package main

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/pders01/fwrd/internal/storage"
	"github.com/stretchr/testify/require"
)

func TestEditionStoriesCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	oldPath, oldConfig := dbPath, cfgFile
	defer func() { dbPath, cfgFile = oldPath, oldConfig }()
	dbPath, cfgFile = filepath.Join(home, "stories.db"), ""
	store, err := storage.NewLocalStoreWithTimeout(dbPath, time.Second)
	require.NoError(t, err)
	now := time.Now().UTC()
	for i, source := range []string{"wire", "paper"} {
		feed := &storage.Feed{ID: source, URL: "https://" + source + ".test/rss", Title: source}
		require.NoError(t, store.SaveFeed(feed))
		a := &storage.Article{ID: source, FeedID: source, Title: "Baltic ferry strike shuts passenger terminals", Published: now.Add(-time.Duration(i+1) * time.Hour), Read: i == 0, Starred: i == 1}
		require.NoError(t, store.SaveArticles([]*storage.Article{a}))
	}
	require.NoError(t, store.Close())
	run := func(args ...string) (string, error) {
		var buf bytes.Buffer
		cmd := newStoriesCommand()
		cmd.SetOut(&buf)
		cmd.SetErr(&buf)
		cmd.SetArgs(args)
		execErr := cmd.Execute()
		return buf.String(), execErr
	}
	out, err := run("--explain", "--json")
	require.NoError(t, err)
	require.Contains(t, out, `"grouped_articles": 2`)
	require.Contains(t, out, `"shared_terms"`)
	out, err = run("--window", "45m")
	require.NoError(t, err)
	require.Contains(t, out, "2 standalone")
	_, err = run("--window=0")
	require.ErrorContains(t, err, "--window must be positive")
	_, err = run("unexpected")
	require.Error(t, err)
	store, err = storage.NewLocalStoreWithTimeout(dbPath, time.Second)
	require.NoError(t, err)
	defer store.Close()
	for i, source := range []string{"wire", "paper"} {
		a, getErr := store.GetArticle(source)
		require.NoError(t, getErr)
		require.Equal(t, i == 0, a.Read)
		require.Equal(t, i == 1, a.Starred)
	}
}
