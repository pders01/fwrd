package search

import (
	"errors"

	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/debuglog"
	"github.com/pders01/fwrd/internal/storage"
)

// Open never passes an empty path to Bleve: it would select the persistent
// default index, including for ephemeral stores.
func Open(store *storage.Store, db config.DatabaseConfig) (Searcher, error) {
	if !store.HasPersistentStore() || db.Path == storage.MemoryPath || db.Path == "" {
		return NewEngine(store), nil
	}
	path := db.SearchIndex
	if path == "" {
		path = config.DerivedIndexPath(db.Path)
	}
	engine, err := NewBleveEngine(store, path)
	if err == nil {
		return engine, nil
	}
	if errors.Is(err, ErrIndexLocked) {
		return nil, err
	}
	debuglog.Warnf("search index unavailable, using basic search: %v", err)
	return NewEngine(store), nil
}
