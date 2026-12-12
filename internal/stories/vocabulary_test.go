package stories

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestVocabulary(t *testing.T) {
	v, err := LoadVocabulary("en")
	require.NoError(t, err)
	_, err = LoadVocabulary("unknown")
	require.Error(t, err)
	for _, input := range []string{
		"[events]\nempty=[]",
		"[events]\nexit=['step down']\n[qualifiers]\nother=['Step Down']",
		"[events]\nexit=['!!']\n[qualifiers]\nother=['may']",
		"[events]\nexit=['resigns']\n[qualifiers]\nother=['may']\n[unknown]",
	} {
		_, err = compileVocabulary("en", []byte(input))
		require.Error(t, err)
	}
	h := v.recognize("Orchid FILES for <b>bankruptcy</b> protection")
	require.NotNil(t, h)
	require.Equal(t, "files for bankruptcy protection", h.Expression)
	require.Equal(t, []string{"orchid"}, h.context)
	require.Nil(t, v.recognize("Bankruptcy scare as airline buys rival"))
	require.Nil(t, v.recognize("Chief resigns after another outage"))
	require.Nil(t, v.recognize(strings.Repeat("x ", 81)+"resigns"))
	require.Nil(t, v.recognize("Die Bürgermeisterin tritt zurück"))
}

func TestVocabularyEvidence(t *testing.T) {
	v, err := LoadVocabulary("en")
	require.NoError(t, err)
	a := item("a", "one", "Portland transport chief Alex Wong resigns", 0)
	b := item("b", "two", "Alex Wong steps down as Portland transit boss", time.Hour)
	items := []Item{a, b}
	opts := Options{Now: now}
	require.Len(t, Build(items, opts).Stories, 2)
	opts.Vocabulary = v
	m := Build(items, opts)
	require.Len(t, m.Stories, 1)
	e := m.Stories[0].Evidence["b"]
	require.NotNil(t, e.Concepts)
	require.Equal(t, "resignation", e.Concepts[0].Concept)
	require.Equal(t, "resigns", e.Concepts[0].Expression)
	require.Equal(t, "steps down", e.Concepts[1].Expression)
	require.Equal(t, "shared concept, name and context", e.Signature)
	require.Less(t, e.Score, MinScore)
	slices.Reverse(items)
	require.Equal(t, m, Build(items, opts))
	for _, jsonMode := range []bool{false, true} {
		var out bytes.Buffer
		require.NoError(t, WriteReport(&out, m, jsonMode, true))
		for _, s := range []string{"resignation", "steps down", "reported"} {
			require.Contains(t, out.String(), s)
		}
	}
	b.Article.Published = now.Add(-25 * time.Hour)
	require.Len(t, Build(items, opts).Stories, 2)
}

func TestVocabularyAssertions(t *testing.T) {
	v, err := LoadVocabulary("en")
	require.NoError(t, err)
	a := item("a", "one", "Riverton city manager Lisa Lin resigns", 0)
	for _, tc := range []struct{ title, assertion string }{
		{"Riverton city manager Lisa Lin expected to resign", "speculative"},
		{"Riverton city manager Lisa Lin denies resignation", "denied"},
		{"Riverton city manager Lisa Lin won't resign", "denied"},
		{"Riverton city manager Lisa Lin to step down", "proposed"},
		{"Should Riverton city manager Lisa Lin resign?", "questioned"},
	} {
		t.Run(tc.assertion, func(t *testing.T) {
			b := item("b", "two", tc.title, time.Hour)
			m := Build([]Item{a, b}, Options{Now: now, Vocabulary: v, NearMissLimit: 2})
			require.Len(t, m.Stories, 2)
			require.Len(t, m.NearMisses, 1)
			e := m.NearMisses[0].Evidence
			require.Equal(t, "incompatible event assertions", e.Rejection)
			require.NotNil(t, e.Concepts)
			require.Equal(t, "reported", e.Concepts[0].Assertion)
			require.Equal(t, tc.assertion, e.Concepts[1].Assertion)
		})
	}
}
