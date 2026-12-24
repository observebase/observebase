package datasource

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/workspace"
)

func twoWorkspaces(t *testing.T) (context.Context, context.Context) {
	t.Helper()
	in := func() context.Context {
		return WithAccess(workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()}), system)
	}
	return in(), in()
}

func TestTwoWorkspacesNeverShareAnAppDatasource(t *testing.T) {
	t.Parallel()
	a, b := twoWorkspaces(t)
	r, _, _ := newTestRegistry(t)
	inA, inB := fake("loki"), fake("prometheus")
	if err := r.Put(a, Instance{UID: "shared-name", Datasource: inA}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Describe(b, "shared-name"); !errors.Is(err, ErrNotVisible) {
		t.Fatalf("workspace B saw A's datasource: %v", err)
	}
	if len(r.Visible(b)) != 0 || len(r.Health(b)) != 0 || len(r.AdminsOnlyUIDs(b)) != 0 {
		t.Fatal("workspace B listed A's datasource")
	}
	if err := r.Put(b, Instance{UID: "shared-name", Datasource: inB}); err != nil {
		t.Fatal(err)
	}
	gotA, _ := r.Describe(a, "shared-name")
	gotB, _ := r.Describe(b, "shared-name")
	if gotA.Datasource != inA || gotB.Datasource != inB {
		t.Fatal("one uid in two workspaces did not stay two datasources")
	}
	if r.Remove(b, "shared-name"); inA.closed.Load() != 0 {
		t.Fatal("removing B's datasource closed A's")
	}
	if _, err := r.Describe(a, "shared-name"); err != nil {
		t.Fatalf("removing B's datasource removed A's: %v", err)
	}
	if r.Remove(b, "shared-name") {
		t.Fatal("B removed a datasource it no longer holds")
	}
}

func TestAHealthVerdictAndAGenerationBelongToOneWorkspace(t *testing.T) {
	t.Parallel()
	a, b := twoWorkspaces(t)
	r, _, _ := newTestRegistry(t)
	failing, healthy := fake("loki"), fake("loki")
	failing.check = func(context.Context) error { return ErrorfStatus(ErrAuthFailed, 401, "") }
	if err := r.Put(a, Instance{UID: "x", Datasource: failing}); err != nil {
		t.Fatal(err)
	}
	if err := r.Put(b, Instance{UID: "x", Datasource: healthy}); err != nil {
		t.Fatal(err)
	}
	if got := r.Health(a)[0]; got.Healthy {
		t.Fatalf("A's failing datasource reads healthy: %+v", got)
	}
	if got := r.Health(b)[0]; !got.Healthy {
		t.Fatalf("A's failure reached B: %+v", got)
	}
	before := r.Generation(b)
	if err := r.Put(a, Instance{UID: "y", Datasource: fake("loki")}); err != nil {
		t.Fatal(err)
	}
	if r.Generation(b) != before {
		t.Fatal("a put in A moved B's generation")
	}
	if r.Generation(a) <= before {
		t.Fatal("a put in A did not move A's generation")
	}
}

func TestAServerOwnedDatasourceIsOneInstanceInEveryWorkspaceAndNoWorkspaceReplacesIt(t *testing.T) {
	t.Parallel()
	a, b := twoWorkspaces(t)
	file := fake("prometheus")
	r, _, _ := newTestRegistry(t, Instance{UID: "file", Datasource: file})
	for _, ctx := range []context.Context{a, b} {
		if in, err := r.Describe(ctx, "file"); err != nil || in.Datasource != file {
			t.Fatalf("a workspace lost the file datasource: %v", err)
		}
		if err := r.Put(ctx, Instance{UID: "file", Datasource: fake("loki")}); !errors.Is(err, ErrServerOwned) {
			t.Fatalf("got %v", err)
		}
	}
	if err := r.Put(a, Instance{UID: "taken", Datasource: fake("loki")}); err != nil {
		t.Fatal(err)
	}
	if err := r.AddBuiltIn(Instance{UID: "taken", Datasource: fake("loki")}); err == nil {
		t.Fatal("a built-in took a uid a workspace holds")
	}
	if err := r.AddBuiltIn(Instance{UID: "builtin", Datasource: fake("loki")}); err != nil {
		t.Fatal(err)
	}
	if uids := r.AdminsOnlyUIDs(b); len(uids) != 1 || uids[0] != "builtin" {
		t.Fatalf("got %v", uids)
	}
}

func TestCloseClosesTheAppDatasourcesOfEveryWorkspaceOnce(t *testing.T) {
	t.Parallel()
	a, b := twoWorkspaces(t)
	r, _, _ := newTestRegistry(t)
	inA, inB := fake("loki"), fake("loki")
	if err := r.Put(a, Instance{UID: "x", Datasource: inA}); err != nil {
		t.Fatal(err)
	}
	if err := r.Put(b, Instance{UID: "x", Datasource: inB}); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil || inA.closed.Load() != 1 || inB.closed.Load() != 1 {
		t.Fatalf("close: %v, closed %d %d", err, inA.closed.Load(), inB.closed.Load())
	}
}

func TestAPutAndABuiltInRacingForOneUidNeverBothWin(t *testing.T) {
	t.Parallel()
	a, _ := twoWorkspaces(t)
	for range 200 {
		r, _, _ := newTestRegistry(t)
		var putErr, addErr error
		var racing sync.WaitGroup
		racing.Go(func() { putErr = r.Put(a, Instance{UID: "x", Datasource: fake("loki")}) })
		racing.Go(func() { addErr = r.AddBuiltIn(Instance{UID: "x", Datasource: fake("loki")}) })
		racing.Wait()
		if putErr == nil && addErr == nil {
			t.Fatal("a workspace and the server both took the uid")
		}
	}
}

func TestAWorkspaceFileDatasourceBelongsToOneWorkspaceAndRefusesTheApp(t *testing.T) {
	t.Parallel()
	a, b := twoWorkspaces(t)
	r, _, _ := newTestRegistry(t, Instance{UID: "everywhere", Datasource: fake("loki")})
	own := fake("prometheus")
	if err := r.AddWorkspaceFile(a, Instance{UID: "acme-prom", Name: "Acme", Datasource: own, Audience: AudienceAdmins}); err != nil {
		t.Fatal(err)
	}
	in, err := r.Describe(a, "acme-prom")
	if err != nil || in.Source != SourceFile || in.Datasource != own {
		t.Fatalf("A reads %+v, %v", in, err)
	}
	if _, err := r.Describe(b, "acme-prom"); !errors.Is(err, ErrNotVisible) {
		t.Fatalf("B saw A's file datasource: %v", err)
	}
	if len(r.Visible(b)) != 1 || len(r.Visible(a)) != 2 {
		t.Fatalf("visible: A %d, B %d", len(r.Visible(a)), len(r.Visible(b)))
	}
	if err := r.Put(a, Instance{UID: "acme-prom", Datasource: fake("loki")}); !errors.Is(err, ErrServerOwned) {
		t.Fatalf("an app datasource replaced a file one: %v", err)
	}
	if r.Remove(a, "acme-prom") {
		t.Fatal("a file datasource was removed like an app one")
	}
	if err := r.Put(b, Instance{UID: "acme-prom", Datasource: fake("loki")}); err != nil {
		t.Fatalf("B could not use a uid only A's file holds: %v", err)
	}
	for _, uid := range []string{"acme-prom", "everywhere"} {
		if err := r.AddWorkspaceFile(a, Instance{UID: uid, Datasource: fake("loki")}); err == nil {
			t.Errorf("a second %q was accepted", uid)
		}
	}
	if err := r.AddBuiltIn(Instance{UID: "acme-prom", Datasource: fake("loki")}); err == nil {
		t.Fatal("a built-in took a uid a workspace file holds")
	}
}
