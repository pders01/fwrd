package tui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/pders01/fwrd/internal/storage"
)

// Submissions and navigation away from the form supersede outstanding UI
// requests, not the underlying storage commits.
func (a *App) nextMutation() uint64 { a.mutationSeq++; return a.mutationSeq }
func (a *App) staleMutation(seq uint64, id string, target *storage.Feed) bool {
	return seq != 0 && (seq != a.mutationSeq || id != "" && target != nil && target.ID != id)
}
func (a *App) reconcileMutation(notAttempted bool) tea.Cmd {
	if notAttempted {
		return nil
	}
	return a.reconcileFeeds()
}
