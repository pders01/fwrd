package storage

import (
	"bytes"
	"crypto/rand"
	"errors"

	bolt "go.etcd.io/bbolt"
)

var revisionKey = []byte("search_revision_v1")

// HasPersistentStore is true only for the process owning an on-disk database.
// A memory store also uses bbolt, but must never reconcile a persistent index.
func (s *Store) HasPersistentStore() bool {
	if s == nil {
		return false
	}
	b, ok := s.backend.(*boltBackend)
	return ok && b.tempPath == ""
}

// SearchRevision is local-only: only the database owner maintains Bleve.
// A nonce distinguishes restores, forks and databases at the same sequence.
type SearchRevision struct {
	Sequence uint64
	Token    []byte
}

func (s *Store) SearchRevision() (SearchRevision, error) {
	var r SearchRevision
	b, ok := s.backend.(*boltBackend)
	if !ok {
		return r, errors.New("search revision requires local storage")
	}
	err := b.db.View(func(tx *bolt.Tx) error {
		meta := tx.Bucket(metaBucket)
		r = SearchRevision{Sequence: meta.Sequence(), Token: bytes.Clone(meta.Get(revisionKey))}
		return nil
	})
	return r, err
}

func advanceSearch(tx *bolt.Tx) error {
	meta := tx.Bucket(metaBucket)
	if _, err := meta.NextSequence(); err != nil {
		return err
	}
	return meta.Put(revisionKey, []byte(rand.Text()))
}
