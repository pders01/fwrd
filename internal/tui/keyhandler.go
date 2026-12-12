package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/media"
	"github.com/pders01/fwrd/internal/search"
	"github.com/pders01/fwrd/internal/terminaltext"
	"github.com/pders01/fwrd/internal/validation"
)

type KeyHandler struct {
	app          *App
	config       *config.Config
	modifierKey  string
	urlValidator *validation.FeedURLValidator
}

func NewKeyHandler(app *App, cfg *config.Config) *KeyHandler {
	modifierKey := cfg.Keys.Modifier + "+"
	// Use permissive validator in development environments
	urlValidator := validation.NewPermissiveFeedURLValidator()
	return &KeyHandler{
		app:          app,
		config:       cfg,
		modifierKey:  modifierKey,
		urlValidator: urlValidator,
	}
}

func (kh *KeyHandler) HandleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyRunes {
		msg.Runes = []rune(terminaltext.Safe(string(msg.Runes)))
		if len(msg.Runes) == 0 {
			return kh.app, nil
		}
	}
	key := msg.String()

	// A native list prompt owns Enter and Escape. Updating it directly
	// avoids opening the first filtered item when confirming a filter.
	var active *list.Model
	switch kh.app.view {
	case ViewFeeds:
		active = &kh.app.feedList
	case ViewArticles:
		active = &kh.app.articleList
	}
	if active != nil && (active.SettingFilter() || key == "esc" && active.IsFiltered()) && key != "ctrl+c" {
		var cmd tea.Cmd
		*active, cmd = active.Update(msg)
		return kh.app, cmd
	}
	if kh.isInTextInputMode() {
		return kh.handleTextInputMode(msg)
	}

	if model, cmd, handled := kh.handleCustomKeys(key); handled {
		return model, cmd
	}

	return kh.delegateToCharm(msg)
}

func (kh *KeyHandler) isInTextInputMode() bool {
	switch kh.app.view {
	case ViewAddFeed:
		return kh.app.textInput.Focused()
	case ViewRenameFeed:
		return kh.app.textInput.Focused()
	case ViewSearch:
		return kh.app.searchInput.Focused()
	default:
		return false
	}
}

func (kh *KeyHandler) handleTextInputMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	switch key {
	case "esc":
		return kh.navigateBack()
	case "ctrl+c":
		return kh.app, tea.Quit
	case "enter":
		return kh.handleTextInputEnter()
	case "tab", "down":

		if kh.app.view == ViewSearch {
			if len(kh.app.searchList.Items()) > 0 {
				kh.app.searchInput.Blur()

				kh.app.searchList.Select(0)
			}
			return kh.app, nil
		}

		return kh.delegateToTextInput(msg)
	case "up", "shift+tab":

		if kh.app.view == ViewSearch {

			return kh.delegateToTextInput(msg)
		}

		return kh.delegateToTextInput(msg)
	default:

		return kh.delegateToTextInput(msg)
	}
}

func (kh *KeyHandler) handleTextInputEnter() (tea.Model, tea.Cmd) {
	switch kh.app.view {
	case ViewAddFeed:
		input := strings.TrimSpace(kh.app.textInput.Value())
		if input != "" {
			normalizedURL, err := kh.urlValidator.ValidateAndNormalize(input)
			if err != nil {
				seq := kh.app.nextMutation()
				return kh.app, func() tea.Msg { return feedAddedMsg{seq: seq, err: err, notAttempted: true} }
			}
			kh.app.setStatus(MsgAddingFeed, 0)
			return kh.app, kh.app.addFeed(normalizedURL)
		}
		return kh.app, nil

	case ViewRenameFeed:
		input := strings.TrimSpace(kh.app.textInput.Value())
		if input == "" {
			seq := kh.app.nextMutation()
			return kh.app, func() tea.Msg {
				return feedRenamedMsg{seq: seq, err: fmt.Errorf("title cannot be empty"), notAttempted: true}
			}
		}
		kh.app.setStatus(MsgRenaming, 0)
		return kh.app, kh.app.renameFeed(input)

	case ViewSearch:
		// Select first search result if available
		if items := kh.app.searchList.Items(); len(items) > 0 {
			if i, ok := items[0].(searchResultItem); ok {
				return kh.selectSearchResult(i)
			}
		}
		return kh.app, nil

	default:
		return kh.app, nil
	}
}

