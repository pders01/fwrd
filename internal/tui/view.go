package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/pders01/fwrd/internal/search"
)

func (a *App) View() string {
	var content string

	switch a.view {
	case ViewFeeds:
		if len(a.feeds) == 0 {
			content = renderCentered(a.width, a.height-3, GetWelcomeMessage())
		} else {
			header := renderHeader("› feeds", "", a.width)
			content = lipgloss.JoinVertical(lipgloss.Top, header, a.feedList.View())
		}
	case ViewArticles:
		subtitle := ""
		if a.currentFeed != nil {
			// Show feed title or URL as subtitle, truncated
			st := a.currentFeed.Title
			if st == "" {
				st = a.currentFeed.URL
			}
			subtitle = truncateForSubtitle(st, a.width)
		}
		header := renderHeader("› articles", subtitle, a.width)
		content = lipgloss.JoinVertical(lipgloss.Top, header, a.articleList.View())
	case ViewReader:
		if a.loadingArticle {
			content = renderCentered(a.width, a.height-3, renderMuted(MsgLoadingArticle))
		} else {
			content = a.viewport.View()
		}
	case ViewAddFeed:
		header := renderHeader("› add feed", "Enter a feed URL and press Enter", a.width)
		inputBox := renderInputFrame(a.textInput.View(), a.textInput.Focused(), a.width-4)
		body := lipgloss.JoinVertical(
			lipgloss.Center,
			header,
			"",
			inputBox,
			"",
			renderHelp("Press Enter to add, Esc to cancel"),
		)
		content = renderCentered(a.width, a.height-3, body)
	case ViewRenameFeed:
		// Prepare current feed name
		current := ""
		if a.feedToRename != nil {
			current = a.feedToRename.Title
			if current == "" {
				current = a.feedToRename.URL
			}
		}
		header := renderHeader("› rename feed", "Update the feed title and press Enter", a.width)
		inputBox := renderInputFrame(a.textInput.View(), a.textInput.Focused(), a.width-4)
		body := lipgloss.JoinVertical(
			lipgloss.Center,
			header,
			"",
			inputBox,
			"",
			renderHelp("Enter: rename • Esc: cancel"),
			"",
			renderMuted("Current: "+current),
		)
		content = renderCentered(a.width, a.height-3, body)
	case ViewDeleteConfirm:
		feedName := "Unknown Feed"
		if a.feedToDelete != nil {
			feedName = a.feedToDelete.Title
			if feedName == "" {
				feedName = a.feedToDelete.URL
			}
		}

		modalWidth := (a.width * 4) / 5
		if modalWidth < MinNarrowWidth {
			modalWidth = getModalWidth(a.width)
			if modalWidth < MinModalWidth {
				modalWidth = a.width
			}
		}

		feedName = truncateForModal(feedName, modalWidth)

		header := renderHeader("› delete feed", "This action cannot be undone", a.width)
		body := lipgloss.JoinVertical(
			lipgloss.Center,
			header,
			"",
			renderModalQuestion("Delete this feed?", modalWidth),
			"",
			renderModalHighlight(feedName, modalWidth),
			"",
			renderModalInfo(renderMuted("This removes all articles."), modalWidth),
			"",
			"",
			renderHelp("Enter: confirm • Esc: cancel"),
		)
		content = renderCentered(a.width, a.height-3, body)
	case ViewSearch:
		// Build header + subtitle with engine/context
		subtitle := "global"
		if article := a.searchContextArticle(); article != nil {
			subtitle = "in article: " + article.Title
		}
		if _, ok := a.searchEngine.(search.DebugStatser); ok {
			subtitle += " • full-text"
		} else {
			subtitle += " • basic"
		}
		// Truncate subtitle to fit
		subtitle = truncateForSubtitle(subtitle, a.width)
		header := renderHeader("› search", subtitle, a.width)

		// Framed input
		framedInput := renderInputFrame(a.searchInput.View(), a.searchInput.Focused(), a.searchInput.Width)

		helpText := ""
		switch {
		case a.searchInput.Focused():
			helpText = "Type to search • Tab/↓: results • Esc: back"
		case len(a.searchList.Items()) > 0:
			helpText = "↑↓: navigate • Enter: select • Tab/↑: search box • Esc: back"
		default:
			helpText = "No results found • Tab/↑: search box • Esc: back"
		}

		searchContent := lipgloss.JoinVertical(
			lipgloss.Top,
			header,
			"",
			framedInput,
			renderMuted(helpText),
			"",
			a.searchList.View(),
		)

		content = ContentWrapper(a.width, a.height-3).Render(searchContent)
	case ViewMedia:
		content = a.mediaList.View()
	}

	customStatus := a.getCustomStatusBar()
	separatorWidth := max(getSeparatorWidth(a.width), 0)
	separator := SeparatorStyle.Render("─" + strings.Repeat("─", separatorWidth))

	return lipgloss.JoinVertical(lipgloss.Top, content, separator, customStatus)
}
