package transcript

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
)

func (e *changesEnv) since(t *testing.T, r Reading, from activity.Position, since time.Time, budget int) Summary {
	t.Helper()
	b := &Builder{Log: e.store, Access: folders.NewAccess(e.d.DB)}
	s, err := b.Since(t.Context(), r, from, since, budget)
	if err != nil {
		t.Fatalf("since: %v", err)
	}
	return s
}

func TestChangesSinceATimeReadWhatTheRequesterAndTheAgentMayRead(t *testing.T) {
	e := newChangesEnv(t)
	e.changed(t, e.dashboard(t, e.one, "Checkout latency"), "Checkout latency")
	e.changed(t, e.dashboard(t, e.two, "Payments errors"), "Payments errors")
	e.changed(t, e.dashboard(t, foldertest.Restricted(t, e.d, "Hidden", "sre"), "Secret"), "Secret")
	r := Reading{Requester: e.ada, Reader: objects.Reader{InRun: true}}

	if got := titles(e.since(t, r, activity.Position{}, time.Time{}, roomy)); !sameTitles(got, "Checkout latency", "Payments errors") {
		t.Errorf("Ada got %v, want the folders she reads", got)
	}
	r.AgentFolders = []pgtype.UUID{e.two}
	if got := titles(e.since(t, r, activity.Position{}, time.Time{}, roomy)); !sameTitles(got, "Payments errors") {
		t.Errorf("an agent scoped to Payments got %v", got)
	}
	if s := e.since(t, r, activity.Position{}, time.Now().Add(time.Hour), roomy); len(s.Groups) != 0 {
		t.Errorf("changes after an hour from now = %v", s.Lines())
	}
}

func TestChangesSinceATimePageFromWhereTheLastPageStopped(t *testing.T) {
	e := newChangesEnv(t)
	for _, title := range []string{"alpha", "bravo"} {
		e.changed(t, e.dashboard(t, e.one, title), title)
	}
	r := Reading{Requester: e.ada}

	first := e.since(t, r, activity.Position{}, time.Time{}, 1)
	if !first.Cut || !sameTitles(titles(first), "alpha") {
		t.Fatalf("first page = %v cut=%v", titles(first), first.Cut)
	}
	second := e.since(t, r, first.Position, time.Time{}, 1)
	if second.Cut || !sameTitles(titles(second), "bravo") {
		t.Errorf("second page = %v cut=%v", titles(second), second.Cut)
	}
	if got := second.Lines(); len(got) != 1 || got[0] != "1 dashboard changed (bravo: 1 change)" {
		t.Errorf("lines = %q", got)
	}
}

func TestChangesSinceATimeNeedTheLogAndTheRequestersFolders(t *testing.T) {
	r := Reading{Requester: newChangesEnv(t).ada}
	if _, err := (&Builder{}).Since(t.Context(), r, activity.Position{}, time.Time{}, roomy); err == nil {
		t.Error("no log: got no error")
	}
	e := newChangesEnv(t)
	if _, err := (&Builder{Log: e.store, Access: failingLevels{}}).Since(t.Context(), r, activity.Position{}, time.Time{}, roomy); err == nil {
		t.Error("failing levels: got no error")
	}
	stranger := Reading{Requester: auth.Principal{Kind: auth.KindUser, ID: "not-a-uuid"}}
	if _, err := (&Builder{Log: e.store, Access: okLevels{}}).Since(t.Context(), stranger, activity.Position{}, time.Time{}, roomy); err == nil {
		t.Error("a requester with no id: got no error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (&Builder{Log: e.store, Access: okLevels{}}).Since(ctx, r, activity.Position{}, time.Time{}, roomy); err == nil {
		t.Error("a canceled read: got no error")
	}
}
