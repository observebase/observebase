package services_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/services"
)

func TestAChangeMatchesTheServicesWhoseLinksHoldItsPaths(t *testing.T) {
	t.Parallel()
	w := newAPI(t)
	for name, url := range map[string]string{
		"checkout": "https://git.example.com/acme/shop/tree/main/services/checkout",
		"web":      "https://git.example.com/acme/shop/tree/main/services/web",
		"other":    "https://git.example.com/acme/other",
	} {
		w.do("editor", http.MethodPost, "", `{"name":"`+name+`","links":[{"title":"Code","url":"`+url+`"}]}`, http.StatusCreated)
	}
	found, err := w.directory.OfCode(t.Context(), "git@git.example.com:Acme/shop.git", []string{"services/checkout/pool.go", "README.md"})
	if err != nil || found.Truncated || len(found.Matches) != 1 {
		t.Fatalf("found = %+v, %v", found, err)
	}
	want(t, "service", found.Matches[0].Service.Name, "checkout")
	want(t, "paths", found.Matches[0].Paths, []string{"services/checkout/pool.go"})
	for _, same := range []struct{ link, repository string }{
		{"https://git.example.com:8443/acme/billing", "https://git.example.com:8443/acme/billing"},
		{"https://git.example.com/acme/My%20Shop", "https://git.example.com/acme/My%20Shop.git"},
	} {
		w.do("editor", http.MethodPost, "", `{"name":"`+same.link[len(same.link)-4:]+`","links":[{"title":"Code","url":"`+same.link+`"}]}`, http.StatusCreated)
		if found, err := w.directory.OfCode(t.Context(), same.repository, []string{"a.go"}); err != nil || len(found.Matches) != 1 {
			t.Errorf("%s = %+v, %v", same.repository, found, err)
		}
	}
	want(t, "unmatched", found.Unmatched, []string{"README.md"})

	for name, in := range map[string]struct {
		repository string
		paths      []string
	}{"no repository": {"shop", []string{"a.go"}}, "no path": {"https://git.example.com/acme/shop", nil}} {
		var bad *services.InvalidError
		if _, err := w.directory.OfCode(t.Context(), in.repository, in.paths); !errors.As(err, &bad) {
			t.Errorf("%s = %v", name, err)
		}
	}
	w.db.Close()
	if _, err := w.directory.OfCode(t.Context(), "https://git.example.com/acme/shop", []string{"a.go"}); err == nil {
		t.Error("a change was checked without a database")
	}
}
