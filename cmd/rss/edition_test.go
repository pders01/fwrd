package main

import (
	"bytes"
	"encoding/json"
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
	require.NotContains(t, out, `"vocabulary"`)
	out, err = run("--vocabulary", "en", "--json")
	require.NoError(t, err)
	require.Contains(t, out, `"vocabulary": "en"`)
	out, err = run("--window", "45m")
	require.NoError(t, err)
	require.Contains(t, out, "2 standalone")
	_, err = run("--window=0")
	require.ErrorContains(t, err, "--window must be positive")
	for _, flag := range []string{"--vocabulary=xx", "--days=0", "--days=15", "--near-misses=-1", "--near-misses=51", "--as-of=tomorrow", "--as-of=9999-12-01T00:00:00Z"} {
		_, err = run(flag)
		require.Error(t, err, flag)
	}
	out, err = run("--days=2", "--vocabulary=en", "--as-of", now.Add(-time.Hour).Format(time.RFC3339Nano), "--near-misses=1", "--json")
	require.NoError(t, err)
	require.Equal(t, 2, bytes.Count([]byte(out), []byte(`"vocabulary": "en"`)))
	var reports []struct {
		AsOf       time.Time `json:"as_of"`
		Candidates int
		Grouped    int `json:"grouped_articles"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &reports))
	require.Len(t, reports, 2)
	require.Equal(t, 2, reports[0].Candidates)
	require.Equal(t, 2, reports[0].Grouped)
	require.Equal(t, 0, reports[1].Candidates)
	require.Equal(t, now.Add(-25*time.Hour), reports[1].AsOf)
	out, err = run("--as-of", now.Add(-90*time.Minute).Format(time.RFC3339Nano))
	require.NoError(t, err)
	require.Contains(t, out, "Publication replay:")
	require.Contains(t, out, "1 standalone")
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
