package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
	charmlog "github.com/charmbracelet/log"
	"github.com/pders01/fwrd/internal/config"
	"github.com/pders01/fwrd/internal/control"
	"github.com/pders01/fwrd/internal/debuglog"
	"github.com/pders01/fwrd/internal/search"
	"github.com/pders01/fwrd/internal/storage"
	"github.com/pders01/fwrd/internal/terminaltext"
	"github.com/pders01/fwrd/internal/tui"
	"github.com/spf13/cobra"
)

// logger is the CLI's operational logger: styled, leveled output on stderr
// via charm's log (colored level badges, timestamps, key=value rendering).
// It carries plugin-load and serve diagnostics; the file-based debuglog
// package is separate and handles verbose per-request tracing.
var logger = charmlog.NewWithOptions(os.Stderr, charmlog.Options{ReportTimestamp: true})

// pluginLogger adapts charm's log to plugins/lua's printf-style Logger
// interface so plugin load events flow through the same styled output.
type pluginLogger struct{}

func (pluginLogger) Infof(format string, args ...any) {
	logger.Info(terminaltext.Safe(fmt.Sprintf(format, args...)))
}
func (pluginLogger) Warnf(format string, args ...any) {
	logger.Warn(terminaltext.Safe(fmt.Sprintf(format, args...)))
}

// Version is the version of the application, set at build time
var Version = "dev"

var (
	cfgFile                   string
	dbPath                    string
	debugFlag                 bool
	quiet                     bool
	forceRefresh              bool
	serveAddr                 string
	serveMDNS                 bool
	serveMDNSName             string
	serveMDNSIPs              []string
	serveMDNSIface            string
	serveTLS                  bool
	serveTLSMode              string
	serveTLSCert              string
	serveTLSKey               string
	serveAudit                bool
	serveAllowUnauthenticated bool
	svcAddr                   string
	svcMDNS                   bool
	svcMDNSName               string
	svcMDNSIPs                []string
	svcMDNSIface              string
	svcTLS                    bool
	svcTLSMode                string
	svcTLSCert                string
	svcTLSKey                 string
	svcAllowUnauthenticated   bool
	netIface                  string
	netAliasIPs               []string
	netPort                   int
	netHTTPS                  bool
	netToPort                 int
	netPrefix                 int
	netMask                   string
	logsFollow                bool
	logsLines                 int
	logsService               bool
	editionJSON               bool
)

var rootCmd = &cobra.Command{
	Use: "fwrd", SilenceErrors: true, SilenceUsage: true,
	Short: "A terminal-based RSS feed aggregator",
	Long:  `fwrd is a fast, terminal-based RSS feed aggregator with full-text search capabilities.`,
	RunE:  runTUI,
}

