//go:build storybench

package main

import (
	"bytes"
	"cmp"
	"encoding/csv"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/pders01/fwrd/internal/editorial"
	"github.com/pders01/fwrd/internal/ipc"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/pders01/fwrd/internal/stories"
	"github.com/stretchr/testify/require"
)

// Send titles, relative times and opaque ordinals to the local worker, not a
// subscription address, database key, description or article body.
type benchCase struct {
	Name                      string
	Related                   [][]int
	Published                 []int64
	Titles, Labels            []string
	Sources, IDs, Base, Vocab []int
	Eligible, Guarded, Named  [][2]int
}

func TestStoryBench(t *testing.T) {
	v, err := stories.LoadVocabulary("en")
	require.NoError(t, err)
	var data []benchCase
	ids := map[string]int{}
	add := func(name string, items []stories.Item, labels []string) {
		c := benchCase{Name: name, Labels: labels}
		base := stories.Build(items, stories.Options{})
		vocab := stories.Build(items, stories.Options{Vocabulary: v})
		sources := map[string]int{"": 0}
		for _, it := range items {
			a := it.Article
			if _, ok := sources[it.Source]; !ok {
				sources[it.Source] = len(sources)
			}
			if _, ok := ids[a.ID]; !ok {
				ids[a.ID] = len(ids)
			}
			c.IDs = append(c.IDs, ids[a.ID])
			c.Titles = append(c.Titles, a.Title)
			c.Published = append(c.Published, int64(a.Published.Sub(items[0].Article.Published)/time.Second))
			c.Sources = append(c.Sources, sources[it.Source])
		}
		index := map[string]int{}
		for i, it := range items {
			index[it.Article.ID] = i
		}
		for _, it := range items {
			if name == "related" || labels == nil {
				var links []int
				for _, other := range base.Related(it.Article.ID, 3) {
					links = append(links, index[other.Article.ID])
				}
				c.Related = append(c.Related, links)
			}
			c.Base = append(c.Base, ids[base.ByArticle(it.Article.ID).Headline.Article.ID])
			c.Vocab = append(c.Vocab, ids[vocab.ByArticle(it.Article.ID).Headline.Article.ID])
		}
		c.Eligible, c.Guarded, c.Named = stories.BenchmarkGuards(items, v)
		data = append(data, c)
	}
	root := filepath.Join("..", "..")
	for _, name := range []string{"calibration", "regression", "dev", "paraphrases", "events", "multilingual", "related"} {
		dir := filepath.Join(root, "internal", "stories", "testdata")
		if name == "dev" || name == "multilingual" || name == "related" {
			dir = filepath.Join(root, "test", "storybench")
		}
		f, openErr := os.Open(filepath.Join(dir, name+".tsv"))
		require.NoError(t, openErr)
		r := csv.NewReader(f)
		r.Comment = '#'
		r.Comma = '\t'
		r.FieldsPerRecord = 3
		rows, readErr := r.ReadAll()
		require.NoError(t, f.Close())
		require.NoError(t, readErr)
		var items []stories.Item
		var labels []string
		for i, row := range rows {
			a := &storage.Article{ID: name + strconv.Itoa(i), Title: row[2], Published: time.Unix(1700000000-int64(i)*900, 0)}
			items = append(items, stories.Item{Article: a, Source: row[1]})
			labels = append(labels, row[0])
		}
		add(name, items, labels)
	}
	if raw := os.Getenv("STORYBENCH_AS_OF"); raw != "" {
		cutoff, parseErr := time.Parse(time.RFC3339, raw)
		require.NoError(t, parseErr)
		require.False(t, cutoff.IsZero() || cutoff.After(time.Now()))
		// Use a direct IPC client: no local database fallback for this experiment.
		cfg, loadErr := loadConfig()
		require.NoError(t, loadErr)
		path, pathErr := ipc.CanonicalDBPath(configuredDBPath(cfg))
		require.NoError(t, pathErr)
		ep := ipc.NewEndpoint(path)
		client, dialErr := ipc.NewClient(ep.Address, ep.DatabaseID)
		require.NoError(t, dialErr)
		store := storage.NewRPCStore(client)
		defer store.Close()
		feeds, feedErr := store.GetAllFeeds()
		require.NoError(t, feedErr)
		err = replayCandidates(t.Context(), store, cutoff, 14, func(at time.Time, articles []*storage.Article) {
			policy := editorial.DefaultOptions()
			policy.Now = at
			edition := editorial.Build(articles, feeds, &policy)
			m := edition.ClusterStories(feeds, stories.Options{Now: at})
			var items []stories.Item
			for _, s := range m.Stories {
				items = append(items, s.Coverage...)
			}
			slices.SortFunc(items, func(a, b stories.Item) int { return cmp.Compare(a.Article.ID, b.Article.ID) })
			add(at.Format(time.DateOnly), items, nil)
		})
		require.NoError(t, err)
	}
	var buf bytes.Buffer
	require.NoError(t, json.NewEncoder(&buf).Encode(data))
	cmd := exec.CommandContext(t.Context(), "uv", "run", "--offline", "--no-project", "--script", "test/storybench/bench.py")
	cmd.Dir = root
	cmd.Stdin = &buf
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	require.NoError(t, cmd.Run())
}
