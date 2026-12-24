package grantmode

import (
	"context"
	"testing"
)

func TestOnlyProposeParsesAsProposeAndEverythingElseIsDirect(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]Mode{"propose": Propose, "direct": Direct, "": Direct, "Propose": Direct, "other": Direct} {
		if got := Parse(raw); got != want {
			t.Errorf("Parse(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestAContextCarriesItsModeAndDefaultsToDirect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, c := range map[string]struct {
		ctx  context.Context
		want Mode
	}{"unset": {ctx, Direct}, "empty": {With(ctx, ""), Direct}, "propose": {With(ctx, Propose), Propose}, "direct": {With(ctx, Direct), Direct}} {
		if got := From(c.ctx); got != c.want {
			t.Errorf("%s: From = %q, want %q", name, got, c.want)
		}
	}
}
