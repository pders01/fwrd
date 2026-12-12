package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func managerStatus(ctx context.Context) (Status, error) {
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "show", "--no-pager", "--property=LoadState,ActiveState,SubState,MainPID,ExecStart", unitName).Output()
	s, parseErr := parseSystemdStatus(string(out))
	if err != nil && s.State != "not installed" {
		return Status{}, fmt.Errorf("query systemd user service: %w", err)
	}
	return s, parseErr
}

func parseSystemdStatus(out string) (Status, error) {
	var load, active, sub string
	s := Status{RestartCommand: "systemctl --user restart " + unitName}
	for line := range strings.SplitSeq(out, "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "LoadState":
			load = value
		case "ActiveState":
			active = value
		case "SubState":
			sub = value
		case "MainPID":
			pid, err := strconv.Atoi(value)
			if err != nil || pid < 0 {
				return Status{}, errors.New("invalid systemd PID")
			}
			s.PID = pid
		case "ExecStart":
			// Extract the path only, never the arguments or credentials.
			if field, ok := strings.CutPrefix(value, "{ path="); ok {
				if path, _, found := strings.Cut(field, " ; argv[]="); found {
					s.Program = path
				}
			}
		}
	}
	if load == "not-found" && s.PID == 0 {
		return Status{State: "not installed"}, nil
	}
	if load == "" || active == "" || sub == "running" && s.PID == 0 {
		return Status{}, errors.New("incomplete systemd status")
	}
	s.State = active
	if active == "active" && sub == "running" {
		s.State = "running"
	}
	return s, nil
}

func runningExecutable(_ context.Context, pid int, _ string) executable {
	// /proc retains the actual open image even after a package upgrade unlinks it.
	path := fmt.Sprintf("/proc/%d/exe", pid)
	image := inspectFile(path)
	image.path, _ = os.Readlink(path)
	return image
}
