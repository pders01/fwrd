package main

import (
	"testing"

	"github.com/pders01/fwrd/internal/service"
	"github.com/stretchr/testify/require"
)

func TestServiceStatusOutput(t *testing.T) {
	s := service.Status{State: "running", PID: 1587, Program: "/opt/bin/fwrd", RunningPath: "/old/\x1b[31mfwrd\n", InstalledVersion: "2.1.0", RunningVersion: "2.0.1", RestartCommand: "restart-command", Comparison: service.RestartNeeded}
	got := formatServiceStatus(&s)
	require.Contains(t, got, "Installed version: 2.1.0")
	require.Contains(t, got, "Running version: 2.0.1")
	require.Contains(t, got, "Restart needed: yes")
	require.Contains(t, got, "restart-command")
	require.NotContains(t, got, "\x1b")
	s.Comparison = service.Unknown
	s.RunningVersion = ""
	got = formatServiceStatus(&s)
	require.Contains(t, got, "Running version: unknown")
	require.Contains(t, got, "Restart needed: unknown")
	require.NotContains(t, got, "restart-command")
	s.Comparison = service.Current
	s.RunningVersion = s.InstalledVersion
	require.Contains(t, formatServiceStatus(&s), "Restart needed: no")
	require.Equal(t, "Service: not installed\n", formatServiceStatus(&service.Status{State: "not installed"}))
}