// delegateToTextInput passes the key to the appropriate text input
func (kh *KeyHandler) delegateToTextInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch kh.app.view {
	case ViewAddFeed:
		newTextInput, cmd := kh.app.textInput.Update(msg)
		kh.app.textInput = newTextInput
		return kh.app, cmd

	case ViewRenameFeed:
		newTextInput, cmd := kh.app.textInput.Update(msg)
		kh.app.textInput = newTextInput
		return kh.app, cmd

	case ViewSearch:
		// Handle search input with debounce scheduling
		prev := kh.app.searchInput.Value()
		newSearchInput, cmd := kh.app.searchInput.Update(msg)
		kh.app.searchInput = newSearchInput

		newVal := kh.sanitizeSearchInput(kh.app.searchInput.Value())
		if newVal != prev {
			kh.app.searchResults = nil
			kh.app.searchList.SetItems(nil)
			kh.app.pendingSearchQuery = newVal
			kh.app.searchSeq++
			seq := kh.app.searchSeq
			wait := time.Duration(kh.app.searchDebounceMillis) * time.Millisecond
			return kh.app, tea.Batch(cmd, tea.Tick(wait, func(time.Time) tea.Msg { return searchDebounceFireMsg{seq: seq} }))
		}
		return kh.app, cmd

	default:
		return kh.app, nil
	}
}

// handleCustomKeys handles only our custom action keys
func (kh *KeyHandler) handleCustomKeys(key string) (tea.Model, tea.Cmd, bool) {
	b := kh.config.Keys.Bindings

	// Global custom keys
	switch key {
	case "ctrl+c", b.Quit:
		return kh.app, tea.Quit, true
	case "esc":
		model, cmd := kh.navigateBack()
		return model, cmd, true
	case kh.modifierKey + b.Search:
		model, cmd := kh.enterSearchMode()
		return model, cmd, true
	case kh.modifierKey + b.ThemeToggle:
		kh.app.themePref = nextThemePref(kh.app.themePref)
		kh.app.signalThemeChange()
		return kh.app, nil, true
	}

	// View-specific custom keys
	switch kh.app.view {
	case ViewFeeds:
		return kh.handleFeedsCustomKeys(key)
	case ViewArticles:
		return kh.handleArticlesCustomKeys(key)
	case ViewReader:
		return kh.handleReaderCustomKeys(key)
	case ViewDeleteConfirm:
		return kh.handleDeleteConfirmKeys(key)
	case ViewMedia:
		return kh.handleMediaCustomKeys(key)
	default:
		return kh.app, nil, false
	}
}

// handleFeedsCustomKeys handles only custom action keys in feeds view
func (kh *KeyHandler) handleFeedsCustomKeys(key string) (tea.Model, tea.Cmd, bool) {
	b := kh.config.Keys.Bindings
	switch key {
	case kh.modifierKey + b.NewFeed:
		kh.app.view = ViewAddFeed
		kh.app.textInput.Reset()
		kh.app.textInput.Focus()
		return kh.app, nil, true
	case kh.modifierKey + b.RenameFeed:
		if len(kh.app.feeds) > 0 {
			if i, ok := kh.app.feedList.SelectedItem().(feedItem); ok {
				kh.app.feedToRename = i.feed
				kh.app.view = ViewRenameFeed
				kh.app.textInput.SetValue(terminaltext.Safe(i.feed.Title))
				kh.app.textInput.Focus()
				return kh.app, nil, true
			}
		}
	case kh.modifierKey + b.DeleteFeed:
		if len(kh.app.feeds) > 0 {
			if i, ok := kh.app.feedList.SelectedItem().(feedItem); ok {
				kh.app.feedToDelete = i.feed
				kh.app.view = ViewDeleteConfirm
				return kh.app, nil, true
			}
		}
	case kh.modifierKey + b.Refresh:
		kh.app.setStatus(MsgRefreshing, 0)
		return kh.app, tea.Batch(kh.app.startSpinner(MsgRefreshing), kh.app.refreshFeeds()), true
	}
	return kh.app, nil, false
}

// handleArticlesCustomKeys handles only custom action keys in articles view
func (kh *KeyHandler) handleArticlesCustomKeys(key string) (tea.Model, tea.Cmd, bool) {
	b := kh.config.Keys.Bindings
	switch key {
	case kh.modifierKey + b.OpenMedia:
		if i, ok := kh.app.articleList.SelectedItem().(articleItem); ok {
			if i.article.URL != "" {
				return kh.app, kh.openURL(i.article.URL), true
			}
		}
		return kh.app, nil, true
	case kh.modifierKey + b.ToggleRead:
		if i, ok := kh.app.articleList.SelectedItem().(articleItem); ok {
			return kh.app, kh.app.toggleRead(i.article), true
		}
		return kh.app, nil, true
	case kh.modifierKey + b.ToggleStar:
		if i, ok := kh.app.articleList.SelectedItem().(articleItem); ok {
			return kh.app, kh.app.toggleStarred(i.article), true
		}
		return kh.app, nil, true
	}
	return kh.app, nil, false
}

