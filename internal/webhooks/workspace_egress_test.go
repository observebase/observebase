package webhooks

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/egress"
	stored "github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/egress/egresstest"
	"github.com/observebase/observebase/internal/workspace"
)

const passedTheAllowlist = "blocked_address"

func TestAWebhookPassesTheAllowlistOnlyForADomainItsOwnWorkspaceAllows(t *testing.T) {
	e := newEnv(t)
	other := workspace.Workspace{ID: uuid.New()}
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'B')`, other.ID)
	e.d.Exec(t, `INSERT INTO outbound_domains (workspace_id, domain, created_by_name) VALUES ($1, 'hooks.example.com', 'Ada')`, workspace.DefaultID)

	store := stored.New(e.d.DB, stored.Lock{}, e.logger)
	sender := egresstest.NewClient(t, store, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }), "hooks.example.com")
	svc := NewService(Deps{DB: e.d.DB, Activity: e.store, Principals: e.users, Domains: allowlist{}, Sender: sender, Key: testKey, Logger: e.logger})

	inA, inB := workspace.With(t.Context(), workspace.Default()), workspace.With(t.Context(), other)
	for _, ctx := range []struct {
		name string
		ctx  context.Context
	}{{"A", inA}, {"B", inB}} {
		created, err := svc.Create(ctx.ctx, e.admin, Input{Name: "hook " + ctx.name, URL: hookURL, Format: "generic", EventTypes: []string{"run.succeeded"}})
		if err != nil {
			t.Fatalf("create in %s: %v", ctx.name, err)
		}
		got, err := svc.Test(ctx.ctx, uuidOf(t, created.Webhook.ID))
		if err != nil {
			t.Fatalf("test in %s: %v", ctx.name, err)
		}
		want := passedTheAllowlist
		if ctx.name == "B" {
			want = "domain_not_allowed"
		}
		if got.Outcome != "failed" || got.ErrorCode != want {
			t.Errorf("workspace %s delivery = %s %q, want failed %q", ctx.name, got.Outcome, got.ErrorCode, want)
		}
	}
}

type gatedSender struct {
	release chan struct{}
	slow    chan struct{}
	fast    chan struct{}
}

func (g *gatedSender) Send(ctx context.Context, req egress.SendRequest) (egress.SendResult, error) {
	if strings.Contains(req.URL, "/slow") {
		g.slow <- struct{}{}
		select {
		case <-g.release:
		case <-ctx.Done():
		}
		return egress.SendResult{Status: http.StatusNoContent}, nil
	}
	g.fast <- struct{}{}
	return egress.SendResult{Status: http.StatusNoContent}, nil
}

func TestSlowEndpointsOfOneWorkspaceDoNotDelayAnother(t *testing.T) {
	e := newEnv(t)
	other := workspace.Workspace{ID: uuid.New()}
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'B')`, other.ID)
	inA, inB := workspace.With(t.Context(), workspace.Default()), workspace.With(t.Context(), other)
	sender := &gatedSender{release: make(chan struct{}), slow: make(chan struct{}, maxConcurrent), fast: make(chan struct{}, 1)}
	worker := NewWorker(WorkerDeps{DB: e.d.DB, Activity: e.store, Principals: e.users, Sender: sender, Key: testKey, InstanceID: "test", Logger: e.logger, Served: workspace.NewServed(workspace.Default(), other)})

	create := func(ctx context.Context, name, path string) string {
		created, err := e.svc.Create(ctx, e.admin, Input{Name: name, URL: "https://hooks.example.com/" + path, Format: "generic", EventTypes: []string{activity.TypeWebhookUpdated}})
		if err != nil {
			t.Fatal(err)
		}
		return created.Webhook.ID
	}
	for i := range maxConcurrent {
		create(inA, fmt.Sprintf("slow %d", i), fmt.Sprintf("slow%d", i))
	}
	fast := create(inB, "fast", "fast")
	source := create(inA, "source", "source")
	name := "renamed"
	for ctx, id := range map[context.Context]string{inA: source, inB: fast} {
		if _, err := e.svc.Update(ctx, e.admin, uuidOf(t, id), Patch{Name: &name}); err != nil {
			t.Fatal(err)
		}
	}

	passes := make(chan struct{}, 2)
	go func() { worker.pass(inA); passes <- struct{}{} }()
	for range maxConcurrent {
		select {
		case <-sender.slow:
		case <-time.After(10 * time.Second):
			t.Fatal("workspace A never held its delivery slots")
		}
	}
	go func() { worker.pass(inB); passes <- struct{}{} }()
	select {
	case <-sender.fast:
	case <-time.After(5 * time.Second):
		close(sender.release)
		t.Fatal("workspace B waited on the slow endpoints of workspace A")
	}
	close(sender.release)
	<-passes
	<-passes
}
