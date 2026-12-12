//go:build darwin || linux

package service

import (
	"context"
	"debug/buildinfo"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type fileID struct{ device, inode uint64 }

type executable struct {
	id      fileID
	version string
	path    string
}

// Inspect never runs the configured executable, opens the database or
// contacts the web server. The latter may be unavailable during reindexing.
func Inspect(ctx context.Context) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s, err := managerStatus(ctx)
	if err != nil {
		return Status{}, err
	}
	installed := inspectFile(s.Program)
	s.InstalledVersion = installed.version
	if s.PID == 0 {
		return s, nil
	}
	running := runningExecutable(ctx, s.PID, s.Program)
	// Don't report a stale PID or recommend a restart across an actual restart.
	after, err := managerStatus(ctx)
	if err != nil {
		return Status{}, err
	}
	if after.PID != s.PID || after.Program != s.Program || after.State != s.State {
		return Status{}, errors.New("service changed during inspection; run status again")
	}
	s.RunningPath = running.path
	s.RunningVersion = running.version
	s.Comparison = compare(installed.id, running.id)
	if s.Comparison == Current {
		s.RunningVersion = s.InstalledVersion
	}
	return s, nil
}

func compare(installed, running fileID) Comparison {
	if installed.inode == 0 || running.inode == 0 {
		return Unknown
	}
	if installed == running {
		return Current
	}
	return RestartNeeded
}

// Obtain both the identity and the version from the same open descriptor.
// A replaced path must not supply a version for an older mapped executable.
func inspectFile(path string) executable {
	if !filepath.IsAbs(path) {
		return executable{}
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return executable{}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return executable{}
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return executable{}
	}
	image := executable{id: fileID{uint64(stat.Dev), stat.Ino}, path: path}
	build, err := buildinfo.Read(f)
	if err != nil || build.Path != "github.com/pders01/fwrd/cmd/rss" {
		return image
	}
	for _, setting := range build.Settings {
		if setting.Key == "-ldflags" {
			image.version = releaseVersion(setting.Value)
		}
	}
	return image
}

// GoReleaser sets main.Version explicitly. The module pseudo-version can
// point to an older tag; don't present it as the version of this release.
func releaseVersion(flags string) string {
	fields := strings.Fields(flags)
	for i, field := range fields {
		if i > 0 && fields[i-1] == "-X" || strings.HasPrefix(field, "-X=") {
			if v, ok := strings.CutPrefix(strings.TrimPrefix(field, "-X="), "main.Version="); ok {
				return v
			}
		}
	}
	return ""
}
