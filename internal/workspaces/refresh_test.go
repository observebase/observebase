package workspaces

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

type admits struct {
	mu    sync.Mutex
	calls []string
	fail  map[string]int
}

func (a *admits) admit(_ context.Context, _ workspace.Workspace, slug string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls = append(a.calls, slug)
	if a.fail[slug] > 0 {
		a.fail[slug]--
		return errors.New("provisioning files unreadable")
	}
	return nil
}

func slugsOf(set *workspace.Served) []string {
	var out []string
	for _, w := range set.All() {
		out = append(out, set.Slug(w))
	}
	slices.Sort(out)
	return out
}

func TestRefreshingServesActiveWorkspacesOnceAdmittedAndPrunesSuspendedOnes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	logs, sets := e.logs, e.sets
	served, kept := sets.Served, sets.Kept
	a := &admits{fail: map[string]int{"broken": 1}}
	e.svc.AdmitWith(a.admit)
	set := func(slug, state string) {
		e.d.Exec(t, `UPDATE workspaces SET state = $2 WHERE slug = $1`, slug, state)
	}
	for _, slug := range []string{"payments", "broken", "paused"} {
		dbtest.AddWorkspace(t, e.d, slug)
	}
	set("paused", "suspended")

	e.svc.Refresh(t.Context())
	if got, want := slugsOf(served), []string{"default", "payments"}; !slices.Equal(got, want) {
		t.Errorf("served %v, want %v: a workspace whose admit failed is not served", got, want)
	}
	if got, want := slugsOf(kept), []string{"broken", "default", "paused", "payments"}; !slices.Equal(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
	logs.AssertSafeFailure(t, logs.Find(t, "workspace not admitted"), "workspace_admit_failed")

	e.svc.Refresh(t.Context())
	if got, want := slugsOf(served), []string{"broken", "default", "payments"}; !slices.Equal(got, want) {
		t.Errorf("served %v after a retry, want %v", got, want)
	}
	if got, want := sorted(a.calls), []string{"broken", "broken", "payments"}; !slices.Equal(got, want) {
		t.Errorf("admitted %v, want each workspace once and the failed one again", got)
	}

	set("payments", "deleting")
	set("paused", "active")
	set("broken", "suspended")
	e.svc.Refresh(t.Context())
	if got, want := slugsOf(served), []string{"default", "paused"}; !slices.Equal(got, want) {
		t.Errorf("served %v, want %v", got, want)
	}
	if got, want := slugsOf(kept), []string{"broken", "default", "paused"}; !slices.Equal(got, want) {
		t.Errorf("kept %v, want %v: a deleting workspace is left to the purge", got, want)
	}
	if got, want := slugsOf(sets.Known), []string{"broken", "default", "paused", "payments"}; !slices.Equal(got, want) {
		t.Errorf("known %v, want %v: a deleting workspace still owns its folder", got, want)
	}
}

func TestOtherSlugsNamesEveryKnownWorkspaceButTheFirst(t *testing.T) {
	t.Parallel()
	sets := bootSets()
	if got := sets.OtherSlugs(); len(got) != 0 {
		t.Errorf("with the first workspace alone = %v", got)
	}
	for _, slug := range []string{"payments", "search"} {
		sets.Known.Serve(workspace.Workspace{ID: uuid.New()}, slug)
	}
	if got := sorted(sets.OtherSlugs()); !slices.Equal(got, []string{"payments", "search"}) {
		t.Errorf("other slugs = %v", got)
	}
}

func bootSets() Sets {
	sets := NewSets()
	for _, set := range []*workspace.Served{sets.Served, sets.Kept, sets.Known} {
		set.Serve(workspace.Default(), "default")
	}
	return sets
}

func sorted(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}
