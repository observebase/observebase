package auth

import (
	"context"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/ratelimit"
	"github.com/observebase/observebase/internal/workspace"
)

func TestTheSignInLimitsCountTheInstallNotAWorkspace(t *testing.T) {
	t.Parallel()
	s, err := New(Config{PublicURL: &url.URL{Scheme: "https", Host: "observebase.test"}, IssuerURL: "https://idp.test"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	inDefault := workspace.With(context.Background(), workspace.Default())
	elsewhere := []context.Context{
		workspace.With(context.Background(), workspace.Workspace{ID: uuid.New()}),
		workspace.With(context.Background(), workspace.Nowhere()),
		context.Background(),
	}
	for name, limit := range map[string]*ratelimit.Window{"login": s.loginLimit, "key miss": s.keyMissLimit, "cli token": s.cliTokenLimit} {
		for range limit.Limit() {
			limit.Allow(inDefault, "192.0.2.1")
		}
		for _, ctx := range elsewhere {
			if !limit.Spent(ctx, "192.0.2.1") {
				t.Errorf("the %s limit spent in the first workspace is not spent elsewhere", name)
			}
		}
	}
}

func TestTheSignInLimitsFollowTheServersShareAsServersComeAndGo(t *testing.T) {
	t.Parallel()
	servers := 2
	share := func(total int) int { return (total + servers - 1) / servers }
	s, err := New(Config{PublicURL: &url.URL{Scheme: "https", Host: "observebase.test"}, IssuerURL: "https://idp.test", Share: share}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := workspace.With(context.Background(), workspace.Default())
	for name, limit := range map[string]*ratelimit.Window{"login": s.loginLimit, "key miss": s.keyMissLimit, "cli token": s.cliTokenLimit} {
		servers = 2
		for range 15 {
			if !limit.Allow(ctx, "192.0.2.1") {
				t.Fatalf("the %s limit refused an address inside this server's half of 30", name)
			}
		}
		if limit.Allow(ctx, "192.0.2.1") {
			t.Errorf("the %s limit let an address past this server's half of 30", name)
		}
		servers = 1
		if !limit.Allow(ctx, "192.0.2.1") {
			t.Errorf("the %s limit did not grow back once the other server left", name)
		}
		servers = 3
		if !limit.Spent(ctx, "192.0.2.1") {
			t.Errorf("the %s limit did not shrink when servers joined", name)
		}
	}
}
