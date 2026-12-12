package service

// Status describes the per-user service, not an arbitrary foreground serve
// process. Program is the service manager's launch path, which may be a symlink.
type Status struct {
	State            string
	PID              int
	Program          string
	InstalledVersion string
	RunningVersion   string
	RunningPath      string
	Comparison       Comparison
	RestartCommand   string
}

// Comparison uses executable identity, not version string ordering.
type Comparison int

const (
	Unknown Comparison = iota
	Current
	RestartNeeded
)
