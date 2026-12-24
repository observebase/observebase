package stream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/livetext"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	mineRun  = "0190a0a0-0000-7000-8000-0000000000d1"
	otherRun = "0190a0a0-0000-7000-8000-0000000000d2"
	runPath  = "/api/v1/runs/" + mineRun + "/events"
)

type fakeRun struct {
	mu      sync.Mutex
	owner   string
	run     revisions.WatchedRun
	text    livetext.Text
	err     error
	textErr error
	opened  int
}

func (r *fakeRun) set(change func(*fakeRun)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	change(r)
}

func (r *fakeRun) OpenRun(ctx context.Context, by auth.Principal, id pgtype.UUID) (revisions.WatchedRun, error) {
	r.set(func(r *fakeRun) { r.opened++ })
	return r.RecheckRun(ctx, by, id)
}

func (r *fakeRun) RecheckRun(_ context.Context, by auth.Principal, id pgtype.UUID) (revisions.WatchedRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return revisions.WatchedRun{}, r.err
	}
	if id.String() != mineRun || by.ID != r.owner {
		return revisions.WatchedRun{}, revisions.ErrRequestNotFound
	}
	return r.run, nil
}

func (r *fakeRun) Read(context.Context, pgtype.UUID) (livetext.Text, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.text, r.text.End > 0, r.textErr
}

func (e *env) runStream(run *fakeRun, configure func(*RunHandler)) *httptest.Server {
	h := NewRunHandler(e.broker, e.users, run, run, e.logger)
	configure(h)
	return e.serve(h)
}

func (e *env) notifyRun(ev events.Event) {
	e.t.Helper()
	if err := events.Notify(inDefault, e.d.Queries(), 0, &ev); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) writes(epoch int, start, end int64, text string) {
	e.t.Helper()
	e.notifyRun(events.Event{Type: events.TypeRunText, RunID: mineRun, ClaimEpoch: epoch, Start: start, End: end, Text: text})
}

func (e *env) changes() {
	e.t.Helper()
	e.notifyRun(events.Event{Type: events.TypeRunChanged, RunID: mineRun})
}

func (s *sse) expectText(event, state string, epoch, end float64, text any) {
	s.t.Helper()
	f := s.expect(event)
	if len(f.data) != 5 || f.data["run_id"] != mineRun || f.data["state"] != state || f.data["claim_epoch"] != epoch || f.data["end"] != end || f.data["text"] != text {
		s.t.Errorf("%s = %v, want %s at epoch %v with %v to %v", event, f.data, state, epoch, text, end)
	}
}

func (s *sse) expectDelta(epoch, start, end float64, text string) {
	s.t.Helper()
	f := s.expect(events.TypeRunText)
	if f.data["run_id"] != mineRun || f.data["claim_epoch"] != epoch || f.data["start"] != start || f.data["end"] != end || f.data["text"] != text {
		s.t.Errorf("delta = %v, want %q from %v to %v at epoch %v", f.data, text, start, end, epoch)
	}
}

func (s *sse) expectState(event, state string, epoch float64) {
	s.t.Helper()
	f := s.expect(event)
	if len(f.data) != 3 || f.data["run_id"] != mineRun || f.data["state"] != state || f.data["claim_epoch"] != epoch {
		s.t.Errorf("%s = %v, want %s at epoch %v", event, f.data, state, epoch)
	}
}

func (s *sse) closesWith(reason string) {
	s.t.Helper()
	if f := s.expect("closed"); f.data["reason"] != reason {
		s.t.Errorf("closed = %v, want %s", f.data, reason)
	}
	s.ends()
}

func working(who auth.Principal) *fakeRun {
	return &fakeRun{owner: who.ID, run: revisions.WatchedRun{State: revisions.StateRunning, ClaimEpoch: 1, ShowsText: true}, text: livetext.Text{ClaimEpoch: 1, End: 5, Text: "Hello"}}
}

