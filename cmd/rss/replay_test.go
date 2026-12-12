package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/pders01/fwrd/internal/editorial"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/stretchr/testify/require"
)

type replayPages struct {
	articles []*storage.Article
	pos      int
}

func (p *replayPages) GetArticlesWithCursor(_ string, limit int, cursor string) ([]*storage.Article, error) {
	if p.pos > 0 && cursor != p.articles[p.pos-1].ID {
		return nil, fmt.Errorf("cursor mismatch")
	}
	start := p.pos
	p.pos = min(len(p.articles), p.pos+limit)
	return p.articles[start:p.pos], nil
}

func TestReplayWalksOnceAndRefills(t *testing.T) {
	start := time.Date(2026, 1, 7, 9, 0, 0, 0, time.UTC)
	p := &replayPages{}
	// More than one full candidate window postdates the first cutoff.
	for i := -2200; i < 3500; i++ {
		p.articles = append(p.articles, &storage.Article{ID: fmt.Sprint(i), Published: start.Add(-time.Duration(i) * time.Minute), Content: "large body"})
	}
	p.articles = append(p.articles, &storage.Article{ID: "undated"})
	var day int
	err := replayCandidates(t.Context(), p, start, 4, func(at time.Time, articles []*storage.Article) {
		offset := day * 1440
		require.Equal(t, start.Add(-time.Duration(day)*24*time.Hour), at)
		want := min(editorial.DefaultCandidateLimit, max(0, 3500-offset))
		require.Len(t, articles, want)
		for i, a := range articles {
			require.Equal(t, fmt.Sprint(i+offset), a.ID)
			require.Empty(t, a.Content)
		}
		day++
	})
	require.NoError(t, err)
	require.Equal(t, 4, day)
	require.Equal(t, "large body", p.articles[2200].Content)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, replayCandidates(ctx, p, start, 1, nil), context.Canceled)
}
