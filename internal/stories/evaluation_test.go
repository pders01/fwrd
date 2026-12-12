package stories

import (
	"encoding/csv"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Labels are event IDs, not broad subjects. Score final cluster membership
// across every unordered pair (including bridges), not the raw classifier.
func TestEvaluation(t *testing.T) {
	v, err := LoadVocabulary("en")
	require.NoError(t, err)
	for _, name := range []string{"calibration", "regression", "paraphrases", "events"} {
		t.Run(name, func(t *testing.T) {
			f, err := os.Open("testdata/" + name + ".tsv")
			require.NoError(t, err)
			defer f.Close()
			r := csv.NewReader(f)
			r.Comma = '\t'
			r.Comment = '#'
			r.FieldsPerRecord = 3
			rows, err := r.ReadAll()
			require.NoError(t, err)
			var items []Item
			for i, row := range rows {
				items = append(items, item(strconv.Itoa(i), row[1], row[2], time.Duration(i)*15*time.Minute))
			}
			for _, mode := range []string{"baseline", "english"} {
				t.Run(mode, func(t *testing.T) {
					opts := Options{Now: now}
					if mode == "english" {
						opts.Vocabulary = v
					}
					tp, fp, fn := evaluate(t, rows, items, opts)
					switch name {
					case "events":
						require.Equal(t, 6, tp+fn)
						// The baseline confuses questions and denials with reports.
						if mode == "baseline" {
							require.LessOrEqual(t, fp, 5)
							require.Positive(t, tp)
							return
						}
						require.GreaterOrEqual(t, tp, 5)
					case "paraphrases":
						require.Equal(t, 10, tp+fn)
						floor := 5
						if mode == "english" {
							floor = 7
						}
						require.GreaterOrEqual(t, tp, floor)
					default:
						require.Positive(t, tp)
						require.Zero(t, fn)
					}
					require.Zero(t, fp)
				})
			}
		})
	}
}

func evaluate(t *testing.T, rows [][]string, items []Item, opts Options) (tp, fp, fn int) {
	m := Build(items, opts)
	for i, a := range items {
		require.NotNil(t, m.ByArticle(a.Article.ID))
		for j, b := range items[:i] {
			want := rows[i][0] == rows[j][0]
			got := m.ByArticle(a.Article.ID) == m.ByArticle(b.Article.ID)
			switch {
			case want && got:
				tp++
			case got:
				fp++
				t.Logf("false merge: %s vs %s", a.Article.Title, b.Article.Title)
			case want:
				fn++
				t.Logf("missed: %s vs %s", a.Article.Title, b.Article.Title)
			}
		}
	}
	t.Logf("%d articles: TP=%d FP=%d FN=%d precision=%.1f%% recall=%.1f%%", len(items), tp, fp, fn, 100*float64(tp)/float64(max(1, tp+fp)), 100*float64(tp)/float64(max(1, tp+fn)))
	return tp, fp, fn
}