func init() {
	// Global flags
	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default is $HOME/.config/fwrd/config.toml)")
	rootCmd.PersistentFlags().StringVar(&dbPath, "db", "", "database file path (overrides config)")
	rootCmd.PersistentFlags().BoolVar(&debugFlag, "debug", false, "enable debug logging to ~/.fwrd/fwrd.log")

	// TUI-specific flags
	rootCmd.Flags().BoolVarP(&quiet, "quiet", "q", false, "skip startup banner")
	rootCmd.Flags().BoolVar(&forceRefresh, "force", false, "bypass refresh interval and HTTP validators on refresh")
	rootCmd.Flags().BoolVar(&forceRefresh, "force-refresh", false, "deprecated alias for --force")
	_ = rootCmd.Flags().MarkDeprecated("force-refresh", "use --force")

	// serve flags
	serveCmd.Flags().BoolVar(&serveAllowUnauthenticated, "allow-unauthenticated", false, "explicitly allow non-loopback serving without authentication")
	serveCmd.Flags().StringVar(&serveAddr, "addr", "127.0.0.1:8080", "address to bind the web server")
	serveCmd.Flags().BoolVar(&serveMDNS, "mdns", false, "advertise the web view on the LAN over mDNS (e.g. https://fwrd.local:PORT)")
	serveCmd.Flags().StringVar(&serveMDNSName, "mdns-name", "fwrd", "mDNS hostname label; advertised as <name>.local")
	serveCmd.Flags().StringArrayVar(&serveMDNSIPs, "mdns-ip", nil, "advertise <name>.local for these alias IP(s) from fwrd net up, each scoped to its subnet (repeatable); default: all LAN interfaces")
	serveCmd.Flags().StringVar(&serveMDNSIface, "mdns-iface", "", "comma-separated interfaces to advertise on (e.g. en0,en9); default: auto-detected LAN interfaces")
	serveCmd.Flags().BoolVar(&serveTLS, "tls", true, "serve over HTTPS (auto self-signed cert); --tls=false for plain HTTP")
	serveCmd.Flags().StringVar(&serveTLSMode, "tls-mode", "", "TLS cert source: self-signed (default) | local-ca | file")
	serveCmd.Flags().StringVar(&serveTLSCert, "tls-cert", "", "path to a TLS certificate (PEM); requires --tls-key (implies file mode)")
	serveCmd.Flags().StringVar(&serveTLSKey, "tls-key", "", "path to the TLS private key (PEM); requires --tls-cert")
	serveCmd.Flags().BoolVar(&serveAudit, "audit", false, "log every inbound and outbound HTTP request as JSON lines to ~/.fwrd/audit.log (or [web.audit] path)")

	// net flags: the alias-IP + firewall redirect that exposes fwrd.local on
	// port 80 without colliding with a host process already on :80.
	netUpCmd.Flags().StringVar(&netIface, "iface", "", "LAN interface for the alias IP(s) (e.g. en0); default: auto-detected from each --alias-ip's subnet")
	netUpCmd.Flags().StringArrayVar(&netAliasIPs, "alias-ip", nil, "dedicated, currently-unused LAN IP to give fwrd; repeat once per LAN for port 80 on each")
	netUpCmd.Flags().IntVar(&netPort, "port", 80, "public port to redirect from")
	netUpCmd.Flags().BoolVar(&netHTTPS, "https", true, "also redirect :443 so bare https://<name>.local works (serve is HTTPS by default); --https=false maps only --port")
	netUpCmd.Flags().IntVar(&netToPort, "to-port", 8080, "fwrd's unprivileged port to redirect to")
	netUpCmd.Flags().IntVar(&netPrefix, "prefix", 24, "CIDR prefix length for the alias IP (Linux)")
	netUpCmd.Flags().StringVar(&netMask, "mask", "255.255.255.0", "netmask for the alias IP (macOS)")
	netCmd.AddCommand(netUpCmd)
	netCmd.AddCommand(netDownCmd)
	netCmd.AddCommand(netStatusCmd)

	// logs flags
	logsCmd.Flags().BoolVarP(&logsFollow, "follow", "f", false, "stream new log lines as they are written")
	logsCmd.Flags().IntVarP(&logsLines, "lines", "n", 200, "number of trailing lines to show")
	logsCmd.Flags().BoolVar(&logsService, "service", false, "show the background service's logs instead of fwrd's debug log")

	// Service installation is private by default, just like ad-hoc serve.
	serviceInstallCmd.Flags().BoolVar(&svcAllowUnauthenticated, "allow-unauthenticated", false, "explicitly allow non-loopback serving without authentication")
	serviceInstallCmd.Flags().StringVar(&svcAddr, "addr", "127.0.0.1:8080", "address the service binds")
	serviceInstallCmd.Flags().BoolVar(&svcMDNS, "mdns", false, "advertise the service over mDNS as <name>.local")
	serviceInstallCmd.Flags().StringVar(&svcMDNSName, "mdns-name", "fwrd", "mDNS hostname label; advertised as <name>.local")
	serviceInstallCmd.Flags().StringArrayVar(&svcMDNSIPs, "mdns-ip", nil, "advertise these alias IP(s) from fwrd net up, each scoped to its subnet (repeatable); for bare HTTP/HTTPS access")
	serviceInstallCmd.Flags().StringVar(&svcMDNSIface, "mdns-iface", "", "comma-separated interfaces to advertise on; default: auto-detected LAN interfaces")
	serviceInstallCmd.Flags().BoolVar(&svcTLS, "tls", true, "serve over HTTPS (auto self-signed cert); --tls=false for plain HTTP")
	serviceInstallCmd.Flags().StringVar(&svcTLSMode, "tls-mode", "", "TLS cert source: self-signed (default) | local-ca | file")
	serviceInstallCmd.Flags().StringVar(&svcTLSCert, "tls-cert", "", "path to a TLS certificate (PEM); requires --tls-key")
	serviceInstallCmd.Flags().StringVar(&svcTLSKey, "tls-key", "", "path to the TLS private key (PEM); requires --tls-cert")
	serviceCmd.AddCommand(serviceInstallCmd)
	serviceCmd.AddCommand(serviceUninstallCmd)
	serviceCmd.AddCommand(serviceStatusCmd)

	// Add commands
	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(feedCmd)
	rootCmd.AddCommand(editionCmd)
	rootCmd.AddCommand(pluginsCmd)
	rootCmd.AddCommand(serveCmd)
	rootCmd.AddCommand(serviceCmd)
	rootCmd.AddCommand(netCmd)
	rootCmd.AddCommand(logsCmd)
}

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Serve the web reader and feed-management interface",
	Long: `serve starts an HTTP server rendering the same feeds, articles, and
search backing the TUI. Article content is served as sanitized HTML rather
than the lossy terminal markdown the TUI must use.

The server owns the database and search index; concurrent TUI and CLI sessions
use local IPC. Non-loopback serving requires authentication or an explicit
--allow-unauthenticated opt-in.`,
	RunE: runServe,
}

