package tctest

import (
	"os"
	"testing"
)

const quickCheck = "OBSERVEBASE_TEST_QUICK"

func LeaveToTheFullRun(t testing.TB) {
	t.Helper()
	if os.Getenv(quickCheck) != "" {
		t.Skip("too slow for the quick check; every full run includes it")
	}
}
