package control

import (
	"context"
	"errors"
	"io"

	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/debuglog"
	"github.com/pders01/fwrd/internal/feed"
	pluginlua "github.com/pders01/fwrd/internal/plugins/lua"
	"github.com/pders01/fwrd/internal/search"
	"github.com/pders01/fwrd/internal/storage"
)

// NewLocalSession borrows an already-open store. Serve and embedded TUIs use
// this constructor when the store's lifetime belongs to their caller.
func NewLocalSession(store *storage.Store, cfg *config.Config) *Session {
	manager := feed.NewManager(store, cfg)
	coord := NewMutationCoordinator(&LocalOps{Store: store, Manager: manager})
	return &Session{Store: store, Manager: manager, Coordinator: coord, Feeds: coord, Search: search.NewEngine(store), borrowed: true}
}

type runtimeLogger struct{}

func (runtimeLogger) Infof(f string, args ...any) { debuglog.Infof(f, args...) }
func (runtimeLogger) Warnf(f string, args ...any) { debuglog.Warnf(f, args...) }

type cleanup func()

func (c cleanup) Close() error { c(); return nil }

// StartRuntime is called before serving requests. Read-only commands skip
// it, and remote sessions use their owner's already-configured runtime.
func (s *Session) StartRuntime(cfg *config.Config, log pluginlua.Logger, watch bool) error {
	if s.IsRemote() || s.started {
		return nil
	}
	engine, err := search.Open(s.Store, cfg.Database)
	if err != nil {
		return err
	}
	s.Search = engine
	s.started = true
	if closer, ok := engine.(io.Closer); ok {
		s.closers = append(s.closers, closer)
	}
	if listener, ok := engine.(feed.DataListener); ok {
		s.Manager.RegisterDataListener(listener)
	}
	if listener, ok := engine.(feed.DeleteListener); ok {
		s.Manager.RegisterDeleteListener(listener)
	}
	if scope, ok := engine.(feed.BatchScope); ok {
		s.Manager.RegisterBatchScope(scope)
	}
	if log == nil {
		log = runtimeLogger{}
	}
	s.startPlugins(log, watch)
	return nil
}

func (s *Session) startPlugins(log pluginlua.Logger, watch bool) {
	dir := pluginlua.DefaultPluginDir()
	if dir == "" {
		return
	}
	if err := pluginlua.EnsureDefaults(dir); err != nil {
		log.Warnf("seeding default lua plugins: %v", err)
	}
	registry := s.Manager.PluginRegistry()
	bindings := pluginlua.Bindings{HTTPClient: s.Manager.PluginHTTPClient(), Logger: log}
	if _, err := pluginlua.LoadAndRegister(registry, dir, bindings); err != nil {
		log.Warnf("loading lua plugins: %v", err)
	}
	s.closers = append(s.closers, cleanup(func() {
		for _, plugin := range registry.ListPlugins() {
			if p, ok := plugin.(*pluginlua.Plugin); ok {
				p.Close()
			}
		}
	}))
	if !watch {
		return
	}
	watcher, err := pluginlua.NewWatcher(registry, dir, bindings)
	if err != nil {
		log.Warnf("plugin hot-reload disabled: %v", err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := watcher.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			log.Warnf("plugin watcher exited: %v", err)
		}
	}()
	s.closers = append(s.closers, cleanup(func() { cancel(); <-done }))
}