// handleReaderCustomKeys handles only custom action keys in reader view
func (kh *KeyHandler) handleReaderCustomKeys(key string) (tea.Model, tea.Cmd, bool) {
	if key == kh.modifierKey+kh.config.Keys.Bindings.ToggleStar {
		if kh.app.currentArticle != nil {
			return kh.app, kh.app.toggleStarred(kh.app.currentArticle), true
		}
		return kh.app, nil, true
	}
	if key == kh.modifierKey+kh.config.Keys.Bindings.OpenMedia {
		if kh.app.currentArticle != nil {
			// If there are multiple media URLs, show media list
			if len(kh.app.currentArticle.MediaURLs) > 1 {
				model, cmd := kh.openMediaList()
				return model, cmd, true
			}

			// If there's only one media URL or just the article URL, open it directly
			var url string
			if len(kh.app.currentArticle.MediaURLs) == 1 {
				url = kh.app.currentArticle.MediaURLs[0]
			} else if kh.app.currentArticle.URL != "" {
				url = kh.app.currentArticle.URL
			}

			if url != "" {
				return kh.app, kh.openURL(url), true
			}
		}
		return kh.app, nil, true
	}
	return kh.app, nil, false
}

// delegateToCharm lets Charm handle all keys we don't intercept
func (kh *KeyHandler) delegateToCharm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	switch kh.app.view {
	case ViewFeeds:
		// Let the feed list handle enter, navigation, filtering, help, etc.
		kh.app.feedList, cmd = kh.app.feedList.Update(msg)
		// Handle enter key for feed selection
		if msg.String() == "enter" {
			if i, ok := kh.app.feedList.SelectedItem().(feedItem); ok {
				kh.app.currentFeed = i.feed
				kh.app.articlesOrigin = ViewFeeds
				kh.app.view = ViewArticles
				return kh.app, kh.app.loadArticles(i.feed.ID)
			}
		}
		return kh.app, cmd

	case ViewArticles:
		kh.app.articleList, cmd = kh.app.articleList.Update(msg)
		// Handle enter key for article selection
		if msg.String() == "enter" {
			if i, ok := kh.app.articleList.SelectedItem().(articleItem); ok {
				kh.app.currentArticle = i.article
				kh.app.cameFromSearch = false
				kh.app.loadingArticle = true // Set loading flag
				kh.app.view = ViewReader
				// Mark article as read when opened
				markReadCmd := kh.app.markArticleRead(i.article)
				renderCmd := kh.app.renderArticle(i.article)
				return kh.app, tea.Batch(kh.app.startSpinner(MsgLoadingArticle), markReadCmd, renderCmd)
			}
		}
		if more := kh.app.maybeLoadMoreArticles(); more != nil {
			return kh.app, tea.Batch(cmd, more)
		}
		return kh.app, cmd

	case ViewSearch:
		// Handle focus switching when not in text input mode
		if !kh.app.searchInput.Focused() {
			switch msg.String() {
			case "tab", "shift+tab":
				// Tab always returns to search input
				kh.app.searchInput.Focus()
				return kh.app, nil
			case "up":
				// Navigate up in results, or refocus input if at top
				if len(kh.app.searchList.Items()) > 0 && kh.app.searchList.Index() == 0 {
					kh.app.searchInput.Focus()
					return kh.app, nil
				}
			case "/":
				// Refocus search input. The searchList has filtering
				// disabled so "/" does not collide with Charm's filter.
				kh.app.searchInput.Focus()
				return kh.app, nil
			}
		}

		kh.app.searchList, cmd = kh.app.searchList.Update(msg)
		// Handle enter key for search result selection
		if msg.String() == "enter" && !kh.app.searchInput.Focused() {
			if i, ok := kh.app.searchList.SelectedItem().(searchResultItem); ok {
				return kh.selectSearchResult(i)
			}
		}
		return kh.app, cmd

	case ViewReader:
		// Let viewport handle scrolling
		kh.app.viewport, cmd = kh.app.viewport.Update(msg)
		return kh.app, cmd

	case ViewMedia:
		// Let the media list handle navigation
		kh.app.mediaList, cmd = kh.app.mediaList.Update(msg)
		// Handle enter key for media selection
		if msg.String() == "enter" {
			if i, ok := kh.app.mediaList.SelectedItem().(mediaItem); ok {
				return kh.app, kh.openURL(i.url)
			}
		}
		return kh.app, cmd

	default:
		return kh.app, nil
	}
}

// handleMediaCustomKeys handles keys in the media list view
func (kh *KeyHandler) handleMediaCustomKeys(key string) (tea.Model, tea.Cmd, bool) {
	switch key {
	case "enter":
		// Open the selected media item
		if item, ok := kh.app.mediaList.SelectedItem().(mediaItem); ok {
			return kh.app, kh.openURL(item.url), true
		}
		return kh.app, nil, true
	case kh.modifierKey + kh.config.Keys.Bindings.OpenMedia:
		// Also handle the configured open key
		if item, ok := kh.app.mediaList.SelectedItem().(mediaItem); ok {
			return kh.app, kh.openURL(item.url), true
		}
		return kh.app, nil, true
	}
	return kh.app, nil, false
}

func (kh *KeyHandler) handleDeleteConfirmKeys(key string) (tea.Model, tea.Cmd, bool) {
	if key == "enter" {
		if kh.app.feedToDelete != nil {
			kh.app.setStatus(MsgDeleting, 0)
			return kh.app, kh.app.deleteFeed(kh.app.feedToDelete.ID), true
		}
	}
	return kh.app, nil, false
}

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