var serviceCmd = &cobra.Command{
	Use:   "service",
	Short: "Manage the fwrd background web service",
	Long: `service manages a per-user background service that runs "fwrd serve":
a systemd user unit on Linux, a launchd LaunchAgent on macOS. It installs
under your home directory and needs no root.`,
}

var serviceInstallCmd = &cobra.Command{
	Use:   "install",
	Short: "Install and start the fwrd web service for the current user",
	RunE:  runServiceInstall,
}

var serviceStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show the managed service and check whether it needs a restart",
	Args:  cobra.NoArgs,
	RunE:  runServiceStatus,
}

var serviceUninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "Stop and remove the fwrd web service",
	RunE:  runServiceUninstall,
}

var netCmd = &cobra.Command{
	Use:   "net",
	Short: "Expose fwrd at https://fwrd.local using alias-IP firewall redirects",
	Long: `net maps an alias IP's ports 80 and 443 to fwrd's unprivileged serve
port by default, without colliding with another server on the host.
Use --https=false to redirect only --port.

It gives fwrd its own LAN IP (an alias on your network interface) and installs
firewall redirects — pf on macOS, nftables on Linux — from that IP's public
ports to fwrd's serve port. Run serve with a LAN bind, configured authentication,
and --mdns --mdns-ip to advertise the alias IP. Networking setup does not
configure authentication or change serve's loopback-only default.

Because it changes interface and firewall state, "net up"/"net down" need root
(sudo). The binding is not reboot-persistent; re-run "fwrd net up" afterward.`,
}

var netUpCmd = &cobra.Command{
	Use:   "up",
	Short: "Assign the alias IP and install firewall redirects (needs sudo)",
	RunE:  runNetUp,
}

var netDownCmd = &cobra.Command{
	Use:   "down",
	Short: "Remove the alias IP and redirect installed by `net up` (needs sudo)",
	RunE:  runNetDown,
}

var netStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show active alias-IP firewall redirects, if any",
	RunE:  runNetStatus,
}

var logsCmd = &cobra.Command{
	Use:   "logs",
	Short: "Tail fwrd's logs (debug log, or the background service with --service)",
	Long: `logs is a convenience wrapper around the underlying log tools. By default
it tails fwrd's own debug log (~/.fwrd/fwrd.log). With --service it shows the
background service's output instead: journalctl on Linux, the LaunchAgent's
~/.fwrd/serve.*.log files on macOS.`,
	RunE: runLogs,
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Show version information",
	Run: func(_ *cobra.Command, _ []string) {
		fmt.Printf("fwrd %s\n", Version)
		fmt.Println("RSS aggregator")
		fmt.Println("github.com/pders01/fwrd")
	},
}

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Configuration management",
}

var configGenCmd = &cobra.Command{
	Use:   "generate",
	Short: "Generate default configuration without overwriting an existing file",
	RunE: func(_ *cobra.Command, _ []string) error {
		home, _ := os.UserHomeDir()
		configDir := filepath.Join(home, ".config", "fwrd")
		configFile := filepath.Join(configDir, "config.toml")

		if err := config.GenerateDefaultConfig(configFile); err != nil {
			return fmt.Errorf("generate config: %w", err)
		}
		fmt.Printf("Generated default configuration at: %s\n", configFile)
		return nil
	},
}

var feedCmd = &cobra.Command{
	Use:   "feed",
	Short: "Feed management commands",
}

var feedListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all feeds",
	RunE:  listFeeds,
}

var feedAddCmd = &cobra.Command{
	Use:   "add [URL]",
	Short: "Add a new feed",
	Args:  cobra.ExactArgs(1),
	RunE:  addFeed,
}

var feedDeleteCmd = &cobra.Command{
	Use:   "delete [URL or ID]",
	Short: "Delete a feed",
	Args:  cobra.ExactArgs(1),
	RunE:  deleteFeed,
}

var feedRefreshCmd = &cobra.Command{
	Use:   "refresh",
	Short: "Refresh all feeds",
	RunE:  refreshFeeds,
}

var feedExportCmd = &cobra.Command{
	Use:   "export [path]",
	Short: "Export feeds to an OPML file",
	Long: `export writes all stored feeds to an OPML 2.0 file other readers can
import. Pass "-" as the path to write to stdout.`,
	Args: cobra.ExactArgs(1),
	RunE: exportFeeds,
}

