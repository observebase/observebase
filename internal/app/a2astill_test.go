package app

import (
	"context"
	"testing"

	"github.com/observebase/observebase/internal/a2a/inbound"
	"github.com/observebase/observebase/internal/auth"
)

type switchedCallers struct {
	inbound.Callers
	takes map[string]bool
}

func (s switchedCallers) TakesTasks(_ context.Context, id string) (bool, error) {
	return s.takes[id], nil
}

func TestOnlyAServiceAccountWithTheSwitchStillTakesTasks(t *testing.T) {
	still := stillTakesTasks(switchedCallers{takes: map[string]bool{"on": true}})
	for _, c := range []struct {
		name string
		ctx  context.Context
		want bool
	}{
		{"switch on", auth.WithPrincipal(t.Context(), auth.Principal{Kind: auth.KindServiceAccount, ID: "on"}), true},
		{"switch off", auth.WithPrincipal(t.Context(), auth.Principal{Kind: auth.KindServiceAccount, ID: "off"}), false},
		{"signed in user", auth.WithPrincipal(t.Context(), auth.Principal{Kind: auth.KindUser, ID: "ada"}), true},
		{"no caller", t.Context(), false},
	} {
		got, err := still(c.ctx)
		if err != nil || got != c.want {
			t.Errorf("%s: %v, %v, want %v", c.name, got, err, c.want)
		}
	}
}
