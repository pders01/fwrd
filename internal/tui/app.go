package tui

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/control"
	"github.com/pders01/fwrd/internal/debuglog"
	"github.com/pders01/fwrd/internal/feed"
	"github.com/pders01/fwrd/internal/media"
	"github.com/pders01/fwrd/internal/search"
	"github.com/pders01/fwrd/internal/storage"
)

type App struct {
	config       *config.Config
	store        *storage.Store
	manager      *feed.Manager // local sessions only; remote work goes through feedOps
	feedOps      control.Subscriptions
	forceRefresh bool

	refreshSeq uint64 // identifies the latest bulk refresh, including failures
	refreshErr error  // latest refresh-owned error, not unrelated UI failures
	feedsSeq   uint64 // identifies the latest feed-metadata read
	feedsErr   error  // latest metadata-read error

	launcher         *media.Launcher
	searchEngine     search.Searcher
	searchEngineType string // "bleve", "remote" or "basic" - for UI display
	icons            IconSet
	keyHandler       *KeyHandler
	feedList         list.Model
	articleList      list.Model
	searchList       list.Model
	mediaList        list.Model
	searchInput      textinput.Model
	viewport         viewport.Model
	textInput        textinput.Model
	help             help.Model
	view             View
	previousView     View
	cameFromSearch   bool // Track if current article was selected from search
	// articlesOrigin records the view a user came from when entering
	// ViewArticles. Set to ViewSearch when selectSearchResult navigates
	// from a search hit on a feed; otherwise ViewFeeds. navigateBack
	// from ViewArticles uses this so search → feed-result → Esc returns
	// the user to their search results rather than the feed list.
	articlesOrigin View
	feeds          []*storage.Feed
	articles       []*storage.Article
	currentFeed    *storage.Feed
	currentArticle *storage.Article

	searchResults   []searchResultItem
	mediaURLs       []string // Current media URLs being displayed
	width           int
	height          int
	err             error
	glamourRenderer *glamour.TermRenderer
	renderMu        sync.Mutex // Glamour renderers need exclusive Render ownership
	renderSeq       uint64
	renderErr       error
	rendererWidth   int    // Track the width used for the renderer
	themePref       string // user preference: "auto" / "light" / "dark"
	glamourStyle    string // Resolved style passed to glamour ("dark"/"light"/NoTTY)
	loadingArticle  bool   // Track if we're loading an article

	// Article list pagination state. articlesCursor stores the last
	// article ID returned by the most recent page so the next page can
	// resume from it; articlesHasMore is true while the store may still
	// have additional articles for the current feed; articlesLoadingMore
	// guards against overlapping fetches when scroll events fire faster
	// than a tea.Cmd round-trip.
	articlesCursor      string
	articlesHasMore     bool
	articlesLoadingMore bool
	articlesSeq         uint64 // identifies the latest list request, including failures
	articlesErr         error  // cleared on recovery without hiding unrelated errors

	searchContexts       []searchNavigation // suspended navigation, never App/worker state
	searchReturnContext  View               // previousView before the search overlay was opened
	mediaPreviousView    View               // media must not overwrite the search return target
	readerInitialPending bool               // initial top reset survives a suspended reader render

	// Theme change plumbing. themeEvents is signaled (without payload)
	// whenever an external source — SIGUSR1 or the macOS plist watcher —
	// asks the app to re-resolve. The reader-loop tea.Cmd installed in
	// Init waits on this channel and emits themeChangedMsg.
	themeEvents      chan struct{}
	themeWatchCancel context.CancelFunc
	themeWatchWG     sync.WaitGroup

	// Debounced search state
	searchSeq            int
	searchErr            error
	pendingSearchQuery   string
	searchDebounceMillis int

	statusModel
	subscriptionModel

	shutdownOnce sync.Once

	// Register Cmds only when executed: an unexecuted Cmd cannot block Close.
	workerMu       sync.Mutex
	workerWG       sync.WaitGroup
	workerDone     chan struct{}
	commandCtx     context.Context
	commandCancel  context.CancelFunc
	closed         bool
	ownedResources io.Closer
	readIntents    map[string]*articleIntent
	starIntents    map[string]*articleIntent
}

