package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pders01/fwrd/internal/debuglog"
	"github.com/pders01/fwrd/internal/service"
	"github.com/pders01/fwrd/internal/terminaltext"
	"github.com/spf13/cobra"
)

func runServiceInstall(cmd *cobra.Command, _ []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("load service configuration: %w", err)
	}
	if accessErr := validateServeExposure(svcAddr, cfg, svcAllowUnauthenticated); accessErr != nil {
		return fmt.Errorf("unsafe service configuration: %w", accessErr)
	}
	bin, err := os.Executable()
	if err != nil {
		return fmt.Errorf("cannot resolve the fwrd binary path: %w", err)
	}
	// Resolve symlinks so the unit points at the real binary, not a launcher
	// shim that might move — except when the symlink is the stable handle and
	// the resolved target is the volatile one. Homebrew installs fwrd as a
	// stable .../bin/fwrd symlink into a version-stamped Cellar/Caskroom path
	// that changes on every `brew upgrade`; pointing the service at the
	// resolved path would leave it dangling after the next upgrade, so keep
	// the symlink in that case.
	if resolved, rerr := filepath.EvalSymlinks(bin); rerr == nil && !isVersionedPkgPath(resolved) {
		bin = resolved
	}
	path, err := service.Install(serviceInstallOptions(cmd, cfg, bin, dbPath))
	if err != nil {
		// A non-empty path means the file was written but activation failed —
		// surface the path so the user can enable it by hand.
		if path != "" {
			return fmt.Errorf("service file %q written but activation failed: %w", path, err)
		}
		return fmt.Errorf("service install failed: %w", err)
	}
	logger.Info("service installed and started", "path", path)
	if svcMDNS {
		scheme := "https"
		if !resolveTLSOption(cmd, cfg, svcTLS) {
			scheme = "http"
		}
		if _, port, perr := net.SplitHostPort(svcAddr); perr == nil {
			logger.Info("reachable on the LAN", "url", scheme+"://"+svcMDNSName+".local:"+port)
		}
	}
	return nil
}

// isVersionedPkgPath reports whether p sits inside a package manager's
// version-stamped directory — Homebrew's Cellar (formulae) or Caskroom
// (casks), on macOS or Linuxbrew. Such a path embeds a version that changes
// on `brew upgrade`, so the invoking symlink (e.g. /opt/homebrew/bin/fwrd) is
// the stable handle to record, not the resolved target.
func isVersionedPkgPath(p string) bool {
	for seg := range strings.SplitSeq(p, string(filepath.Separator)) {
		if seg == "Cellar" || seg == "Caskroom" {
			return true
		}
	}
	return false
}

func runServiceStatus(cmd *cobra.Command, _ []string) error {
	status, err := service.Inspect(commandContext(cmd))
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), formatServiceStatus(&status))
	return err
}

func formatServiceStatus(s *service.Status) string {
	var out strings.Builder
	field := func(label, value string) {
		value = strings.NewReplacer("\n", " ", "\t", " ").Replace(terminaltext.Safe(value))
		if value == "" {
			value = "unknown"
		}
		fmt.Fprintf(&out, "%s: %s\n", label, value)
	}
	field("Service", s.State)
	if s.PID > 0 {
		field("PID", strconv.Itoa(s.PID))
	}
	if s.Program != "" || s.PID > 0 {
		field("Launch path", s.Program)
		field("Installed version", s.InstalledVersion)
	}
	if s.PID > 0 {
		field("Running version", s.RunningVersion)
		if s.RunningPath != "" {
			field("Running binary", s.RunningPath)
		}
		switch s.Comparison {
		case service.Current:
			field("Restart needed", "no")
		case service.RestartNeeded:
			field("Restart needed", "yes (the installed binary has changed)")
			field("Restart with", s.RestartCommand)
		default:
			field("Restart needed", "unknown (could not compare executables)")
		}
	}
	return out.String()
}

func runServiceUninstall(_ *cobra.Command, _ []string) error {
	path, err := service.Uninstall()
	if err != nil {
		return fmt.Errorf("service uninstall failed: %w", err)
	}
	logger.Info("service removed", "path", path)
	return nil
}

func runLogs(_ *cobra.Command, _ []string) error {
	var name string
	var args []string

	if logsService {
		n, a, err := service.LogCommand(logsFollow, logsLines)
		if err != nil {
			return fmt.Errorf("cannot locate the service logs: %w", err)
		}
		name, args = n, a
	} else {
		path, err := debuglog.DefaultPath()
		if err != nil {
			return fmt.Errorf("cannot locate the log file: %w", err)
		}
		if _, serr := os.Stat(path); errors.Is(serr, os.ErrNotExist) {
			logger.Info("no debug log yet", "path", path,
				"hint", "run fwrd with --debug to create it, or `fwrd logs --service` for the background service")
			return nil
		}
		name = "tail"
		args = []string{"-n", strconv.Itoa(logsLines)}
		if logsFollow {
			args = append(args, "-f")
		}
		args = append(args, path)
	}

	bin, err := exec.LookPath(name)
	if err != nil {
		return fmt.Errorf("required tool not found on PATH (%s): %w", name, err)
	}
	c := exec.Command(bin, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("logs command failed: %w", err)
	}
	return nil
}
