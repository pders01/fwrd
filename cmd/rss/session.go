package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/control"
	"github.com/pders01/fwrd/internal/ipc"
	pluginlua "github.com/pders01/fwrd/internal/plugins/lua"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/pders01/fwrd/internal/validation"
)

func loadConfig() (*config.Config, error) {
	cfg, err := config.Load(cfgFile)
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

// deriveIndexPath returns the Bleve index path sited next to a database
// path, mirroring the fallback used when no index is configured.
func deriveIndexPath(dbFilePath string) string {
	return config.DerivedIndexPath(dbFilePath)
}

func configuredDBPath(cfg *config.Config) string {
	if dbPath != "" {
		return dbPath
	}
	return cfg.Database.Path
}

// secureDBPath applies the same validation and directory creation to local,
// remote, and serve command paths so endpoint identity cannot diverge.
func secureDBPath(path string) (string, error) {
	if path == storage.MemoryPath {
		return path, nil
	}
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		path = filepath.Join(home, ".fwrd", "fwrd.db")
	} else if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		path = filepath.Join(home, path[2:])
	}

	canonicalPath, err := ipc.CanonicalDBPath(path)
	if err != nil {
		return "", fmt.Errorf("canonicalize database path: %w", err)
	}
	pathHandler := validation.NewSecurePathHandler()
	validatedPath, err := pathHandler.GetSecureDBPath(canonicalPath)
	if err != nil {
		return "", fmt.Errorf("invalid database path: %w", err)
	}
	if _, err = pathHandler.EnsureSecureDirectory(filepath.Dir(validatedPath)); err != nil {
		return "", fmt.Errorf("failed to create database directory: %w", err)
	}
	return validatedPath, nil
}

// resolveDatabase chooses the index once using the same canonical identity
// used for bbolt and IPC. An alias of the configured DB retains its index.
func resolveDatabase(cfg *config.Config) error {
	path, err := secureDBPath(configuredDBPath(cfg))
	if err != nil {
		return err
	}
	configured := cfg.Database.Path
	if configured != storage.MemoryPath {
		configured, _ = ipc.CanonicalDBPath(configured)
	}
	if path == storage.MemoryPath || path != configured || !cfg.Database.ExplicitIndex {
		cfg.Database.SearchIndex = deriveIndexPath(path)
		if home, homeErr := os.UserHomeDir(); homeErr == nil && path != storage.MemoryPath {
			standard, canonicalErr := ipc.CanonicalDBPath(filepath.Join(home, ".fwrd", "fwrd.db"))
			if canonicalErr == nil && standard == path {
				cfg.Database.SearchIndex = filepath.Join(home, ".fwrd", "index.bleve")
			}
		}
	}
	cfg.Database.Path = path
	return nil
}

func getStore(cfg *config.Config) (*storage.Store, error) {
	if err := resolveDatabase(cfg); err != nil {
		return nil, err
	}
	return storage.NewLocalStoreWithTimeout(cfg.Database.Path, cfg.Database.Timeout)
}

// withSession creates a local or IPC session. Mutating local sessions also
// load plugins and own the Bleve listeners, matching serve-side semantics.
func withSession(mutating bool, fn func(*control.Session) error) error {
	return withSessionAndConfig(mutating, false, func(session *control.Session, _ *config.Config) error {
		return fn(session)
	})
}

func withSessionAndConfig(mutating, interactive bool, fn func(*control.Session, *config.Config) error) error {
	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	if resolveErr := resolveDatabase(cfg); resolveErr != nil {
		return resolveErr
	}
	validatedPath := cfg.Database.Path
	options := []control.SessionOption{
		control.WithOpenTimeout(cfg.Database.Timeout),
		control.WithCanonicalDBPath(),
	}
	sess, err := control.OpenSession(validatedPath, cfg, options...)
	if err != nil {
		return fmt.Errorf("failed to open session: %w", err)
	}
	defer sess.Close()
	if mutating || interactive {
		var log pluginlua.Logger = pluginLogger{}
		if interactive {
			log = nil
		}
		if err := sess.StartRuntime(cfg, log, interactive); err != nil {
			return err
		}
	}
	return fn(sess, cfg)
}

// withStoreAndConfig provides access to both store and config with proper cleanup
func withStoreAndConfig(fn func(*storage.Store, *config.Config) error) error {
	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	store, err := getStore(cfg)
	if err != nil {
		return fmt.Errorf("failed to open store: %w", err)
	}
	defer store.Close()

	return fn(store, cfg)
}
