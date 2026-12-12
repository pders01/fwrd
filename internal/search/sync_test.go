package search

import (
	"fmt"
	"testing"

	"github.com/blevesearch/bleve/v2"
	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/stretchr/testify/require"
)

type baseIndex = bleve.Index
type failingIndex struct{ baseIndex }

func (f failingIndex) Batch(*bleve.Batch) error { return fmt.Errorf("simulated failed index write") }

func TestReopenReconcilesUnacknowledgedCommits(t *testing.T) {
	store, b, path := testBleve(t)
	f := &storage.Feed{ID: "first", Title: "oldtitle"}
	require.NoError(t, store.SaveFeed(f))
	b.OnDataUpdated(f, nil)
	require.NoError(t, b.syncErr)
	// A failed batch must not be hidden by a later successful notification.
	b.idx = failingIndex{b.idx}
	f.Title = "replacement"
	require.NoError(t, store.SaveFeed(f))
	b.OnDataUpdated(f, nil)
	require.Error(t, b.syncErr)
	b.idx = b.idx.(failingIndex).baseIndex
	other := &storage.Feed{ID: "second", Title: "newtitle"}
	require.NoError(t, store.SaveFeed(other))
	b.OnDataUpdated(other, nil)
	require.NoError(t, b.Close())
	eng, err := newBleveEngine(store, path, true)
	require.NoError(t, err)
	b = eng.(*bleveEngine)
	defer b.Close()
	for q, n := range map[string]int{"replacement": 1, "newtitle": 1, "oldtitle": 0} {
		results, searchErr := b.Search(q, 10)
		require.NoError(t, searchErr)
		require.Len(t, results, n)
	}
	r, err := store.SearchRevision()
	require.NoError(t, err)
	token, err := b.idx.GetInternal(checkpointKey)
	require.NoError(t, err)
	require.Equal(t, r.Token, token)
}

func TestInterruptedScopeCannotCertifyPartialIndex(t *testing.T) {
	store, b, path := testBleve(t)
	f := &storage.Feed{ID: "f", Title: "example"}
	articles := make([]*storage.Article, maxBatchSize+1)
	for i := range articles {
		articles[i] = &storage.Article{ID: fmt.Sprint(i), FeedID: "f", Title: "headline"}
	}
	_, err := store.CommitFeed(f, articles, true)
	require.NoError(t, err)
	b.BeginBatch()
	b.OnDataUpdated(f, articles)
	token, err := b.idx.GetInternal(checkpointKey)
	require.NoError(t, err)
	require.Empty(t, token)
	b.CommitBatch()
	require.NoError(t, b.syncErr)
	require.NoError(t, b.Close())
	require.NoError(t, store.DeleteFeed(f.ID))
	eng, err := newBleveEngine(store, path, true)
	require.NoError(t, err)
	defer eng.(*bleveEngine).Close()
	count, err := eng.(*bleveEngine).DocCount()
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestIndexMaintenance(t *testing.T) {
	store, b, path := testBleve(t)
	require.NoError(t, b.Close())
	require.NoError(t, store.SaveFeed(&storage.Feed{ID: "first", Title: "testing"}))
	status, err := Maintain(store, path, "status")
	require.NoError(t, err)
	require.False(t, status.Current)
	_, err = Maintain(store, path, "verify")
	require.Error(t, err)
	status, err = Maintain(store, path, "rebuild")
	require.NoError(t, err)
	require.True(t, status.Current)
	require.EqualValues(t, 1, status.Documents)
	_, err = Maintain(store, path, "verify")
	require.NoError(t, err)
}

func TestMemoryStoreCannotReconcileDiskIndexWithStaleConfig(t *testing.T) {
	store, b, path := testBleve(t)
	f := &storage.Feed{ID: "first", Title: "persistent"}
	require.NoError(t, store.SaveFeed(f))
	b.OnDataUpdated(f, nil)
	require.NoError(t, b.Close())

	memory, err := storage.NewStore(storage.MemoryPath)
	require.NoError(t, err)
	defer memory.Close()
	cfg := config.DatabaseConfig{Path: "stale.db", SearchIndex: path}
	engine, err := Open(memory, cfg)
	require.NoError(t, err)
	require.IsType(t, &Engine{}, engine)
	_, err = Maintain(memory, path, "rebuild")
	require.Error(t, err)
	status, err := Maintain(store, path, "verify")
	require.NoError(t, err)
	require.EqualValues(t, 1, status.Documents)
}
