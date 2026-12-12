package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/pders01/dotlocal/port80"
	"github.com/spf13/cobra"
)

// netName is the fixed identifier for fwrd's port80 binding: it names the pf
// sub-anchor / nftables table and the ~/.fwrd/port80.json state file.
const netName = "fwrd"

// netPorts is the set of public ports `fwrd net up` redirects onto fwrd's app
// port. It always includes the base port and, when https is set, 443 — so the
// bare https://<name>.local (:443) resolves and the cleartext :80 → :443 308
// from HTTPS-by-default serve lands on a mapped port. The result is de-duped
// (port already 443, or 443 disabled) preserving order, matching port80's own
// normalization.
func netPorts(port int, https bool) []int {
	ports := []int{port}
	if https && port != 443 {
		ports = append(ports, 443)
	}
	return ports
}

// joinPorts renders a port set as ":80, :443" for log output.
func joinPorts(ports []int) string {
	parts := make([]string, len(ports))
	for i, p := range ports {
		parts[i] = fmt.Sprintf(":%d", p)
	}
	return strings.Join(parts, ", ")
}

func runNetUp(_ *cobra.Command, _ []string) error {
	if !port80.Supported() {
		return errors.New("fwrd net is only supported on Linux and macOS")
	}
	if len(netAliasIPs) == 0 {
		return errors.New("--alias-ip is required (a currently-unused IP on your LAN subnet; repeat once per LAN)")
	}
	// Build one alias per --alias-ip, deriving its interface from the IP's
	// subnet unless --iface pins them all.
	aliases := make([]port80.Alias, 0, len(netAliasIPs))
	for _, ip := range netAliasIPs {
		iface := netIface
		if iface == "" {
			detected, err := port80.DetectIface(ip)
			if err != nil {
				return fmt.Errorf("could not auto-detect the interface (%s): %w", ip, err)
			}
			iface = detected
			logger.Info("auto-detected interface from the alias IP", "iface", iface, "alias", ip)
		}
		aliases = append(aliases, port80.Alias{Iface: iface, AliasIP: ip, Prefix: netPrefix, Mask: netMask})
	}

	st, err := port80.Up(port80.Options{Name: netName, Aliases: aliases, Ports: netPorts(netPort, netHTTPS), ToPort: netToPort})
	if err != nil {
		return fmt.Errorf("net up failed: %w", err)
	}
	for _, a := range st.Aliases {
		logger.Info("port redirect installed",
			"alias", a.AliasIP, "iface", a.Iface, "redirect", fmt.Sprintf("%s → :%d", joinPorts(st.Ports), st.ToPort), "backend", st.Backend)
	}
	// The redirect targets the loopback port, so fwrd must accept off-box
	// traffic: bind 0.0.0.0 and advertise the alias IPs (scoped per subnet).
	var mdnsFlags strings.Builder
	for _, a := range st.Aliases {
		fmt.Fprintf(&mdnsFlags, " --mdns-ip %s", a.AliasIP)
	}
	logger.Info("now start the server",
		"run", fmt.Sprintf("fwrd serve --addr 0.0.0.0:%d --mdns --mdns-name %s%s", st.ToPort, serveMDNSName, mdnsFlags.String()))
	if netHTTPS {
		logger.Info("then reach it from any LAN device", "url", "https://"+serveMDNSName+".local")
		logger.Info("for a warning-free name, trust the local CA on each device", "run", "fwrd serve --tls-mode local-ca")
	} else {
		logger.Info("then reach it from any LAN device", "url", "http://"+serveMDNSName+".local",
			"note", "cleartext only; start serve with --tls=false")
	}
	logger.Info("undo with", "run", "sudo fwrd net down")
	return nil
}

func runNetDown(_ *cobra.Command, _ []string) error {
	st, err := port80.Down(netName)
	if err != nil {
		return fmt.Errorf("net down failed: %w", err)
	}
	logger.Info("port-80 redirect removed", "aliases", len(st.Aliases), "backend", st.Backend)
	return nil
}

func runNetStatus(_ *cobra.Command, _ []string) error {
	st, err := port80.Status(netName)
	if errors.Is(err, port80.ErrNoBinding) {
		// No binding is a normal state, not a failure.
		logger.Info("no active port-80 binding", "hint", "sudo fwrd net up --alias-ip <ip>")
		return nil
	}
	if errors.Is(err, os.ErrPermission) {
		// The state file is root-owned; a non-root read can't see it, so don't
		// misreport an active binding as absent.
		logger.Info("port-80 state is root-owned; re-run with sudo to read it", "run", "sudo fwrd net status")
		return nil
	}
	if err != nil {
		return fmt.Errorf("net status failed: %w", err)
	}
	scheme := "http"
	if slices.Contains(st.Ports, 443) {
		scheme = "https"
	}
	for _, a := range st.Aliases {
		logger.Info("active port redirect",
			"alias", a.AliasIP, "iface", a.Iface, "redirect", fmt.Sprintf("%s → :%d", joinPorts(st.Ports), st.ToPort),
			"backend", st.Backend, "url", scheme+"://"+serveMDNSName+".local")
	}
	return nil
}
