package tctest

import "testing"

func TestOnlyTheQuickCheckSkipsASlowTest(t *testing.T) {
	for value, want := range map[string]bool{"1": true, "": false} {
		t.Setenv(quickCheck, value)
		skipped := false
		t.Run("slow test", func(t *testing.T) {
			defer func() { skipped = t.Skipped() }()
			LeaveToTheFullRun(t)
		})
		if skipped != want {
			t.Errorf("with %s=%q the test was skipped: %v, want %v", quickCheck, value, skipped, want)
		}
	}
}
