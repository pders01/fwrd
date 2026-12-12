package tui

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/charmbracelet/lipgloss"
	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/control"
	"github.com/pders01/fwrd/internal/debuglog"
	"github.com/pders01/fwrd/internal/feed"
	"github.com/pders01/fwrd/internal/media"
	pluginlua "github.com/pders01/fwrd/internal/plugins/lua"
	"github.com/pders01/fwrd/internal/search"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/pders01/fwrd/internal/terminaltext"
)

// debugLogger adapts the package-level debuglog API to plugins/lua's
// printf-style Logger interface so plugin load failures and log.info /
// log.warn calls funnel through fwrd's existing log file.
type debugLogger struct{}

func (debugLogger) Infof(format string, args ...any) { debuglog.Infof(format, args...) }
func (debugLogger) Warnf(format string, args ...any) { debuglog.Warnf(format, args...) }

type App struct {
	config           *config.Config
	store            *storage.Store
	manager          *feed.Manager // local sessions only; remote work goes through feedOps
	feedOps          control.FeedOperations
	forceRefresh     bool
	mutationSeq      uint64
	refreshSeq       uint64 // identifies the latest bulk refresh, including failures
	refreshErr       error  // latest refresh-owned error, not unrelated UI failures
	feedsSeq         uint64 // identifies the latest feed-metadata read
	feedsErr         error  // latest metadata-read error
	addErr           error
	renameErr        error
	deleteErr        error
	launcher         *media.Launcher
	searchEngine     search.Searcher
	searchEngineType string // "bleve" or "basic" - for UI display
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
	articlesOrigin  View
	feeds           []*storage.Feed
	articles        []*storage.Article
	currentFeed     *storage.Feed
	currentArticle  *storage.Article
	feedToDelete    *storage.Feed
	feedToRename    *storage.Feed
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

	// Transient status bar message
	statusText   string
	statusKind   StatusKind
	statusUntil  time.Time
	statusTimers bool

	// Subtle spinner in status bar for long ops
	statusSpinner spinner.Model
	spinnerActive bool
	spinnerLabel  string
	spinnerKind   StatusKind

	// Lua plugin hot-reload watcher; nil when no plugin dir is
	// available. shutdownOnce guards against double-Close.
	pluginWatcherCancel context.CancelFunc
	pluginWatcherWG     sync.WaitGroup
	shutdownOnce        sync.Once

	// Register Cmds only when executed: an unexecuted Cmd cannot block Close.
	workerMu      sync.Mutex
	workerWG      sync.WaitGroup
	workerDone    chan struct{}
	commandCtx    context.Context
	commandCancel context.CancelFunc
	closed        bool
	ownsSearch    bool
	readIntents   map[string]*articleIntent
	starIntents   map[string]*articleIntent
}

func NewApp(store *storage.Store, cfg *config.Config) *App {
	manager := feed.NewManager(store, cfg)
	return newApp(store, cfg, manager, control.NewMutationCoordinator(&control.LocalOps{Store: store, Manager: manager}), false)
}

// NewAppWithSession constructs a TUI over either a local database or the IPC
// session owned by a running `fwrd serve`. Remote sessions deliberately do not
// open Bleve or create a second feed manager: reads use the RPC-backed Store,
// while feed mutations execute in the database-owning serve process.
func NewAppWithSession(session *control.Session, cfg *config.Config) *App {
	if session == nil {
		return NewApp(nil, cfg)
	}
	if !session.IsRemote() {
		return NewApp(session.Store, cfg)
	}
	app := newApp(session.Store, cfg, nil, session.Feeds, true)
	app.searchEngine = session.Search
	app.searchEngineType = "remote"
	return app
}

