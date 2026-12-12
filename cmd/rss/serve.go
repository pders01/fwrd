package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/pders01/dotlocal/mdns"
	"github.com/pders01/fwrd/internal/audit"
	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/control"
	"github.com/pders01/fwrd/internal/debuglog"
	"github.com/pders01/fwrd/internal/ipc"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/pders01/fwrd/internal/web"
	"github.com/pders01/fwrd/internal/web/webtls"
	"github.com/spf13/cobra"
)

func runServe(cmd *cobra.Command, _ []string) error {
	if debugFlag {
		debuglog.SetupWithBool(true)
	}

	return withStoreAndConfig(func(store *storage.Store, cfg *config.Config) error {
		for _, w := range config.Warnings(cfg) {
			logger.Warn(w)
		}

		if accessErr := validateServeExposure(serveAddr, cfg, serveAllowUnauthenticated); accessErr != nil {
			return accessErr
		}
		session := control.NewLocalSession(store, cfg)
		defer session.Close()
		if err := session.StartRuntime(cfg, pluginLogger{}, false); err != nil {
			return err
		}
		manager, searcher, coord := session.Manager, session.Search, session.Coordinator
		srv, err := web.NewServer(store, manager, searcher, cfg, coord)
		if err != nil {
			return fmt.Errorf("failed to build web server: %w", err)
		}

		// Audit log: records every inbound request and — via the shared
		// client's RoundTripper — every outbound feed/plugin fetch. Off
		// unless --audit or [web.audit] enabled. Open before binding so a bad
		// path fails fast like a TLS or bind error.
		if resolveAuditEnabled(cmd, cfg) {
			auditPath := firstNonEmpty(cfg.Web.Audit.Path, defaultAuditPath())
			al, aerr := audit.Open(auditPath)
			if aerr != nil {
				return fmt.Errorf("audit log: %w", aerr)
			}
			defer al.Close()
			manager.UseAuditLogger(al)
			srv.UseAudit(al)
			logger.Info("audit log enabled", "path", auditPath)
		}

		// Bind before announcing anything: if the port is taken, fail fast with
		// a clear error rather than logging "serving" and advertising an mDNS
		// name for a server that never came up.
		ln, err := srv.Listen(serveAddr)
		if err != nil {
			return err
		}
		defer ln.Close()

		// Resolve TLS before announcing anything: a cert problem should fail
		// fast like a bind failure, not after we've logged "serving".
		scheme := "http"
		if tlsEnabled := resolveTLSEnabled(cmd, cfg); tlsEnabled {
			src, sourceErr := webtls.NewSource(
				firstNonEmpty(serveTLSMode, cfg.Web.TLS.Mode),
				firstNonEmpty(cfg.Web.TLS.Dir, defaultTLSDir()),
				firstNonEmpty(serveTLSCert, cfg.Web.TLS.CertFile),
				firstNonEmpty(serveTLSKey, cfg.Web.TLS.KeyFile),
				tlsHosts(),
			)
			if sourceErr != nil {
				return sourceErr
			}
			tcfg, tlsErr := src.TLSConfig()
			if tlsErr != nil {
				return fmt.Errorf("tls: %w", tlsErr)
			}
			srv.UseTLS(tcfg)
			scheme = "https"
			logger.Info("tls enabled", "source", src.Describe())
		}

		// getStore canonicalized and validated this exact path before opening
		// bbolt, so the endpoint identity cannot describe a different file.
		ep := ipc.NewEndpoint(cfg.Database.Path)
		rpcSrv, err := control.NewRPCServerWithSearch(ep, store, coord, searcher)
		if err != nil {
			_ = ln.Close()
			return fmt.Errorf("start IPC server: %w", err)
		}
		defer rpcSrv.Close()

		// Serve IPC in a goroutine alongside HTTP.
		ipcErrCh := make(chan error, 1)
		go func() {
			ipcErrCh <- rpcSrv.Serve()
		}()

		if !isLoopbackBind(serveAddr) && !srv.AuthEnabled() {
			logger.Warn("serving on a non-loopback address without authentication; "+
				"anyone who can reach it can read and modify your feeds",
				"fix", "set [web.auth] in your config, or front it with a reverse proxy "+
					"handling auth (README: \"Exposing the web view\")")
		}

		if serveMDNS {
			if adv := startMDNS(serveAddr, scheme); adv != nil {
				defer func() { _ = adv.Close() }()
			}
		}

		serveCtx, cancelServe := context.WithCancel(context.Background())
		signalCtx, stopSignals := signal.NotifyContext(serveCtx, os.Interrupt, syscall.SIGTERM)
		defer func() {
			stopSignals()
			cancelServe()
		}()

		httpErrCh := make(chan error, 1)
		go func() { httpErrCh <- srv.ServeContext(signalCtx, ln) }()

		logger.Info("serving", "url", scheme+"://"+serveAddr, "ipc", ep.Address)

		var firstErr error
		httpDone, ipcDone := false, false
		select {
		case <-signalCtx.Done():
			fmt.Fprintln(os.Stderr, "\nshutting down… (waiting for in-flight requests)")
		case err := <-httpErrCh:
			httpDone = true
			if err != nil {
				firstErr = fmt.Errorf("web server error: %w", err)
			}
		case err := <-ipcErrCh:
			ipcDone = true
			if err != nil {
				firstErr = fmt.Errorf("ipc server error: %w", err)
			}
		}

		cancelServe()
		stopSignals()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), web.ShutdownGrace)
		shutdownErr := rpcSrv.Shutdown(shutCtx)
		shutCancel()
		if shutdownErr != nil && !errors.Is(shutdownErr, context.DeadlineExceeded) {
			firstErr = errors.Join(firstErr, fmt.Errorf("ipc shutdown: %w", shutdownErr))
		}

		if !httpDone {
			if err := <-httpErrCh; err != nil {
				firstErr = errors.Join(firstErr, fmt.Errorf("web server error: %w", err))
			}
		}
		if !ipcDone {
			if err := <-ipcErrCh; err != nil && !errors.Is(err, net.ErrClosed) {
				firstErr = errors.Join(firstErr, fmt.Errorf("ipc server error: %w", err))
			}
		}
		return firstErr
	})
}