var feedDeskCmd = &cobra.Command{
	Use:   "desk [URL or ID] [desk]",
	Short: "Assign a feed to a stable editorial desk",
	Args:  cobra.ExactArgs(2),
	RunE:  setFeedDesk,
}

var feedImportCmd = &cobra.Command{
	Use:   "import [path]",
	Short: "Import feeds from an OPML file",
	Long: `import reads an OPML file and adds each listed feed, fetching it once
so its articles are available immediately. Feeds that are already present or
fail to fetch are reported and skipped; the rest still import. Pass "-" to
read from stdin.`,
	Args: cobra.ExactArgs(1),
	RunE: importFeeds,
}

var editionCmd = &cobra.Command{
	Use:   "edition",
	Short: "Inspect editorial composition",
}

var editionDiagnosticsCmd = &cobra.Command{
	Use:   "diagnostics",
	Short: "Report source, desk, topic, fallback, and lead composition",
	RunE:  reportEditionDiagnostics,
}

var pluginsCmd = &cobra.Command{
	Use:   "plugins",
	Short: "Inspect installed plugins",
}

var pluginsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List loaded Lua plugins",
	RunE:  listPlugins,
}

func init() {
	configCmd.AddCommand(configGenCmd)
	feedCmd.AddCommand(feedListCmd)
	feedCmd.AddCommand(feedAddCmd)
	feedCmd.AddCommand(feedDeleteCmd)
	feedCmd.AddCommand(feedRefreshCmd)
	feedCmd.AddCommand(feedExportCmd)
	feedCmd.AddCommand(feedImportCmd)
	feedCmd.AddCommand(feedDeskCmd)
	editionCmd.AddCommand(editionDiagnosticsCmd, newStoriesCommand())
	editionDiagnosticsCmd.Flags().BoolVar(&editionJSON, "json", false, "emit machine-readable JSON")
	pluginsCmd.AddCommand(pluginsListCmd)

	// Add force flag to refresh command (with a deprecated alias matching
	// the root TUI flag, so the same name works in both contexts).
	feedRefreshCmd.Flags().BoolVar(&forceRefresh, "force", false, "bypass refresh interval and HTTP validators")
	feedRefreshCmd.Flags().BoolVar(&forceRefresh, "force-refresh", false, "deprecated alias for --force")
	_ = feedRefreshCmd.Flags().MarkDeprecated("force-refresh", "use --force")
}

func runTUI(_ *cobra.Command, _ []string) error {
	if !quiet {
		tui.ShowBanner(Version)
	}

	// Setup debug logging if requested
	if debugFlag {
		debuglog.SetupWithBool(true)
	}

	return withSessionAndConfig(false, true, func(session *control.Session, cfg *config.Config) error {
		for _, w := range config.Warnings(cfg) {
			logger.Warn(w)
		}
		app := tui.NewAppWithSession(session, cfg)
		defer app.Close()

		// Pass force refresh option to TUI
		if forceRefresh {
			app.SetForceRefresh(true)
		}

		p := tea.NewProgram(app, tea.WithAltScreen())

		if _, err := p.Run(); err != nil {
			return fmt.Errorf("TUI error: %w", err)
		}

		return nil
	})
}

// printCommandError prints err to stderr. For known
// conditions (e.g. another fwrd holding the bolt lock) it adds a hint
// instead of the raw wrapped error.
func printCommandError(err error) {
	if errors.Is(err, storage.ErrDatabaseLocked) {
		fmt.Fprintln(os.Stderr, "Error: another fwrd process is already using the database.")
		fmt.Fprintln(os.Stderr, "Hint: close the other instance, or pass --db to use a different file.")
		return
	}
	if errors.Is(err, search.ErrIndexLocked) {
		fmt.Fprintln(os.Stderr, "Error: the search index is locked by another fwrd process.")
		fmt.Fprintln(os.Stderr, "Hint: close the other instance, or pass --db to use a different file (the index follows it).")
		return
	}
	if errors.Is(err, syscall.EADDRINUSE) {
		fmt.Fprintf(os.Stderr, "Error: %s\n", terminaltext.Safe(err.Error()))
		fmt.Fprintln(os.Stderr, "Hint: another process is already on that port. Pick a free one with --addr, "+
			"or expose port 80 without a conflict via `fwrd net up` (see README: \"Serving on port 80\").")
		return
	}
	fmt.Fprintf(os.Stderr, "Error: %s\n", terminaltext.Safe(err.Error()))
}

func commandContext(cmd *cobra.Command) context.Context {
	if cmd == nil {
		return context.Background()
	}
	return cmd.Context()
}

func run() int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := rootCmd.ExecuteContext(ctx); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() > 0 {
			return ee.ExitCode()
		}
		printCommandError(err)
		return 1
	}
	return 0
}

func main() { os.Exit(run()) }
