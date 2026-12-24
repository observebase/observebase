package tools

import (
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestTellingRequesterAddsTheUserWhoAskedToBeTold(t *testing.T) {
	user := auth.Principal{Kind: auth.KindUser, ID: "u1"}
	cases := []struct {
		name      string
		told      []string
		asked     bool
		principal auth.Principal
		want      []string
	}{
		{"asked", []string{}, true, user, []string{"u1"}},
		{"not asked", []string{}, false, user, []string{}},
		{"already told", []string{"u1"}, true, user, []string{"u1"}},
		{"kept beside others", []string{"u2"}, true, user, []string{"u2", "u1"}},
		{"a service account has no inbox", []string{}, true, auth.Principal{Kind: auth.KindServiceAccount, ID: "s1"}, []string{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := tellingRequester(c.told, c.asked, c.principal); !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}