func newApp(store *storage.Store, cfg *config.Config, manager *feed.Manager, feedOps control.FeedOperations, remote bool) *App {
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
		manager:  manager,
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
		ownsSearch:           !remote,
		icons:                NewIconSet(cfg.UI.Icons),
	}

	// Theme the lipgloss chrome to match the resolved (light/dark) style.
	// The glamour reader already honors this; applyPalette extends it to the
	// list/header/status UI. Re-applied on every live theme change below.
	applyPalette(glamourStyleIsDark(app.glamourStyle))

	app.searchEngine = search.NewEngine(store)
	app.searchEngineType = "basic"
	if !remote {
		if engine, err := search.Open(store, cfg.Database); err == nil {
			app.searchEngine = engine
			if _, ok := engine.(search.DebugStatser); ok {
				app.searchEngineType = "bleve"
			}
		} else {
			debuglog.Warnf("search unavailable, using basic search: %v", err)
		}
	}

	// Only a local TUI owns a feed manager and plugin watcher. A remote TUI
	// sends lifecycle operations to serve, whose manager already owns plugins,
	// search notifications, and mutation serialization.
	if app.manager != nil {
		if dl, ok := app.searchEngine.(feed.DataListener); ok {
			app.manager.RegisterDataListener(dl)
		}
		if bs, ok := app.searchEngine.(feed.BatchScope); ok {
			app.manager.RegisterBatchScope(bs)
		}
		if dl, ok := app.searchEngine.(feed.DeleteListener); ok {
			app.manager.RegisterDeleteListener(dl)
		}

		pluginDir := pluginlua.DefaultPluginDir()
		if err := pluginlua.EnsureDefaults(pluginDir); err != nil {
			debuglog.Errorf("seeding default lua plugins in %s: %v", pluginDir, err)
		}
		bindings := pluginlua.Bindings{
			HTTPClient: app.manager.PluginHTTPClient(),
			Logger:     debugLogger{},
		}
		if n, err := pluginlua.LoadAndRegister(app.manager.PluginRegistry(), pluginDir, bindings); err != nil {
			debuglog.Errorf("loading lua plugins from %s: %v", pluginDir, err)
		} else if n > 0 {
			debuglog.Infof("loaded %d lua plugin(s) from %s", n, pluginDir)
		}

		if pluginDir != "" {
			if watcher, err := pluginlua.NewWatcher(app.manager.PluginRegistry(), pluginDir, bindings); err != nil {
				debuglog.Warnf("plugin hot-reload disabled: %v", err)
			} else {
				ctx, cancel := context.WithCancel(context.Background())
				app.pluginWatcherCancel = cancel
				app.pluginWatcherWG.Add(1)
				go func() {
					defer app.pluginWatcherWG.Done()
					if rerr := watcher.Run(ctx); rerr != nil && !errors.Is(rerr, context.Canceled) {
						debuglog.Warnf("plugin watcher exited: %v", rerr)
					}
				}()
			}
		}
	}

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
		if a.ownsSearch {
			if coordinator, ok := a.feedOps.(*control.MutationCoordinator); ok {
				coordinator.BeginShutdown()
				coordinator.CancelOperations()
			}
		}
		if a.pluginWatcherCancel != nil {
			a.pluginWatcherCancel()
		}
		a.pluginWatcherWG.Wait()
		if themeCancel != nil {
			themeCancel()
		}
		a.themeWatchWG.Wait()
		a.workerWG.Wait()
		if a.ownsSearch {
			if closer, ok := a.searchEngine.(interface{ Close() error }); ok {
				if err := closer.Close(); err != nil {
					debuglog.Warnf("closing search engine: %v", err)
				}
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

	case feedAddedMsg:
		if a.staleMutation(msg.seq, "", nil) {
			return a, a.reconcileMutation(msg.notAttempted)
		}
		a.addErr = a.setOperationError(a.addErr, msg.err)
		if msg.err == nil {
			a.view = ViewFeeds
			a.setStatusWithKind(MsgAddedFeed(msg.title, msg.added), StatusSuccess, 0)
			cmd := a.loadFeeds()
			return a, cmd
		}
		if !msg.notAttempted {
			cmd := a.reconcileFeeds()
			return a, cmd
		}
	case feedRenamedMsg:
		if a.staleMutation(msg.seq, msg.id, a.feedToRename) {
			return a, a.reconcileMutation(msg.notAttempted)
		}
		a.renameErr = a.setOperationError(a.renameErr, msg.err)
		if msg.err == nil {
			a.view = ViewFeeds
			a.feedToRename = nil
			a.setStatusWithKind(MsgFeedRenamed, StatusSuccess, 0)
			cmd := a.loadFeeds()
			return a, cmd
		}
		if !msg.notAttempted {
			cmd := a.reconcileFeeds()
			return a, cmd
		}

	case feedDeletedMsg:
		if a.staleMutation(msg.seq, msg.id, a.feedToDelete) {
			return a, a.reconcileMutation(msg.notAttempted)
		}
		a.deleteErr = a.setOperationError(a.deleteErr, msg.err)
		if msg.err == nil {
			a.view = ViewFeeds
			a.setStatusWithKind(MsgFeedDeleted, StatusSuccess, 0)
			a.feedToDelete = nil
			cmd := a.loadFeeds()
			return a, cmd
		}
		if !msg.notAttempted {
			cmd := a.reconcileFeeds()
			return a, cmd
		}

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

func (a *App) getCustomStatusBar() string {
	// Highest priority: any error
	if a.err != nil {
		errorMsg := ErrorMessageStyle.Render(fmt.Sprintf("%s %s", a.icons.Error, terminaltext.Safe(a.err.Error())))

		return StatusBarStyleWithPadding().
			Width(a.width).
			Render(errorMsg)
	}

	// Next: spinner for ongoing operations (refresh, loading article)
	if a.spinnerActive {
		left := a.statusSpinner.View()
		label := strings.TrimSpace(terminaltext.Safe(a.spinnerLabel))
		if label == "" {
			label = "Working…"
		}
		st := a.statusStyle(a.spinnerKind)
		msg := st.Render(left + " " + label)
		return StatusBarStyleWithPadding().
			Width(a.width).
			Render(msg)
	}

	// Next: transient status message
	if a.statusText != "" && time.Now().Before(a.statusUntil) {
		st := a.statusStyle(a.statusKind)
		statusMsg := st.Render(terminaltext.Safe(a.statusText))
		return StatusBarStyleWithPadding().
			Width(a.width).
			Render(statusMsg)
	}

	commands := a.keyHandler.GetHelpForCurrentView()
	commandText := strings.Join(commands, " • ")
	if commandText == "" {
		commandText = " " // ensure status bar always renders a line
	}
	return StatusBarStyleWithPadding().
		Width(a.width).
		Render(commandText)
}

// setStatus shows a transient status message for the given duration.
func (a *App) setStatus(text string, d time.Duration) {
	a.setStatusWithKind(text, StatusInfo, d)
}

// setStatusWithKind shows a transient status message for the given duration and kind.
func (a *App) setStatusWithKind(text string, kind StatusKind, d time.Duration) {
	a.statusText = text
	a.statusKind = kind
	// Cap duration to DefaultStatusDuration by default and as a maximum
	maxDuration := DefaultStatusDuration
	if d <= 0 || d > maxDuration {
		d = maxDuration
	}
	a.statusUntil = time.Now().Add(d)
}

// startSpinner activates the status spinner with a label and returns a Cmd to tick it.
func (a *App) startSpinner(label string) tea.Cmd {
	return a.startSpinnerWithKind(label, StatusInfo)
}

// stopSpinner deactivates the status spinner.
func (a *App) stopSpinner() {
	a.spinnerActive = false
	a.spinnerLabel = ""
}

// startSpinnerWithKind starts spinner with a severity kind.
func (a *App) startSpinnerWithKind(label string, kind StatusKind) tea.Cmd {
	a.spinnerActive = true
	a.spinnerLabel = label
	a.spinnerKind = kind
	return a.statusSpinner.Tick
}

// statusStyle returns a style for a given status kind.
func (a *App) statusStyle(kind StatusKind) lipgloss.Style {
	switch kind {
	case StatusSuccess:
		return StatusSuccessStyle
	case StatusWarn:
		return StatusWarnStyle
	case StatusError:
		return StatusErrorStyle
	default:
		return StatusInfoStyle
	}
}

// getSearchEngineStatus returns a formatted string showing the search engine type and status.
func (a *App) getSearchEngineStatus() string {
	prefix := ""
	if a.icons.Search != "" {
		prefix = a.icons.Search + " "
	}
	switch a.searchEngineType {
	case "bleve":
		return StatusSuccessStyle.Render(prefix + "bleve")
	case "remote":
		return StatusInfoStyle.Render(prefix + "remote")
	case "basic":
		return StatusWarnStyle.Render(prefix + "basic")
	default:
		return StatusInfoStyle.Render(prefix + "unknown")
	}
}

type feedItem struct {
	feed *storage.Feed
}

func (i feedItem) Title() string {
	if i.feed.LastError != "" {
		return terminaltext.Safe(i.feed.Title) + " " + StatusErrorStyle.Render("✗ fetch failed")
	}
	return terminaltext.Safe(i.feed.Title)
}

func (i feedItem) Description() string {
	if i.feed.LastError == "" {
		return terminaltext.Safe(i.feed.Description)
	}
	line := "last refresh failed"
	if !i.feed.LastErrorAt.IsZero() {
		line += " " + i.feed.LastErrorAt.Format("Jan 2, 15:04")
	}
	line += ": " + truncateEnd(terminaltext.Safe(i.feed.LastError), defaultMaxDescriptionLength)
	return ErrorMessageStyle.Render(line)
}

func (i feedItem) FilterValue() string { return terminaltext.Safe(i.feed.Title) }

type articleItem struct {
	article    *storage.Article
	maxDescLen int
}

func (i articleItem) Title() string {
	star := ""
	if i.article.Starred {
		star = StarStyle.Render("★ ")
	}
	if i.article.Read {
		return star + ReadItemStyle.Render(terminaltext.Safe(i.article.Title))
	}
	return star + UnreadItemStyle.Render("● "+terminaltext.Safe(i.article.Title))
}

func (i articleItem) Description() string {
	desc := terminaltext.Safe(i.article.Description)
	limit := i.maxDescLen
	if limit <= 0 {
		limit = defaultMaxDescriptionLength
	}
	desc = truncateEnd(desc, limit)

	timeStr := ""
	if !i.article.Published.IsZero() {
		timeStr = TimeStyle.Render(" • " + i.article.Published.Format("Jan 2, 15:04"))
	}

	return renderMuted(desc) + timeStr
}

func (i articleItem) FilterValue() string { return terminaltext.Safe(i.article.Title) }

type searchResultItem struct {
	feed      *storage.Feed
	article   *storage.Article
	icons     *IconSet
	isArticle bool
}

func (i searchResultItem) Title() string {
	icons := i.iconSet()
	if i.isArticle {
		if i.article.Read {
			return ReadItemStyle.Render(withIcon(icons.Article, terminaltext.Safe(i.article.Title)))
		}
		marker := icons.Article
		if marker == "" {
			marker = icons.Unread
		}
		return UnreadItemStyle.Render(withIcon(marker, terminaltext.Safe(i.article.Title)))
	}

	return FeedTitleStyle.Render(withIcon(icons.Feed, terminaltext.Safe(i.feed.Title)))
}

func (i searchResultItem) iconSet() IconSet {
	if i.icons != nil {
		return *i.icons
	}
	return unicodeIcons
}

func (i searchResultItem) Description() string {
	if i.isArticle {
		desc := truncateEnd(terminaltext.Safe(i.article.Description), searchResultDescLength)

		// Show which feed this article belongs to
		feedName := "Unknown Feed"
		if i.feed != nil {
			feedName = i.feed.Title
			if feedName == "" {
				feedName = i.feed.URL
			}
		}

		timeStr := ""
		if !i.article.Published.IsZero() {
			timeStr = i.article.Published.Format("Jan 2")
		}

		return renderMuted(desc + " • from " + feedName + " • " + timeStr)
	}

	url := truncateMiddle(terminaltext.Safe(i.feed.URL), 80)
	return renderMuted(url)
}

func (i searchResultItem) FilterValue() string {
	if i.isArticle {
		return terminaltext.Safe(i.article.Title + " " + i.article.Description)
	}
	return terminaltext.Safe(i.feed.Title + " " + i.feed.Description)
}

type mediaItem struct {
	url       string
	icons     *IconSet
	mediaType media.Type
	index     int
	total     int
	// isArticle marks the synthetic "open article" entry that
	// openMediaList prepends so users can still reach the parent
	// article's canonical URL even when the article carries multiple
	// media URLs. The entry is not part of currentArticle.MediaURLs.
	isArticle bool
}

func (i mediaItem) Title() string {
	icons := unicodeIcons
	if i.icons != nil {
		icons = *i.icons
	}
	if i.isArticle {
		return withIcon(icons.Article, "Open article")
	}
	var typeStr string
	switch i.mediaType {
	case media.TypeVideo:
		typeStr = withIcon(icons.Video, "Video")
	case media.TypeImage:
		typeStr = withIcon(icons.Image, "Image")
	case media.TypeAudio:
		typeStr = withIcon(icons.Audio, "Audio")
	case media.TypePDF:
		typeStr = withIcon(icons.PDF, "PDF")
	default:
		typeStr = "Unknown"
	}
	return fmt.Sprintf("%s %d/%d", typeStr, i.index+1, i.total)
}

func (i mediaItem) Description() string {
	// Show truncated URL
	url := truncateMiddle(terminaltext.Safe(i.url), 80)
	return url
}

func (i mediaItem) FilterValue() string {
	return terminaltext.Safe(i.url)
}

type feedsLoadedMsg struct {
	feeds []*storage.Feed
	seq   uint64
}

type articlesLoadedMsg struct {
	feedID     string
	seq        uint64
	err        error
	articles   []*storage.Article
	cursor     string
	appendPage bool
	hasMore    bool
}

// articleReadToggledMsg reports the result of an in-place read-state
// flip. The handler mutates the article's Read field on the Update
// goroutine; the list re-reads it on the next render frame so no
// SetItem call is needed and the user's selection / scroll position
// stays put — unlike a full loadArticles reload which resets both.
type articleReadToggledMsg struct {
	articleID string
	seq       uint64
	err       error
	read      bool
}

// articleStarToggledMsg reports the result of an in-place star-state flip,
// mirroring articleReadToggledMsg: the article's Starred field is mutated
// on the Update goroutine and re-read on the next render frame, so the
// list updates without a reload and the selection stays put.
type articleStarToggledMsg struct {
	articleID string
	seq       uint64
	err       error
	starred   bool
}

type articleRenderedMsg struct {
	articleID string
	seq       uint64
	content   string
	err       error
}

type feedAddedMsg struct {
	seq          uint64
	err          error
	added        int
	title        string
	notAttempted bool // local validation/unavailable operations cannot have committed
}

type errorMsg struct {
	err           error
	refreshSeq    uint64 // nonzero only for bulk-refresh failures
	feedsSeq      uint64 // nonzero only for feed-metadata read failures
	preserveError bool   // a failed mutation's reconciliation must not displace errors
}

type feedDeletedMsg struct {
	seq          uint64
	id           string
	err          error
	notAttempted bool
}

type searchResultsMsg struct {
	seq       int
	articleID string
	results   []searchResultItem
	err       error
}

type feedRenamedMsg struct {
	seq          uint64
	id           string
	err          error
	notAttempted bool
}

// refreshDoneMsg summarizes a refresh operation outcome
type refreshDoneMsg struct {
	seq           uint64
	updatedFeeds  int
	addedArticles int
	errors        int
	docCount      int
}

// searchDebounceFireMsg is emitted after a short delay to trigger a debounced search.
type searchDebounceFireMsg struct {
	seq int
}