// splitCSV splits a comma-separated flag value into trimmed, non-empty parts.
func splitCSV(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// startMDNS advertises the web view over mDNS as <mdns-name>.local. A failure
// is non-fatal — the server still runs, just without the .local alias — so it
// logs and returns nil rather than aborting serve.
func startMDNS(addr, scheme string) *mdns.Advertiser {
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		logger.Warn("mDNS disabled: cannot parse serve address", "addr", addr, "err", err)
		return nil
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		logger.Warn("mDNS disabled: invalid port", "port", portStr, "err", err)
		return nil
	}
	if isLoopbackBind(addr) && len(serveMDNSIPs) == 0 {
		logger.Warn("mDNS advertises a LAN address but the server is bound to loopback; "+
			"clients resolving the .local name cannot reach it",
			"fix", "bind a non-loopback address, e.g. --addr 0.0.0.0:"+portStr)
	}

	var adv *mdns.Advertiser
	if len(serveMDNSIPs) > 0 {
		// Advertise the dedicated alias IP(s) from `fwrd net up`, each scoped to
		// its subnet, so clients resolve the name to the redirect target on
		// whichever LAN they're on rather than to every interface.
		ips := make([]net.IP, 0, len(serveMDNSIPs))
		for _, s := range serveMDNSIPs {
			ip := net.ParseIP(s)
			if ip == nil {
				logger.Warn("mDNS disabled: invalid --mdns-ip", "ip", s)
				return nil
			}
			ips = append(ips, ip)
		}
		adv, err = mdns.AdvertiseScoped(serveMDNSName, port, ips, mdns.Options{Info: "fwrd web view"})
	} else {
		// One scoped responder per interface, so <name>.local resolves to the
		// reachable address on whichever LAN a client sits on (multi-homed host).
		adv, err = mdns.Advertise(serveMDNSName, port, mdns.Options{
			Info:       "fwrd web view",
			Interfaces: splitCSV(serveMDNSIface),
		})
	}
	if err != nil {
		logger.Warn("mDNS disabled", "err", err)
		return nil
	}
	logger.Info("mDNS advertising", "url", scheme+"://"+serveMDNSName+".local:"+portStr, "on", strings.Join(adv.Targets, " "))
	return adv
}

// resolveTLSEnabled decides whether serve runs HTTPS. The --tls flag wins when
// explicitly set; otherwise [web.tls].enabled is honoured; otherwise TLS is on
// (HTTPS-by-default).
func resolveTLSEnabled(cmd *cobra.Command, cfg *config.Config) bool {
	return resolveTLSOption(cmd, cfg, serveTLS)
}

// tlsHosts assembles the SAN list the generated certificate must cover: the
// loopback names, the host's name, the mDNS .local name, every advertised
// alias IP, and a concrete (non-wildcard) bind host.
func tlsHosts() []string {
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	if h, err := os.Hostname(); err == nil && h != "" {
		hosts = append(hosts, h)
	}
	if serveMDNSName != "" {
		hosts = append(hosts, serveMDNSName+".local")
	}
	hosts = append(hosts, serveMDNSIPs...)
	if host, _, err := net.SplitHostPort(serveAddr); err == nil {
		switch host {
		case "", "0.0.0.0", "::":
			// wildcard bind: nothing concrete to pin
		default:
			hosts = append(hosts, host)
		}
	}
	return hosts
}

// defaultTLSDir is the fallback certificate directory when config does not set
// one (mirrors config's ~/.fwrd/tls default for ad-hoc invocations).
func defaultTLSDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".fwrd", "tls")
}

// resolveAuditEnabled decides whether request auditing is on: an explicit
// --audit flag wins, otherwise the [web.audit] config value, otherwise off.
func resolveAuditEnabled(cmd *cobra.Command, cfg *config.Config) bool {
	if cmd != nil && cmd.Flags().Changed("audit") {
		return serveAudit
	}
	if cfg != nil {
		return cfg.Web.Audit.Enabled
	}
	return false
}

func defaultAuditPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".fwrd", "audit.log")
}

// firstNonEmpty returns the first non-empty string, or "".
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// isLoopbackBind reports whether addr binds only the loopback interface,
// so the warning about unauthenticated exposure is suppressed for the
// default 127.0.0.1 bind. A bare port (":8080") or 0.0.0.0/empty host
// counts as non-loopback because it accepts off-box connections.
// validateServeExposure fails closed before binding or installing a service.
func validateServeExposure(addr string, cfg *config.Config, allow bool) error {
	if cfg == nil {
		return fmt.Errorf("web configuration is required")
	}
	if (cfg.Web.Auth.Username == "") != (cfg.Web.Auth.Password == "") {
		return fmt.Errorf("web.auth requires both a non-empty username and password")
	}
	if !isLoopbackBind(addr) && cfg.Web.Auth.Username == "" && !allow && !cfg.Web.AllowUnauthenticated {
		return fmt.Errorf("non-loopback serving requires [web.auth] credentials or an explicit --allow-unauthenticated opt-in")
	}
	return nil
}

func isLoopbackBind(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
