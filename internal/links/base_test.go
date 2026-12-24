package links

import (
	"context"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/workspace"
)

func TestABaseAddsTheWorkspacePathOnlyInMultiMode(t *testing.T) {
	t.Parallel()
	public, err := url.Parse("https://observebase.example.com/base/")
	if err != nil {
		t.Fatal(err)
	}
	internal, err := url.Parse("http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	payments, unserved := workspace.Workspace{ID: uuid.New()}, workspace.Workspace{ID: uuid.New()}
	served := workspace.NewServed()
	served.Serve(payments, "payments")
	inPayments := workspace.With(context.Background(), payments)
	var unset *workspace.Served
	multi, single := NewBase(public, served, true), NewBase(public, served, false)
	cases := []struct {
		name, got, want string
	}{
		{"multi", Dashboard(multi.For(inPayments), "d1", "CPU"), "https://observebase.example.com/base/w/payments/d/d1/cpu"},
		{"multi relative", Observation(multi.Path(inPayments), "o1"), "/w/payments/o/o1"},
		{"multi under another root", multi.Under(inPayments, internal).JoinPath("mcp").String(), "http://127.0.0.1:8080/w/payments/mcp"},
		{"single", Dashboard(single.For(inPayments), "d1", "CPU"), "https://observebase.example.com/base/d/d1/cpu"},
		{"single relative", Observation(single.Path(inPayments), "o1"), "/o/o1"},
		{"no workspace", Public(multi.For(context.Background()), "tok"), "https://observebase.example.com/base/p/tok"},
		{"unserved workspace", RCA(multi.For(workspace.With(context.Background(), unserved)), "tok"), "https://observebase.example.com/base/rca/tok"},
		{"zero base", Chat(Base{}.For(inPayments), "r1"), "/c/r1"},
		{"no served list", Chat(NewBase(public, nil, true).Path(inPayments), "r1"), "/c/r1"},
		{"no served set configured", Chat(NewBase(public, unset, true).Path(inPayments), "r1"), "/c/r1"},
		{"no root", Chat(multi.Under(inPayments, nil), "r1"), "/c/r1"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, c.got, c.want)
		}
	}
}
