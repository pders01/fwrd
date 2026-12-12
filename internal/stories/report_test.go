package stories

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReport(t *testing.T) {
	a := item("secret-id", "wire\x1b[2J", "Avery Silva, novelist and winner of the Linden prize, dies at 89", 0)
	b := item("b", "daily", "Avery Silva, RIP", time.Hour)
	a.Article.Title += "\n\x1b[32m"
	a.Article.Description = "private description"
	a.Article.URL = "https://example.test/secret"
	b.Desk = "culture\n\x1b[2K"
	c := item("c", "paper", "unrelated standalone title", 0)
	m := Build([]Item{a, b, c}, Options{Now: now})
	for _, asJSON := range []bool{false, true} {
		for _, explain := range []bool{false, true} {
			var out bytes.Buffer
			require.NoError(t, WriteReport(&out, m, asJSON, explain))
			s := out.String()
			for _, excluded := range []string{"secret", "private description", "unrelated standalone", "\x1b"} {
				require.NotContains(t, s, excluded)
			}
			if !asJSON {
				require.Contains(t, s, "3 articles · 2 distinct stories · 33.3% fewer headlines")
				require.Contains(t, s, "Multi-source groups: 1 · grouped articles: 2 · 1 standalone")
				require.Contains(t, s, "daily [culture]")
				require.Equal(t, explain, bytes.Contains(out.Bytes(), []byte("Event signature: shared event and name phrase")))
				continue
			}
			var r report
			require.NoError(t, json.Unmarshal(out.Bytes(), &r))
			require.Equal(t, 3, r.Articles)
			require.Equal(t, 2, r.Grouped)
			require.Equal(t, 1, r.Standalone)
			require.Len(t, r.Groups, 1)
			g := r.Groups[0]
			require.Equal(t, 2, g.SourceCount)
			require.Equal(t, m.ByArticle("b").ID, g.ID)
			require.Len(t, g.Coverage, 2)
			require.True(t, g.Coverage[0].Representative)
			require.Nil(t, g.Coverage[0].Match)
			if explain {
				require.NotNil(t, g.Coverage[1].Match)
				require.Equal(t, "shared event and name phrase", g.Coverage[1].Match.Signature)
				require.Equal(t, []string{"avery", "silva"}, g.Coverage[1].Match.Anchors)
			} else {
				require.NotContains(t, s, `"match"`)
			}
		}
	}
}

func TestEmptyReportAndWriteErrors(t *testing.T) {
	m := Build(nil, Options{})
	var out bytes.Buffer
	require.NoError(t, WriteReport(&out, m, true, true))
	require.Contains(t, out.String(), `"groups": []`)
	for _, jsonMode := range []bool{true, false} {
		require.ErrorIs(t, WriteReport(brokenWriter{}, m, jsonMode, false), io.ErrClosedPipe)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
