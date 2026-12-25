package apptest

import (
	"math/rand/v2"
	"net"
	"strconv"
	"testing"
)

func FreeAddr(t *testing.T) string {
	t.Helper()
	for range 100 {
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(20000+rand.IntN(10000))) //nolint:gosec // a port needs no secrecy
		if l, err := net.Listen("tcp", addr); err == nil {
			_ = l.Close()
			return addr
		}
	}
	t.Fatal("no free port below the ones that the system hands out")
	return ""
}
