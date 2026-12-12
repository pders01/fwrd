//go:build darwin || linux

package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUpgradeAtStableLaunchPath(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "fwrd")
	require.NoError(t, os.WriteFile(program, []byte("original"), 0o600))
	running := inspectFile(program)
	require.Equal(t, Current, compare(inspectFile(program).id, running.id))

	// A new release may have identical size and the same configured path.
	replacement := filepath.Join(dir, "replacement")
	require.NoError(t, os.WriteFile(replacement, []byte("upgraded"), 0o600))
	require.NoError(t, os.Rename(replacement, program))
	require.Equal(t, RestartNeeded, compare(inspectFile(program).id, running.id))
	require.Equal(t, Unknown, compare(inspectFile(replacement).id, running.id))
	require.Equal(t, Unknown, compare(running.id, fileID{}))
	require.Equal(t, RestartNeeded, compare(running.id, fileID{running.id.device + 1, running.id.inode}))
}

func TestReleaseVersion(t *testing.T) {
	for flags, want := range map[string]string{
		"-s -w -X main.Version=2.1.0": "2.1.0",
		"-X=main.Version=2.0.1+ci.1":  "2.0.1+ci.1",
		"-X other.Version=1.2.3":      "",
		"-s -w":                       "",
	} {
		require.Equal(t, want, releaseVersion(flags))
	}
}
