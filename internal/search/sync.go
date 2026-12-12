package search

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/search/query"
	"github.com/pders01/fwrd/internal/debuglog"
)

var checkpointKey = []byte("fwrd.search.v1")

// The coordinator serializes writes with notifications. Within a bulk scope
// only its final flush may acknowledge the store (workers commit in parallel).
func (b *bleveEngine) finishUpdate(batch *bleve.Batch) {
	revision, err := b.store.SearchRevision()
	if err != nil {
		b.failSync(err)
		return
	}
	if revision.Sequence > b.revision.Sequence+b.events {
		b.failSync(fmt.Errorf("missed search updates since revision %d", b.revision.Sequence))
		return
	}
	batch.SetInternal(checkpointKey, revision.Token)
	if err := b.idx.Batch(batch); err != nil {
		b.failSync(err)
		return
	}
	b.events = 0
	b.revision = revision
}

// A later successful notification cannot certify an earlier failed batch.
func (b *bleveEngine) failSync(err error) {
	b.syncErr = err
	debuglog.Errorf("search index out of sync; using basic search until reopen: %v", err)
}

func (b *bleveEngine) synchronize(force bool) error {
	revision, err := b.store.SearchRevision()
	if err != nil {
		return err
	}
	token, err := b.idx.GetInternal(checkpointKey)
	if err != nil {
		return err
	}
	if force || !bytes.Equal(token, revision.Token) {
		if err := b.idx.DeleteInternal(checkpointKey); err != nil {
			return err
		}
		if err := b.removeMatching(bleve.NewMatchAllQuery()); err != nil {
			return err
		}
		if err := b.reindexAll(); err != nil {
			return err
		}
		if err := b.idx.SetInternal(checkpointKey, revision.Token); err != nil {
			return err
		}
	}
	b.revision = revision
	return nil
}

// Always delete the first page: offsets change as documents disappear.
func (b *bleveEngine) removeMatching(q query.Query) error {
	var previous uint64
	for {
		res, err := b.idx.Search(bleve.NewSearchRequestOptions(q, maxBatchSize, 0, false))
		if err != nil {
			return err
		}
		if res.Total == 0 {
			return nil
		}
		if previous != 0 && res.Total >= previous {
			return fmt.Errorf("search deletion made no progress")
		}
		previous = res.Total
		batch := b.idx.NewBatch()
		for _, hit := range res.Hits {
			if !strings.HasPrefix(hit.ID, docPrefixArticle) && !strings.HasPrefix(hit.ID, docPrefixFeed) {
				return fmt.Errorf("unexpected document in fwrd index")
			}
			batch.Delete(hit.ID)
		}
		if err := b.commitBatch(batch); err != nil {
			return err
		}
	}
}
