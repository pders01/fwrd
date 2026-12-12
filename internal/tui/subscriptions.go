package tui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/pders01/fwrd/internal/storage"
)

type subscriptionModel struct {
	mutationSeq                  uint64
	feedToRename, feedToDelete   *storage.Feed
	addErr, renameErr, deleteErr error
}

// Submissions and navigation away from the form supersede outstanding UI
// requests, not the underlying storage commits.
func (m *subscriptionModel) nextMutation() uint64 {
	m.mutationSeq++
	return m.mutationSeq
}

func (m *subscriptionModel) currentReply(seq uint64, id string, target *storage.Feed) bool {
	if seq != 0 && seq != m.mutationSeq {
		return false
	}
	return id == "" || target == nil || target.ID == id
}

func (a *App) finishMutation(reply tea.Msg) tea.Cmd {
	var success string
	var attempted bool
	switch msg := reply.(type) {
	case feedAddedMsg:
		attempted = !msg.notAttempted
		if a.currentReply(msg.seq, "", nil) {
			a.addErr = a.setOperationError(a.addErr, msg.err)
			if msg.err == nil {
				success = MsgAddedFeed(msg.title, msg.added)
			}
		}
	case feedRenamedMsg:
		attempted = !msg.notAttempted
		if a.currentReply(msg.seq, msg.id, a.feedToRename) {
			a.renameErr = a.setOperationError(a.renameErr, msg.err)
			if msg.err == nil {
				success = MsgFeedRenamed
				a.feedToRename = nil
			}
		}
	case feedDeletedMsg:
		attempted = !msg.notAttempted
		if a.currentReply(msg.seq, msg.id, a.feedToDelete) {
			a.deleteErr = a.setOperationError(a.deleteErr, msg.err)
			if msg.err == nil {
				success = MsgFeedDeleted
				a.feedToDelete = nil
			}
		}
	}
	if success != "" {
		a.view = ViewFeeds
		a.setStatusWithKind(success, StatusSuccess, 0)
		return a.loadFeeds()
	}
	// Stale replies and failures can still describe a committed write.
	if attempted {
		return a.reconcileFeeds()
	}
	return nil
}
