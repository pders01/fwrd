package service

import (
	"github.com/stretchr/testify/require"
	"os"
	"testing"
)

func TestSystemdStatus(t *testing.T) {
	s, err := parseSystemdStatus("MainPID=223\nExecStart={ path=/srv/user files/fwrd ; argv[]=/srv/user files/fwrd serve --db secret ; ignore_errors=no ; }\nLoadState=loaded\nActiveState=active\nSubState=running\n")
	require.NoError(t, err)
	require.Equal(t, "running", s.State)
	require.Equal(t, 223, s.PID)
	require.Equal(t, "/srv/user files/fwrd", s.Program)
	missing, err := parseSystemdStatus("LoadState=not-found\nActiveState=inactive\nMainPID=0\n")
	require.NoError(t, err)
	require.Equal(t, "not installed", missing.State)
	failed, err := parseSystemdStatus("LoadState=loaded\nActiveState=failed\nMainPID=0\n")
	require.NoError(t, err)
	require.Equal(t, "failed", failed.State)
	_, err = parseSystemdStatus("LoadState=loaded\nActiveState=active\nSubState=running\nMainPID=0\n")
	require.Error(t, err)
}

func TestProcMappedImage(t *testing.T) {
	program, err := os.Executable()
	require.NoError(t, err)
	running := runningExecutable(t.Context(), os.Getpid(), program)
	require.Equal(t, Current, compare(inspectFile(program).id, running.id))
}