func NewApp(store *storage.Store, cfg *config.Config) *App {
	session := control.NewLocalSession(store, cfg)
	if err := session.StartRuntime(cfg, nil, true); err != nil {
		debuglog.Warnf("search unavailable, using basic search: %v", err)
	}
	app := NewAppWithSession(session, cfg)
	app.ownedResources = session
	return app
}

// NewAppWithSession borrows initialized services. The caller must close the
// session after the program exits and all UI commands have drained.
func NewAppWithSession(session *control.Session, cfg *config.Config) *App {
	if session == nil || session.Feeds == nil {
		var store *storage.Store
		if session != nil {
			store = session.Store
		}
		return NewApp(store, cfg)
	}
	app := newApp(session.Store, cfg, session.Feeds)
	app.manager = session.Manager
	app.searchEngine = session.Search
	if session.IsRemote() {
		app.searchEngineType = "remote"
	} else if _, ok := session.Search.(search.DebugStatser); ok {
		app.searchEngineType = "bleve"
	}
	return app
}

func newApp(store *storage.Store, cfg *config.Config, feedOps control.Subscriptions) *App {
	feedList := list.New([]list.Item{}, list.NewDefaultDelegate(), 0, 0)
	feedList.Title = ""
	feedList.SetShowStatusBar(false)
	feedList.SetFilteringEnabled(true)
	feedList.SetShowHelp(true) // Let Charm show native help
	// Remove title bar styling
	feedList.Styles.Title = EmptyStyle
	feedList.Styles.TitleBar = EmptyStyle

	articleList := list.New([]list.Item{}, list.NewDefaultDelegate(), 0, 0)
	articleList.Title = ""
	articleList.SetShowStatusBar(false)
	articleList.SetFilteringEnabled(true)
	articleList.SetShowHelp(true) // Let Charm show native help
	// Remove title bar styling
	articleList.Styles.Title = EmptyStyle
	articleList.Styles.TitleBar = EmptyStyle

	searchList := list.New([]list.Item{}, list.NewDefaultDelegate(), 0, 0)
	searchList.Title = "› search results"
	searchList.SetShowStatusBar(false)
	searchList.SetShowHelp(false) // No native filtering for search results
	searchList.SetFilteringEnabled(false)

	mediaList := list.New([]list.Item{}, list.NewDefaultDelegate(), 0, 0)
	mediaList.Title = "› media"
	mediaList.SetShowStatusBar(false)
	mediaList.SetFilteringEnabled(false)
	mediaList.SetShowHelp(true)

	vp := viewport.New(0, 0)

	ti := textinput.New()
	ti.Placeholder = "Enter feed URL..."
	ti.Focus()

	si := textinput.New()
	si.Placeholder = "Search feeds and articles..."

	commandCtx, commandCancel := context.WithCancel(context.Background())
	app := &App{
		config:   cfg,
		store:    store,
		feedOps:  feedOps,
		launcher: media.NewLauncher(cfg),
		// searchEngine set below (Bleve if available, otherwise fallback)
		feedList:             feedList,
		articleList:          articleList,
		searchList:           searchList,
		mediaList:            mediaList,
		searchInput:          si,
		viewport:             vp,
		textInput:            ti,
		help:                 help.New(),
		view:                 ViewFeeds,
		previousView:         ViewFeeds,            // Initialize previous view
		cameFromSearch:       false,                // Initialize navigation flag
		searchResults:        []searchResultItem{}, // Initialize empty search results
		searchDebounceMillis: pickPositive(cfg.UI.SearchDebounceMs, config.DefaultSearchDebounceMs),
		themePref:            cfg.UI.Theme,
		glamourStyle:         resolveGlamourStyle(cfg.UI.Theme),
		themeEvents:          make(chan struct{}, 1),
		workerDone:           make(chan struct{}),
		commandCtx:           commandCtx,
		commandCancel:        commandCancel,
		icons:                NewIconSet(cfg.UI.Icons),
	}

	// Theme the lipgloss chrome to match the resolved (light/dark) style.
	// The glamour reader already honors this; applyPalette extends it to the
	// list/header/status UI. Re-applied on every live theme change below.
	applyPalette(glamourStyleIsDark(app.glamourStyle))

	app.searchEngine = search.NewEngine(store)
	app.searchEngineType = "basic"
	app.keyHandler = NewKeyHandler(app, cfg)

	// Initialize status spinner (subtle)
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = StatusInfoStyle
	app.statusSpinner = sp

	return app
}

