package workspacepath_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/workspacepath"
)

func TestASlugIsLowercaseLettersDigitsAndSingleHyphens(t *testing.T) {
	t.Parallel()
	for slug, want := range map[string]bool{
		"default": true, "team-2": true, "a": true, strings.Repeat("a", 63): true,
		"": false, "Team": false, "-a": false, "a-": false, "a--b": false, "a_b": false, "a:b": false, "a/b": false, strings.Repeat("a", 64): false,
	} {
		if got := workspacepath.ValidSlug(slug); got != want {
			t.Errorf("ValidSlug(%q) = %v, want %v", slug, got, want)
		}
	}
}

func TestAPathNamesAWorkspaceOnlyWithAValidSlugAfterTheWorkspacePrefix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		path, slug, rest string
		ok               bool
	}{
		{"/w/payments/api/v1/dashboards", "payments", "/api/v1/dashboards", true},
		{"/w/payments/", "payments", "/", true},
		{"/w/payments", "payments", "/", true},
		{"/w/a-1/d/x%2Fy", "a-1", "/d/x%2Fy", true},
		{"/api/v1/dashboards", "", "", false},
		{"/w/", "", "", false},
		{"/w//api", "", "", false},
		{"/w/Payments/api", "", "", false},
		{"/w/%70ayments/api", "", "", false},
		{"/w/-a/api", "", "", false},
		{"/wx/a/api", "", "", false},
	}
	for _, tc := range cases {
		slug, rest, ok := workspacepath.Parse(tc.path)
		if slug != tc.slug || rest != tc.rest || ok != tc.ok {
			t.Errorf("ParsePath(%q) = %q %q %v, want %q %q %v", tc.path, slug, rest, ok, tc.slug, tc.rest, tc.ok)
		}
	}
}

func TestABaseIsThePathItsSlugParsesFrom(t *testing.T) {
	t.Parallel()
	base := workspacepath.Base("payments")
	if slug, rest, ok := workspacepath.Parse(base + "/d/x"); base != "/w/payments" || slug != "payments" || rest != "/d/x" || !ok {
		t.Errorf("Base = %q, Parse = %q %q %v", base, slug, rest, ok)
	}
}
