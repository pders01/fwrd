package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/pders01/fwrd/internal/media"
	"github.com/pders01/fwrd/internal/search"
	"github.com/pders01/fwrd/internal/terminaltext"
)

// selectSearchResult handles selection of search results
func (kh *KeyHandler) selectSearchResult(result searchResultItem) (tea.Model, tea.Cmd) {
	kh.app.saveSearchResults()
	kh.app.searchSeq++ // any pending search belongs to the view being left
	if result.isArticle {
		// Validate article data
		if result.article == nil {
			return kh.app, nil
		}
		kh.app.currentArticle = result.article
		kh.app.currentFeed = result.feed
		kh.app.cameFromSearch = true
		kh.app.loadingArticle = true // Set loading flag
		kh.app.readerInitialPending = false
		kh.app.view = ViewReader
		// Mark article as read when opened
		markReadCmd := kh.app.markArticleRead(result.article)
		renderCmd := kh.app.renderArticle(result.article)
		return kh.app, tea.Batch(kh.app.startSpinner(MsgLoadingArticle), markReadCmd, renderCmd)
	}

	// Validate feed data
	if result.feed == nil {
		return kh.app, nil
	}
	kh.app.currentFeed = result.feed
	kh.app.cameFromSearch = false
	// Keep the suspended search origin intact, even for feed hits.
	kh.app.articlesOrigin = ViewSearch
	kh.app.view = ViewArticles
	return kh.app, kh.app.loadArticles(result.feed.ID)
}

// navigateBack implements smart back navigation
func (kh *KeyHandler) navigateBack() (tea.Model, tea.Cmd) {
	switch kh.app.view {
	case ViewAddFeed, ViewDeleteConfirm, ViewRenameFeed:
		kh.app.nextMutation()
		kh.app.view = ViewFeeds
		kh.app.feedToDelete = nil
		kh.app.feedToRename = nil
		return kh.app, nil

	case ViewSearch:
		return kh.app, kh.app.leaveSearch()

	case ViewMedia:
		kh.app.view = kh.app.mediaPreviousView
		kh.app.mediaURLs = []string{}
		kh.app.mediaList.SetItems([]list.Item{})
		return kh.app, nil

	case ViewArticles:
		// Drop any active list filter so the next entry into ViewArticles
		// (or back-navigation overlays) does not show stale Charm filter
		// state from a previous browse.
		kh.app.articleList.ResetFilter()
		if kh.app.articlesOrigin == ViewSearch {
			kh.app.articlesOrigin = ViewFeeds
			kh.app.returnToSearch()
			return kh.app, nil
		}
		kh.app.view = ViewFeeds
		return kh.app, nil

	case ViewReader:
		kh.app.renderSeq++
		// Clear any in-flight loading state so a delayed articleRenderedMsg
		// arriving after navigation doesn't leave the spinner running.
		kh.app.readerInitialPending = false
		kh.app.releaseReaderLoading()
		if kh.app.cameFromSearch {
			kh.app.cameFromSearch = false
			kh.app.returnToSearch()
			return kh.app, nil
		}
		kh.app.view = ViewArticles
		return kh.app, nil

	default:
		return kh.app, tea.Quit
	}
}

// enterSearchMode transitions to search view
func (kh *KeyHandler) enterSearchMode() (tea.Model, tea.Cmd) {
	if kh.app.view == ViewSearch {
		return kh.app, nil
	}
	kh.app.searchSeq++
	kh.app.renderSeq++
	if kh.app.readerVisible() {
		// Keep the initial-load top reset, but release only reader-owned UI.
		kh.app.readerInitialPending = kh.app.readerInitialPending || kh.app.loadingArticle
		kh.app.releaseReaderLoading()
	}
	kh.app.nextMutation()
	kh.app.suspendSearchNavigation()
	kh.app.searchReturnContext = kh.app.previousView
	kh.app.previousView = kh.app.view
	kh.app.view = ViewSearch
	kh.app.pendingSearchQuery = ""
	kh.app.searchInput.Reset()
	kh.app.searchInput.Focus()
	kh.app.searchResults = []searchResultItem{}
	kh.app.searchList.SetItems([]list.Item{})
	engineName := kh.app.searchEngineType
	if ds, ok := kh.app.searchEngine.(search.DebugStatser); ok {
		if n, err := ds.DocCount(); err == nil {
			kh.app.setStatus(fmt.Sprintf("Search: %s • idx: %d", engineName, n), 0)
			return kh.app, nil
		}
	}
	kh.app.setStatus(fmt.Sprintf("Search: %s", engineName), 0)
	return kh.app, nil
}

