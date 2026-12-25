package services

import (
	"errors"
	"slices"
	"testing"
)

func TestARepositoryIsReadFromEveryUsualAddress(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]string{
		"https://github.com/Acme/Shop":                       "github.com/acme/shop",
		"https://github.com/acme/shop.git":                   "github.com/acme/shop",
		"https://grace@github.com/acme/shop/":                "github.com/acme/shop",
		"git@github.com:acme/shop.git":                       "github.com/acme/shop",
		"ssh://git@git.example.com:2222/acme/shop.git":       "git.example.com/acme/shop",
		"https://gitlab.example.com/acme/platform/shop/":     "gitlab.example.com/acme/platform/shop",
		"https://github.com/acme/shop/tree/main/web":         "github.com/acme/shop",
		"https://gitlab.example.com/a/shop/-/blob/main/x.go": "gitlab.example.com/a/shop",
		"https://git.example.com:8443/acme/shop":             "git.example.com/acme/shop",
		"https://github.com":                                 "",
		"shop":                                               "",
		"":                                                   "",
	} {
		if got, ok := repositoryOf(address); got != want || ok != (want != "") {
			t.Errorf("%q = %q, want %q", address, got, want)
		}
	}
}

func TestALinkHoldsOnlyThePathsBelowIt(t *testing.T) {
	t.Parallel()
	const repo = "github.com/acme/shop"
	for _, tc := range []struct {
		link, changed string
		want          bool
	}{
		{"https://github.com/Acme/shop", "services/web/main.go", true},
		{"https://github.com/acme/shop.git", "services/web/main.go", true},
		{"https://github.com/acme/shop/tree/main", "services/web/main.go", true},
		{"https://github.com/acme/shop/tree/main/services/web", "services/web/main.go", true},
		{"https://github.com/acme/shop/tree/main/services/web/", "services/web/main.go", true},
		{"https://github.com/acme/shop/-/tree/main/services/web", "services/web/main.go", true},
		{"https://github.com/acme/shop/src/branch/main/services/web", "services/web/main.go", true},
		{"https://github.com/acme/shop/src/main/services/web", "services/web/main.go", true},
		{"https://github.com/acme/shop/src/commit/4b0e6d9/services/web", "services/web/main.go", true},
		{"https://github.com/acme/shop/src/tag/v1.2/services/web", "docs/web.md", false},
		{"https://github.com/acme/shop/tree/main/services/web", "services", true},
		{"https://github.com/acme/shop/tree/main/services/web", "service", false},
		{"https://github.com:8443/acme/shop/tree/main/services/web", "services/web/main.go", true},
		{"https://github.com/acme/shop/blob/main/docs/web.md", "docs/web.md", true},
		{"https://github.com/acme/shop/blob/main/docs/web.md", "services/web/main.go", false},
		{"https://github.com/acme/shop/tree/main/services/web", "services/website/main.go", false},
		{"https://github.com/acme/shop/issues", "services/web/main.go", false},
		{"https://github.com/acme/shop-old", "services/web/main.go", false},
		{"https://github.com/acme", "services/web/main.go", false},
		{"https://example.com/?next=github.com/acme/shop", "services/web/main.go", false},
	} {
		if got := (Link{URL: tc.link}).holds(repo, tc.changed); got != tc.want {
			t.Errorf("%s holds %s = %v", tc.link, tc.changed, got)
		}
	}
}

func TestChangedPathsAreCleanedAndBounded(t *testing.T) {
	t.Parallel()
	got, err := changedPaths([]string{"./b/../a.go", "/a.go", "b"})
	if err != nil || !slices.Equal(got, []string{"a.go", "b"}) {
		t.Errorf("paths = %v, %v", got, err)
	}
	for name, paths := range map[string][]string{"none": nil, "too many": make([]string, MaxChangedPaths+1), "the root": {"/"}} {
		var bad *InvalidError
		if _, err := changedPaths(paths); !errors.As(err, &bad) {
			t.Errorf("%s = %v", name, err)
		}
	}
}