// SetForceRefresh configures the fetcher to ignore ETag/Last-Modified headers
func (a *App) SetForceRefresh(force bool) {
	a.forceRefresh = force
	if a.manager != nil {
		a.manager.SetForceRefresh(force)
	}
}

// Close releases App-owned resources that outlive the Bubble Tea
// program loop, including in-flight commands and the owned search index.
// Safe to call multiple times. It does not close the caller-owned Store.
func (a *App) Close() {
	a.shutdownOnce.Do(func() {
		a.workerMu.Lock()
		a.closed = true
		if a.workerDone == nil {
			a.workerDone = make(chan struct{})
		}
		close(a.workerDone)
		themeCancel := a.themeWatchCancel
		a.workerMu.Unlock()
		if a.commandCancel != nil {
			a.commandCancel()
		}
		if themeCancel != nil {
			themeCancel()
		}
		a.themeWatchWG.Wait()
		a.workerWG.Wait()
		if a.ownedResources != nil {
			if err := a.ownedResources.Close(); err != nil {
				debuglog.Warnf("closing runtime: %v", err)
			}
		}
	})
}

// applyResolvedStyle re-resolves the glamour style from the current
// preference and invalidates the renderer cache so the next render
// rebuilds with the new style. Returns true when the style actually
// changed.
func (a *App) applyResolvedStyle() bool {
	next := resolveGlamourStyle(a.themePref)
	if next == a.glamourStyle {
		return false
	}
	a.glamourStyle = next
	a.glamourRenderer = nil
	// Keep the lipgloss chrome in step with the reader's light/dark style.
	applyPalette(glamourStyleIsDark(next))
	return true
}

// signalThemeChange wakes the watcher reader without blocking. The
// channel is buffered to one slot so coalesced bursts (e.g. a flurry
// of plist writes) collapse into a single re-resolve.
func (a *App) signalThemeChange() {
	if a.themeEvents == nil {
		return
	}
	select {
	case a.themeEvents <- struct{}{}:
	default:
	}
}

// waitThemeChange returns a tea.Cmd that blocks on the next theme
// event and emits themeChangedMsg. Update re-issues this command after
// each event so the watcher behaves like a long-lived subscription.
func (a *App) waitThemeChange() tea.Cmd {
	a.workerMu.Lock()
	if a.workerDone == nil {
		a.workerDone = make(chan struct{})
	}
	done, events := a.workerDone, a.themeEvents
	a.workerMu.Unlock()
	return a.worker(func() tea.Msg {
		select {
		case <-done:
			return nil
		case _, ok := <-events:
			if ok {
				return themeChangedMsg{}
			}
			return nil
		}
	})
}

// themeChangedMsg is dispatched by waitThemeChange when an external
// signal source (SIGUSR1, macOS plist watcher) has fired.
type themeChangedMsg struct{}

