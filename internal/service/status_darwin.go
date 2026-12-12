package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

func managerStatus(ctx context.Context) (Status, error) {
	target := launchTarget(os.Getuid())
	out, err := exec.CommandContext(ctx, "launchctl", "print", target).CombinedOutput()
	if err != nil {
		if !launchctlJobMissing(out) {
			return Status{}, fmt.Errorf("query launchd: %w", err)
		}
		path, pathErr := plistPath()
		if pathErr != nil {
			return Status{}, pathErr
		}
		if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
			return Status{State: "not installed"}, nil
		} else if statErr != nil {
			return Status{}, statErr
		}
		return Status{State: "not loaded"}, nil
	}
	s, err := parseLaunchStatus(string(out))
	s.RestartCommand = "launchctl kill SIGTERM " + target
	return s, err
}

func parseLaunchStatus(out string) (Status, error) {
	var s Status
	for line := range strings.SplitSeq(out, "\n") {
		// launchctl includes nested domains with their own state and PID.
		key, value, ok := strings.Cut(line, " = ")
		if !ok {
			continue
		}
		switch key {
		case "\tstate":
			s.State = value
		case "\tprogram":
			s.Program = value
		case "\tpid":
			pid, err := strconv.Atoi(value)
			if err != nil || pid <= 0 {
				return Status{}, errors.New("invalid launchd PID")
			}
			s.PID = pid
		}
	}
	if s.State == "" || (s.State == "running" && s.PID == 0) {
		return Status{}, errors.New("incomplete launchd status")
	}
	return s, nil
}

func runningExecutable(ctx context.Context, pid int, program string) executable {
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p", strconv.Itoa(pid), "-d", "txt", "-F0Din").Output()
	if err != nil {
		return executable{}
	}
	image := parseTextMappings(out, program)
	if image.id.inode == 0 {
		return executable{}
	}
	return mappedVersion(image)
}

// Homebrew may have already unlinked the old executable. In that case the
// mapped Caskroom path can still identify the package; label it as such.
var caskVersion = regexp.MustCompile(`/Caskroom/fwrd/([0-9]+\.[0-9]+\.[0-9]+(?:[-+][a-zA-Z0-9.+-]+)?)/fwrd$`)

func mappedVersion(image executable) executable {
	if disk := inspectFile(image.path); disk.id == image.id {
		image.version = disk.version
	} else if pkg := caskVersion.FindStringSubmatch(strings.TrimSuffix(filepath.Dir(image.path), ".upgrading") + "/" + filepath.Base(image.path)); pkg != nil {
		image.version = pkg[1] + " (from Homebrew path)"
	}
	return image
}

// lsof also lists mapped libraries and Bleve segments as txt. Require one
// unambiguous executable name and use its mapped device and inode, not stat(path).
func parseTextMappings(out []byte, program string) executable {
	var result executable
	for _, record := range bytes.Split(out, []byte{0, '\n'}) {
		var name, dev, ino string
		for _, field := range bytes.Split(record, []byte{0}) {
			if len(field) < 2 {
				continue
			}
			switch field[0] {
			case 'D':
				dev = string(field[1:])
			case 'i':
				ino = string(field[1:])
			case 'n':
				name = string(field[1:])
			}
		}
		if !filepath.IsAbs(name) || filepath.Base(name) != filepath.Base(program) {
			continue
		}
		device, dErr := strconv.ParseUint(dev, 0, 64)
		inode, iErr := strconv.ParseUint(ino, 10, 64)
		if dErr != nil || iErr != nil || inode == 0 || result.path != "" {
			return executable{}
		}
		result = executable{id: fileID{device, inode}, path: name}
	}
	return result
}
