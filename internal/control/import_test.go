package control

import (
	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/opml"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestImportUsesResolvedIdentity(t *testing.T) {
	session, err := OpenSession(storage.MemoryPath, config.TestConfig())
	require.NoError(t, err)
	defer session.Close()
	require.NoError(t, session.Store.SaveFeed(&storage.Feed{ID: "first", URL: "https://site.test/rss"}))
	summary, err := ImportOPML(t.Context(), session.Feeds, []opml.Feed{{URL: "site.test/rss", DeskID: "world"}, {URL: "https://site.test/rss", DeskID: "business"}})
	require.NoError(t, err)
	require.Zero(t, summary.Added)
	require.Equal(t, 2, summary.Skipped)
	f, err := session.Store.GetFeed("first")
	require.NoError(t, err)
	require.Equal(t, "business", f.DeskID)
}