// sanitizeSearchInput sanitizes and limits search input length
func (kh *KeyHandler) sanitizeSearchInput(input string) string {
	input = strings.TrimSpace(terminaltext.Safe(input))

	// Length limit for search queries
	if len(input) > 256 {
		input = input[:256]
	}

	// Remove newlines/tabs
	input = strings.ReplaceAll(input, "\n", " ")
	input = strings.ReplaceAll(input, "\r", " ")
	input = strings.ReplaceAll(input, "\t", " ")

	// Collapse multiple spaces
	for strings.Contains(input, "  ") {
		input = strings.ReplaceAll(input, "  ", " ")
	}

	return strings.TrimSpace(input)
}

// openMediaList enters the media chooser populated from the current
// article's MediaURLs. The article's own URL is prepended as a synthetic
// entry so the chooser is never a dead-end: users can still open the
// underlying article even when the article carries multiple media items.
func (kh *KeyHandler) openMediaList() (tea.Model, tea.Cmd) {
	if kh.app.currentArticle == nil || len(kh.app.currentArticle.MediaURLs) == 0 {
		return kh.app, nil
	}

	detector, _ := media.NewTypeDetector()
	mediaURLs := kh.app.currentArticle.MediaURLs

	items := make([]list.Item, 0, len(mediaURLs)+1)
	if kh.app.currentArticle.URL != "" {
		items = append(items, mediaItem{
			url:       kh.app.currentArticle.URL,
			isArticle: true,
			icons:     &kh.app.icons,
		})
	}
	for i, url := range mediaURLs {
		mediaType := media.TypeUnknown
		if detector != nil {
			mediaType = detector.DetectType(url)
		}
		items = append(items, mediaItem{
			url:       url,
			mediaType: mediaType,
			index:     i,
			total:     len(mediaURLs),
			icons:     &kh.app.icons,
		})
	}

	kh.app.mediaList.SetItems(items)
	kh.app.mediaURLs = mediaURLs
	kh.app.mediaPreviousView = kh.app.view
	kh.app.view = ViewMedia

	// Set title with article name
	title := "› media"
	if kh.app.currentArticle != nil && kh.app.currentArticle.Title != "" {
		// Truncate title if too long
		articleTitle := terminaltext.Safe(kh.app.currentArticle.Title)
		if len(articleTitle) > 50 {
			articleTitle = articleTitle[:47] + "..."
		}
		title = fmt.Sprintf("› media from: %s", articleTitle)
	}
	kh.app.mediaList.Title = title

	return kh.app, nil
}

func (kh *KeyHandler) openURL(url string) tea.Cmd {
	launcher := kh.app.launcher
	return kh.app.worker(func() tea.Msg {
		if err := launcher.Open(url); err != nil {
			return errorMsg{err: fmt.Errorf("failed to open %s: %w", url, err)}
		}
		return nil
	})
}

// GetHelpForCurrentView returns only our custom help text (Charm handles the rest)
func (kh *KeyHandler) GetHelpForCurrentView() []string {
	b := kh.config.Keys.Bindings
	switch kh.app.view {
	case ViewFeeds:
		help := []string{kh.modifierKey + b.NewFeed + ": new", kh.modifierKey + b.Refresh + ": refresh", kh.modifierKey + b.Search + ": search"}
		if len(kh.app.feeds) > 0 {
			help = append(help, kh.modifierKey+b.RenameFeed+": rename", kh.modifierKey+b.DeleteFeed+": delete")
		}
		return help

	case ViewArticles:
		return []string{kh.modifierKey + b.OpenMedia + ": open", kh.modifierKey + b.ToggleRead + ": toggle read", kh.modifierKey + b.ToggleStar + ": star", kh.modifierKey + b.Search + ": search"}

	case ViewReader:
		return []string{kh.modifierKey + b.OpenMedia + ": open media", kh.modifierKey + b.ToggleStar + ": star", kh.modifierKey + b.Search + ": search"}

	case ViewSearch:
		// Include search engine status in search view
		searchStatus := kh.app.getSearchEngineStatus()
		return []string{kh.modifierKey + b.Search + ": search", searchStatus}

	case ViewMedia:
		return []string{"enter: open", kh.modifierKey + b.OpenMedia + ": open", "esc: back"}

	case ViewAddFeed:
		return []string{"enter: add", "esc: cancel"}

	case ViewRenameFeed:
		return []string{"enter: rename", "esc: cancel"}

	case ViewDeleteConfirm:
		return []string{"enter: confirm", "esc: cancel"}

	default:
		return []string{}
	}
}
