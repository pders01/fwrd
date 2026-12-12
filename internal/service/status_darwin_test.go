package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLaunchStatusIgnoresNestedFields(t *testing.T) {
	s, err := parseLaunchStatus("\tstate = running\n\tprogram = /opt/homebrew/bin/fwrd\n\tpid = 1587\n\t\tstate = active\n\t\tpid = 42\n")
	require.NoError(t, err)
	require.Equal(t, "running", s.State)
	require.Equal(t, 1587, s.PID)
	require.Equal(t, "/opt/homebrew/bin/fwrd", s.Program)
	_, err = parseLaunchStatus("\tstate = running\n\t\tpid = 1\n")
	require.Error(t, err)
	stopped, err := parseLaunchStatus("\tstate = not running\n")
	require.NoError(t, err)
	require.Zero(t, stopped.PID)
}

func TestMappedCaskDuringUpgrade(t *testing.T) {
	const program = "/opt/homebrew/bin/fwrd"
	const mapping = "ftxt\x00D0x1000013\x00i123\x00n/example/Caskroom/fwrd/2.0.1+ci.1.upgrading/fwrd\x00\n"
	const other = "ftxt\x00D0x1000013\x00i250\x00n/data/index.bleve/store/root.bolt\x00\n"
	image := parseTextMappings([]byte("p1587\x00\n"+other+mapping), program)
	require.Equal(t, fileID{0x1000013, 123}, image.id)
	require.Equal(t, "2.0.1+ci.1 (from Homebrew path)", mappedVersion(image).version)
	for _, data := range []string{other, mapping + mapping, "ftxt\x00i123\x00n/bin/fwrd\x00\n"} {
		require.Empty(t, parseTextMappings([]byte(data), program))
	}
}
