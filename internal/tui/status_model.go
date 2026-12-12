package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/pders01/fwrd/internal/terminaltext"
)

type statusModel struct {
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
func (a *statusModel) setStatus(text string, d time.Duration) {
	a.setStatusWithKind(text, StatusInfo, d)
}

// setStatusWithKind shows a transient status message for the given duration and kind.
func (a *statusModel) setStatusWithKind(text string, kind StatusKind, d time.Duration) {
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
func (a *statusModel) startSpinner(label string) tea.Cmd {
	return a.startSpinnerWithKind(label, StatusInfo)
}

// stopSpinner deactivates the status spinner.
func (a *statusModel) stopSpinner() {
	a.spinnerActive = false
	a.spinnerLabel = ""
}

// startSpinnerWithKind starts spinner with a severity kind.
func (a *statusModel) startSpinnerWithKind(label string, kind StatusKind) tea.Cmd {
	a.spinnerActive = true
	a.spinnerLabel = label
	a.spinnerKind = kind
	return a.statusSpinner.Tick
}

// statusStyle returns a style for a given status kind.
func (a *statusModel) statusStyle(kind StatusKind) lipgloss.Style {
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