func TestARunStreamStartsFromTheKeptTextFollowsItAndEndsWithTheRun(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	run := working(e.user("eddie", auth.RoleEditor))
	srv := e.runStream(run, func(*RunHandler) {})

	s := open(t, srv, "eddie", runPath)
	if s.resp.StatusCode != http.StatusOK || s.retry != "3000" || s.resp.Header.Get("Content-Type") != "text/event-stream" ||
		s.resp.Header.Get("Cache-Control") != "no-store" || s.resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("open = %d %v", s.resp.StatusCode, s.resp.Header)
	}
	s.expectText("ready", "running", 1, 5, "Hello")

	e.notifyRun(events.Event{Type: events.TypeRunText, RunID: otherRun, ClaimEpoch: 1, Start: 5, End: 6, Text: "x"})
	e.writes(1, 2, 5, "llo")
	e.writes(1, 5, 9, " <b>")
	s.expectDelta(1, 5, 9, " <b>")
	e.changes()
	s.expectState("run.changed", "running", 1)

	run.set(func(r *fakeRun) { r.text = livetext.Text{ClaimEpoch: 1, End: 20, Text: "kept"} })
	e.writes(1, 15, 20, "after")
	s.expectText("resync", "running", 1, 20, "kept")

	run.set(func(r *fakeRun) {
		r.run.State, r.run.ClaimEpoch, r.text = revisions.StateQueued, 2, livetext.Text{}
	})
	e.changes()
	s.expectState("run.changed", "queued", 2)
	e.writes(1, 20, 24, "late")
	run.set(func(r *fakeRun) { r.run.State, r.run.ClaimEpoch = revisions.StateRunning, 3 })
	e.writes(3, 0, 5, "Again")
	s.expectDelta(3, 0, 5, "Again")

	run.set(func(r *fakeRun) { r.run.State = revisions.StateSucceeded })
	e.changes()
	s.expectState("run.ended", "succeeded", 3)
	s.ends()

	s = open(t, srv, "eddie", runPath)
	s.expectText("ready", "succeeded", 3, 0, "")
	s.expectState("run.ended", "succeeded", 3)
	s.ends()
	if run.opened != 2 {
		t.Errorf("recorded %d views, want one for each stream", run.opened)
	}
}

