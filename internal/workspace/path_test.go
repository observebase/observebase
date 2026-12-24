package workspace_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/workspace"
)

func TestANamedContextKeepsThePathsWorkspaceWhenTheWorkspaceIsReplaced(t *testing.T) {
	t.Parallel()
	if _, ok := workspace.Named(t.Context()); ok {
		t.Error("a bare context is named")
	}
	named := workspace.Name{Slug: "payments", Workspace: workspace.Workspace{ID: uuid.New()}}
	ctx := workspace.WithNamed(t.Context(), named)
	if got, ok := workspace.From(ctx); !ok || got != named.Workspace {
		t.Errorf("From = %v %v, want %v", got, ok, named.Workspace)
	}
	ctx = workspace.With(ctx, workspace.Default())
	if got, ok := workspace.Named(ctx); !ok || got != named {
		t.Errorf("Named = %v %v, want %v", got, ok, named)
	}
	if named.Base() != "/w/payments" {
		t.Errorf("Base = %q", named.Base())
	}
}

func TestNowhereIsAWorkspaceNoRowHas(t *testing.T) {
	t.Parallel()
	got, ok := workspace.From(workspace.With(t.Context(), workspace.Nowhere()))
	if !ok || got != workspace.Nowhere() {
		t.Errorf("From(Nowhere) = %v %v", got, ok)
	}
	if workspace.Nowhere() == workspace.Default() {
		t.Error("Nowhere is the first workspace")
	}
}

func TestACredentialIsSearchedForOnlyInTheWorkspaceItsPathNames(t *testing.T) {
	t.Parallel()
	a, b := workspace.Workspace{ID: uuid.New()}, workspace.Workspace{ID: uuid.New()}
	served := workspace.NewServed()
	served.Serve(a, "a")
	served.Serve(b, "b")
	ctx := context.Background()
	if got := served.ToSearch(ctx); len(got) != 2 || !slices.Contains(got, a) || !slices.Contains(got, b) {
		t.Errorf("an unnamed request searches %v, want every served workspace", got)
	}
	if got := served.ToSearch(workspace.WithNamed(ctx, workspace.Name{Slug: "b", Workspace: b})); !slices.Equal(got, []workspace.Workspace{b}) {
		t.Errorf("a request naming b searches %v", got)
	}
	if got := served.ToSearch(workspace.WithNamed(ctx, workspace.Name{Slug: "x", Workspace: workspace.Nowhere()})); got != nil {
		t.Errorf("a request naming an unknown slug searches %v", got)
	}
}

func TestABasePathIsOnlyForAServedWorkspaceWithASlug(t *testing.T) {
	t.Parallel()
	payments, unnamed := workspace.Workspace{ID: uuid.New()}, workspace.Workspace{ID: uuid.New()}
	served := workspace.NewServed(unnamed)
	served.Serve(payments, "payments")
	var none *workspace.Served
	for name, c := range map[string]struct {
		served *workspace.Served
		ctx    context.Context
		want   string
	}{
		"served":           {served, workspace.With(t.Context(), payments), "/w/payments"},
		"without a slug":   {served, workspace.With(t.Context(), unnamed), ""},
		"not served":       {served, workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()}), ""},
		"no workspace":     {served, t.Context(), ""},
		"no set of served": {none, workspace.With(t.Context(), payments), ""},
	} {
		if got := c.served.BasePath(c.ctx); got != c.want {
			t.Errorf("%s: BasePath = %q, want %q", name, got, c.want)
		}
	}
}
