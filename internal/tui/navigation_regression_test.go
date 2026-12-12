package tui

import (
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestNativeFilterConsumesNavigation(t *testing.T) {
	a := commandTestApp(t)
	a.feedList.SetItems([]list.Item{feedItem{feed: &storage.Feed{ID: "first", Title: "Query"}}})
	for _, finish := range []tea.KeyType{tea.KeyEsc, tea.KeyEnter} {
		a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
		require.True(t, a.feedList.SettingFilter())
		a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
		require.Equal(t, "q", a.feedList.FilterValue())
		_, cmd := a.Update(tea.KeyMsg{Type: finish})
		require.False(t, a.feedList.SettingFilter())
		require.Equal(t, ViewFeeds, a.view)
		if cmd != nil {
			_, quit := cmd().(tea.QuitMsg)
			require.False(t, quit)
		}
	}
}

func TestLateSubscriptionReplyDoesNotCloseNewForm(t *testing.T) {
	a := commandTestApp(t)
	a.feedOps = &retryFeedOps{}
	a.view = ViewRenameFeed
	a.feedToRename = &storage.Feed{ID: "old"}
	cmd := a.renameFeed("new")
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	a.view = ViewRenameFeed
	a.feedToRename = &storage.Feed{ID: "second"}
	a.textInput.SetValue("draft")
	_, reload := a.Update(cmd())
	require.NotNil(t, reload)
	require.Equal(t, ViewRenameFeed, a.view)
	require.Equal(t, "second", a.feedToRename.ID)
	require.Equal(t, "draft", a.textInput.Value())
}

func TestResizeRerendersReader(t *testing.T) {
	a := commandTestApp(t)
	a.view = ViewReader
	a.currentArticle = &storage.Article{ID: "article"}
	_, cmd := a.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	require.NotNil(t, cmd)
	require.Positive(t, a.renderSeq)
}