func TestARunStreamReadsTheTextAgainWhenTheListenerComesBackAndStopsWithTheServer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	run := working(e.user("eddie", auth.RoleEditor))
	srv := e.runStream(run, func(*RunHandler) {})
	s := open(t, srv, "eddie", runPath)
	s.expect("ready")

	run.set(func(r *fakeRun) { r.text = livetext.Text{ClaimEpoch: 1, End: 9, Text: "Hello new"} })
	e.d.Exec(t, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE query LIKE 'LISTEN%' AND datname = current_database() AND pid <> pg_backend_pid()`)
	s.expectText("resync", "running", 1, 9, "Hello new")

	e.broker.Close()
	s.closesWith("stopping")
	if r := open(t, srv, "eddie", runPath); r.resp.StatusCode != http.StatusServiceUnavailable || r.body["code"] != "shutting_down" {
		t.Errorf("after close = %d %v", r.resp.StatusCode, r.body)
	}
}

func TestARunStreamOpensOnlyForAReadableRunWithinItsSlots(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	run := working(e.user("eddie", auth.RoleEditor))
	e.user("nina", auth.RoleEditor)
	var h *RunHandler
	srv := e.runStream(run, func(built *RunHandler) { h, built.slots = built, newSlots(1, 2) })

	for _, tc := range []struct {
		id   string
		code int
		want string
	}{
		{"run", http.StatusBadRequest, "invalid_request"},
		{strings.ReplaceAll(mineRun, "-", ""), http.StatusBadRequest, "invalid_request"},
		{otherRun, http.StatusNotFound, "not_found"},
	} {
		if r := open(t, srv, "eddie", "/api/v1/runs/"+tc.id+"/events"); r.resp.StatusCode != tc.code || r.body["code"] != tc.want {
			t.Errorf("%s = %d %v", tc.id, r.resp.StatusCode, r.body)
		}
	}
	if r := open(t, srv, "nina", runPath); r.resp.StatusCode != http.StatusNotFound {
		t.Errorf("another user's run = %d %v", r.resp.StatusCode, r.body)
	}
	open(t, srv, "eddie", runPath).expect("ready")
	if r := open(t, srv, "eddie", runPath); r.resp.StatusCode != http.StatusTooManyRequests || r.body["code"] != "too_many_streams" || r.body["reason"] != "per_caller" {
		t.Errorf("second stream = %d %v", r.resp.StatusCode, r.body)
	}
	if got := h.Open(); got != 1 {
		t.Errorf("open streams = %d, want 1", got)
	}

	run.set(func(r *fakeRun) { r.textErr = errors.New("dial tcp db.internal: secret refused") })
	if r := open(t, e.runStream(run, func(*RunHandler) {}), "eddie", runPath); r.resp.StatusCode != http.StatusInternalServerError || r.body["code"] != "internal" {
		t.Errorf("failing read = %d %v", r.resp.StatusCode, r.body)
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "read run for event stream"), "run_stream_failed", "secret refused")
}

func TestARunStreamEndsForACallerWhoMayReadTheRunNoMore(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	eddie := e.user("eddie", auth.RoleEditor)
	run := working(eddie)
	pinged := e.runStream(run, func(h *RunHandler) { h.pingInterval = 5 * time.Millisecond })

	e.users.set("gone", eddie)
	s := open(t, pinged, "gone", runPath)
	s.expect("ready")
	e.users.drop("gone")
	s.closesWith("access_lost")

	s = open(t, pinged, "eddie", runPath)
	s.expect("ready")
	e.users.fail(errors.New("session store down"))
	s.closesWith("check_failed")
	e.twoFailedChecks("re-check event stream credentials")
	e.users.fail(nil)

	s = open(t, pinged, "eddie", runPath)
	s.expect("ready")
	run.set(func(r *fakeRun) { r.err = errors.New("levels: access detail") })
	s.closesWith("check_failed")
	e.twoFailedChecks("re-check event stream run access", "stream_access_check_failed")
	run.set(func(r *fakeRun) { r.err = nil })

	s = open(t, e.runStream(run, func(h *RunHandler) { h.lifetime = 5 * time.Millisecond }), "eddie", runPath)
	s.expect("ready")
	s.closesWith("lifetime")
}

func TestNoTextFollowsAChangeThatTakesTheRunAway(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]events.Event{
		"of the run":      {Type: events.TypeRunChanged, RunID: mineRun},
		"of the own role": {Type: events.TypeRoleChanged},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			eddie := e.user("eddie", auth.RoleEditor)
			run := working(eddie)
			s := open(t, e.runStream(run, func(*RunHandler) {}), "eddie", runPath)
			s.expect("ready")
			run.set(func(r *fakeRun) { r.owner = "someone else" })
			if change.RunID == "" {
				change.UserID = eddie.ID
			}
			e.notifyRun(change)
			e.writes(1, 5, 11, "secret")
			s.closesWith("access_lost")
		})
	}
}

func TestARunStreamHoldsTextBackWhileItCannotCheckAChange(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	run := working(e.user("eddie", auth.RoleEditor))
	s := open(t, e.runStream(run, func(*RunHandler) {}), "eddie", runPath)
	s.expect("ready")

	run.set(func(r *fakeRun) { r.err = errors.New("db down") })
	e.changes()
	for !strings.Contains(e.logs.String(), "re-check event stream run access") {
		time.Sleep(time.Millisecond)
	}
	e.writes(1, 5, 9, "held")
	run.set(func(r *fakeRun) { r.err, r.text = nil, livetext.Text{ClaimEpoch: 1, End: 9, Text: "Helloheld"} })
	e.changes()
	s.expectText("resync", "running", 1, 9, "Helloheld")
}

func TestARedactedReaderIsSentNoTextUntilTheyMayReadIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	run := working(e.user("eddie", auth.RoleEditor))
	run.run.ShowsText = false
	s := open(t, e.runStream(run, func(*RunHandler) {}), "eddie", runPath)
	s.expectText("ready", "running", 1, 0, nil)
	e.writes(1, 5, 11, "secret")
	e.changes()
	s.expectState("run.changed", "running", 1)

	run.set(func(r *fakeRun) { r.run.ShowsText = true })
	e.changes()
	s.expectText("resync", "running", 1, 5, "Hello")

	run.set(func(r *fakeRun) { r.textErr = errors.New("db down") })
	e.writes(1, 8, 9, "x")
	s.closesWith("read_failed")
}
