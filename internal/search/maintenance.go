package search

import (
	"bytes"
	"errors"
	"fmt"
	"os"

	"github.com/pders01/fwrd/internal/storage"
)

// IndexStatus describes a local index without implicitly repairing it.
type IndexStatus struct {
	Exists    bool
	Current   bool
	Documents uint64
}

// Maintain requires exclusive local ownership of the store and the index.
// Verification checks the checkpoint and exact document membership, not ranking.
func Maintain(store *storage.Store, path, operation string) (status IndexStatus, err error) {
	if path == "" {
		return status, errors.New("no persistent search index")
	}
	if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) && operation != "rebuild" {
		if operation == "status" {
			return status, nil
		}
		return status, errors.New("index does not exist")
	}
	b, err := openEngine(store, path, false)
	if err != nil {
		return status, err
	}
	defer func() { err = errors.Join(err, b.Close()) }()
	if operation == "rebuild" {
		if rebuildErr := b.synchronize(true); rebuildErr != nil {
			return status, rebuildErr
		}
	}
	revision, err := store.SearchRevision()
	if err != nil {
		return status, err
	}
	token, err := b.idx.GetInternal(checkpointKey)
	if err != nil {
		return status, err
	}
	count, err := b.idx.DocCount()
	if err != nil {
		return status, err
	}
	status = IndexStatus{true, bytes.Equal(token, revision.Token), count}
	if operation == "verify" {
		if !status.Current {
			return status, errors.New("index checkpoint is stale")
		}
		err = b.verifyDocuments(count)
	}
	return status, err
}

func (b *bleveEngine) verifyDocuments(count uint64) error {
	var seen uint64
	check := func(id string) error {
		d, err := b.idx.Document(id)
		if err != nil {
			return err
		}
		if d == nil {
			return fmt.Errorf("missing indexed document at position %d", seen)
		}
		seen++
		return nil
	}
	feeds, err := b.store.GetAllFeeds()
	if err != nil {
		return err
	}
	for _, f := range feeds {
		if err := check(docIDForFeed(f.ID)); err != nil {
			return err
		}
	}
	cursor := ""
	for {
		page, err := b.store.GetArticlesWithCursor("", maxBatchSize, cursor)
		if err != nil {
			return err
		}
		for _, a := range page {
			if err := check(docIDForArticle(a.ID)); err != nil {
				return err
			}
			cursor = a.ID
		}
		if len(page) < maxBatchSize {
			break
		}
	}
	if seen != count {
		return fmt.Errorf("expected %d documents, found %d", seen, count)
	}
	return nil
}
