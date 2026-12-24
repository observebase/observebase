//go:build !linux

package cli

import (
	"os"
	"testing"
)

func terminalOutput(t *testing.T, _ uint16) (*os.File, func() string) {
	t.Helper()
	t.Skip("the terminal tests open a Linux pseudo-terminal")
	return nil, nil
}