func (a *App) getRenderer() (*glamour.TermRenderer, error) {
	wordWrapWidth := max(
		// maximum for readability
		min((a.width*9)/10,

			MaxReadableWidth),
		// minimum for readability
		MinReadableWidth)
	if a.width < NarrowScreenThreshold {
		wordWrapWidth = max(getContentWidth(a.width), MinNarrowWidth)
	}

	if a.glamourRenderer == nil || abs(a.rendererWidth-wordWrapWidth) > RendererWidthTolerance {
		r, err := glamour.NewTermRenderer(
			glamour.WithStandardStyle(a.glamourStyle),
			glamour.WithWordWrap(wordWrapWidth),
		)
		if err != nil {
			return nil, err
		}
		a.glamourRenderer = r
		a.rendererWidth = wordWrapWidth
	}

	return a.glamourRenderer, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (a *App) Init() tea.Cmd {
	a.statusTimers = true
	a.startThemeWatchers()
	return tea.Batch(
		a.loadFeeds(),
		tea.EnterAltScreen,
		a.waitThemeChange(),
	)
}

// startThemeWatchers spawns SIGUSR1 and (on macOS) plist-based theme
// observers. Both write to a.themeEvents. Cancelling the context shuts
// them down via Close.
func (a *App) startThemeWatchers() {
	a.workerMu.Lock()
	defer a.workerMu.Unlock()
	if a.closed || a.themeWatchCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.themeWatchCancel = cancel

	a.themeWatchWG.Add(1)
	go func() {
		defer a.themeWatchWG.Done()
		watchThemeSignal(ctx, a.signalThemeChange)
	}()

	if err := watchSystemTheme(ctx, &a.themeWatchWG, a.signalThemeChange); err != nil {
		debuglog.Warnf("system theme watcher disabled: %v", err)
	}
}

// Schedule a redraw even when the app is otherwise idle. An older timer
// cannot dismiss a newer status: the view checks the current deadline.
type statusExpiredMsg struct{}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	until := a.statusUntil
	model, cmd := a.update(msg)
	if a.statusTimers && until != a.statusUntil && !a.statusUntil.IsZero() {
		return model, tea.Batch(cmd, tea.Tick(time.Until(a.statusUntil), func(time.Time) tea.Msg { return statusExpiredMsg{} }))
	}
	return model, cmd
}

