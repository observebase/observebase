package docsite

import "testing"

func TestPageKeepsTheAnchor(t *testing.T) {
	t.Parallel()
	if got, want := Page("use/cli#sign-in"), URL+"/use/cli#sign-in"; got != want {
		t.Errorf("Page = %q, want %q", got, want)
	}
}