func (a *App) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	a.workerMu.Lock()
	closed := a.closed
	a.workerMu.Unlock()
	if closed {
		return a, nil
	}
	var cmds []tea.Cmd

	// Keep spinner animated
	var spCmd tea.Cmd
	a.statusSpinner, spCmd = a.statusSpinner.Update(msg)
	if a.spinnerActive && spCmd != nil {
		cmds = append(cmds, spCmd)
	}

	switch msg := msg.(type) {
	case statusExpiredMsg:
		return a, nil
	case tea.WindowSizeMsg:
		resized := msg.Width != a.width
		a.width = msg.Width
		a.height = msg.Height
		a.feedList.SetSize(msg.Width, msg.Height-listViewChrome)
		a.articleList.SetSize(msg.Width, msg.Height-listViewChrome)
		searchListHeight := max(msg.Height-searchViewChrome, minSearchListHeight)
		a.searchList.SetSize(msg.Width, searchListHeight)
		a.mediaList.SetSize(msg.Width, msg.Height-viewportChrome)
		a.viewport.Width = msg.Width
		a.viewport.Height = msg.Height - viewportChrome

		inputWidth := msg.Width - 4
		if inputWidth < 20 {
			inputWidth = msg.Width
		}
		a.textInput.Width = inputWidth
		a.searchInput.Width = getInputWidth(msg.Width)
		if resized && a.readerVisible() && a.currentArticle != nil {
			cmds = append(cmds, a.renderArticle(a.currentArticle))
		}

	case tea.KeyMsg:
		return a.keyHandler.HandleKey(msg)

	case feedsLoadedMsg:
		if msg.seq != a.feedsSeq {
			return a, nil
		}
		if a.feedsErr != nil && errors.Is(a.err, a.feedsErr) {
			a.err = nil
		}
		a.feedsErr = nil
		selectedID := ""
		if selected, ok := a.feedList.SelectedItem().(feedItem); ok {
			selectedID = selected.feed.ID
		}
		a.feeds = msg.feeds
		items := make([]list.Item, len(msg.feeds))
		for i, f := range msg.feeds {
			items[i] = feedItem{feed: f}
		}
		a.feedList.SetItems(items)
		deleteTargetExists := false
		for i, f := range msg.feeds {
			if f.ID == selectedID {
				a.feedList.Select(i)
			}
			if a.feedToDelete != nil && f.ID == a.feedToDelete.ID {
				deleteTargetExists = true
			}
		}
		// An uncertain delete may have committed. Only an authoritative
		// successful read can retire its now-invalid confirmation.
		if a.feedToDelete != nil && !deleteTargetExists {
			a.feedToDelete = nil
			if a.view == ViewDeleteConfirm {
				a.view = ViewFeeds
			}
		}

	case articlesLoadedMsg:
		if a.currentFeed == nil || msg.feedID != a.currentFeed.ID || msg.seq != a.articlesSeq {
			return a, nil
		}
		a.articlesLoadingMore = false
		if msg.err != nil {
			a.err = msg.err
			a.articlesErr = msg.err
			// Keep the cursor and loaded items, but don't immediately retry in
			// response to this error (or background spinner/status messages).
			return a, nil
		}
		if a.articlesErr != nil && errors.Is(a.err, a.articlesErr) {
			a.err = nil
		}
		a.articlesErr = nil
		if msg.appendPage {
			a.articles = append(a.articles, msg.articles...)
			items := a.articleList.Items()
			for _, art := range msg.articles {
				items = append(items, articleItem{article: art, maxDescLen: a.config.UI.Article.MaxDescriptionLength})
			}
			a.articleList.SetItems(items)
		} else {
			a.articles = msg.articles
			items := make([]list.Item, len(msg.articles))
			for i, art := range msg.articles {
				items[i] = articleItem{article: art, maxDescLen: a.config.UI.Article.MaxDescriptionLength}
			}
			a.articleList.SetItems(items)
		}
		a.articlesCursor = msg.cursor
		a.articlesHasMore = msg.hasMore

	case articleReadToggledMsg:
		a.applyArticleIntent(msg.articleID, msg.seq, msg.read, msg.err, false)

	case articleStarToggledMsg:
		a.applyArticleIntent(msg.articleID, msg.seq, msg.starred, msg.err, true)

	case articleRenderedMsg:
		if msg.seq != a.renderSeq || a.currentArticle == nil || msg.articleID != a.currentArticle.ID || !a.readerVisible() {
			return a, nil
		}
		if msg.err != nil {
			a.err = msg.err
			a.renderErr = msg.err
			a.readerInitialPending = false
			a.releaseReaderLoading()
			return a, nil
		}
		if a.renderErr != nil && errors.Is(a.err, a.renderErr) {
			a.err = nil
		}
		a.renderErr = nil
		// loadingArticle is set on user-driven article opens (Enter from
		// list / search) and stays false for in-place re-renders such as
		// the theme-toggle path. On a fresh open we always jump to the
		// top; on a re-render we preserve the scroll offset so the user
		// is not snapped back to the start of the article they were
		// reading.
		isInitialLoad := a.loadingArticle || a.readerInitialPending
		yOffset := a.viewport.YOffset
		a.viewport.SetContent(msg.content)
		if isInitialLoad {
			a.viewport.GotoTop()
		} else {
			a.viewport.SetYOffset(yOffset)
		}
		a.readerInitialPending = false
		a.releaseReaderLoading()

	case feedAddedMsg, feedRenamedMsg, feedDeletedMsg:
		cmd := a.finishMutation(msg)
		return a, cmd

	case refreshDoneMsg:
		// Request generations order presentation, not coordinator execution.
		// Even a stale completion may be the last persisted mutation.
		if msg.seq != a.refreshSeq {
			cmd := a.loadFeeds()
			return a, cmd
		}
		if a.refreshErr != nil && errors.Is(a.err, a.refreshErr) {
			a.err = nil
		}
		a.refreshErr = nil
		kind := StatusSuccess
		if msg.errors > 0 {
			kind = StatusWarn
			if msg.updatedFeeds == 0 {
				kind = StatusError
			}
		}
		a.setStatusWithKind(MsgRefreshSummary(msg.updatedFeeds, msg.addedArticles, msg.errors, msg.docCount), kind, 0)
		if a.spinnerLabel == MsgRefreshing {
			a.stopSpinner()
		}
		// Refresh persists both successful metadata and failed-feed badges.
		// Reload only feeds; leave navigation and article selection alone.
		cmds = append(cmds, a.loadFeeds())

	case searchResultsMsg:
		if msg.seq != a.searchSeq || (msg.articleID != "" && (a.contextualSearchTarget() == nil || a.contextualSearchTarget().ID != msg.articleID)) {
			return a, nil
		}
		if a.view == ViewSearch {
			if msg.err != nil {
				a.err = msg.err
				a.searchErr = msg.err
				return a, nil
			}
			if a.searchErr != nil && errors.Is(a.err, a.searchErr) {
				a.err = nil
			}
			a.searchErr = nil
			a.searchResults = msg.results
			items := make([]list.Item, len(msg.results))
			for i, result := range msg.results {
				items[i] = result
			}
			a.searchList.SetItems(items)

			// Briefly show result count
			count := len(msg.results)
			if count == 0 {
				a.setStatus(MsgNoResults, 0)
			} else {
				a.setStatus(MsgResultsCount(count), 0)
			}
		}

	case searchDebounceFireMsg:
		// Only fire if this is the latest scheduled search
		if msg.seq == a.searchSeq && a.view == ViewSearch {
			q := strings.TrimSpace(a.pendingSearchQuery)
			if len(q) > 1 {
				// Use context-aware search if we came from reader view
				if a.searchContextArticle() != nil {
					cmds = append(cmds, a.performSearchWithContext(q, "article"))
				} else {
					cmds = append(cmds, a.performSearch(q))
				}
			}
		}

	case errorMsg:
		if msg.refreshSeq != 0 {
			// A failed RPC can still have committed changes. Reconcile even
			// for stale failures, without replaying the mutation or its status.
			cmds = append(cmds, a.loadFeeds())
			if msg.refreshSeq != a.refreshSeq {
				return a, tea.Batch(cmds...)
			}
			a.err = msg.err
			a.refreshErr = msg.err
			a.setStatusWithKind(msg.err.Error(), StatusError, 0)
			if a.spinnerLabel == MsgRefreshing {
				a.stopSpinner()
			}
			break
		}
		if msg.feedsSeq != 0 {
			if msg.feedsSeq != a.feedsSeq {
				return a, nil
			}
			if !msg.preserveError || a.err == nil || (a.feedsErr != nil && errors.Is(a.err, a.feedsErr)) {
				a.err = msg.err
			}
			a.feedsErr = msg.err
			// A metadata-read failure does not own the reader's spinner.
			break
		}
		a.err = msg.err
		// Clear loading flag if we were loading an article
		if a.loadingArticle {
			a.loadingArticle = false
			a.stopSpinner()
		}

	case themeChangedMsg:
		// Re-resolve from current preference; on a real change rebuild
		// the renderer cache and re-render the current article so the
		// reader updates without user interaction. Always re-arm the
		// watcher command — it's a long-lived subscription.
		if a.applyResolvedStyle() {
			a.setStatusWithKind(MsgThemeApplied(a.themePref, a.glamourStyle), StatusInfo, 2*time.Second)
			if a.readerVisible() && a.currentArticle != nil {
				cmds = append(cmds, a.renderArticle(a.currentArticle))
			}
		}
		cmds = append(cmds, a.waitThemeChange())
	}

	switch a.view {
	case ViewFeeds:
		newListModel, cmd := a.feedList.Update(msg)
		a.feedList = newListModel
		cmds = append(cmds, cmd)
	case ViewArticles:
		newListModel, cmd := a.articleList.Update(msg)
		a.articleList = newListModel
		cmds = append(cmds, cmd)
		// Keys also prefetch via KeyHandler. Background ticks/errors must not
		// cause an unbounded retry loop when the store is unavailable.
		if _, loaded := msg.(articlesLoadedMsg); loaded {
			if more := a.maybeLoadMoreArticles(); more != nil {
				cmds = append(cmds, more)
			}
		}
	case ViewReader:
		newViewport, cmd := a.viewport.Update(msg)
		a.viewport = newViewport
		cmds = append(cmds, cmd)
	case ViewAddFeed:
		newTextInput, cmd := a.textInput.Update(msg)
		a.textInput = newTextInput
		cmds = append(cmds, cmd)
	case ViewDeleteConfirm:
	case ViewSearch:
		newSearchInput, cmd := a.searchInput.Update(msg)
		a.searchInput = newSearchInput
		cmds = append(cmds, cmd)

		newSearchList, listCmd := a.searchList.Update(msg)
		a.searchList = newSearchList
		cmds = append(cmds, listCmd)
	case ViewMedia:
		newListModel, cmd := a.mediaList.Update(msg)
		a.mediaList = newListModel
		cmds = append(cmds, cmd)
	}

	return a, tea.Batch(cmds...)
}
