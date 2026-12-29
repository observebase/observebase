package revisions

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
)

func (w *world) startThreads(by auth.Principal, parent Claimed, titles ...string) ([]StartedThread, error) {
	w.t.Helper()
	asked := make([]ThreadRequest, len(titles))
	for i, title := range titles {
		asked[i] = ThreadRequest{Title: title, Request: "Find out about " + title}
	}
	return w.svc.StartThreads(w.t.Context(), by, parent.Row.ID, httpapi.Int32(parent.Request.ClaimEpoch), asked)
}

func (w *world) mustStartThreads(by auth.Principal, parent Claimed, titles ...string) []StartedThread {
	w.t.Helper()
	started, err := w.startThreads(by, parent, titles...)
	if err != nil {
		w.t.Fatal(err)
	}
	return started
}

func (w *world) mainRun(by auth.Principal, prompt string) Claimed {
	w.t.Helper()
	id := w.start(by, map[string]any{"prompt": prompt, "kind": KindAuto})["id"].(string)
	held := w.claim(builtin)
	if held.Request.ID != id {
		w.t.Fatalf("claimed %s, want %s", held.Request.ID, id)
	}
	return held
}

func TestARunInTheMainChatStartsThreadsThatKeepItsAccessAgentAndScope(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	parent := w.mainRun(ada, "Compare checkout and payments")
	started := w.mustStartThreads(ada, parent, "Checkout errors", "Payments latency")
	if len(started) != 2 {
		t.Fatalf("started %+v", started)
	}
	for _, thread := range started {
		row := w.row(thread.RunID.String())
		if row.ParentID != parent.Row.ID || row.ThreadID != thread.ThreadID || row.MessageID != thread.ThreadID || row.ChatID != parent.Row.ChatID {
			t.Errorf("thread %q is placed at %+v", thread.Title, row)
		}
		if row.RequestedByID != parent.Row.RequestedByID || row.AssignedKind != parent.Row.AssignedKind || !row.Input.KindOpen {
			t.Errorf("thread %q is asked by %v of %s, open %v", thread.Title, row.RequestedByID, row.AssignedKind, row.Input.KindOpen)
		}
		if RequestOf(row).MayStartThreads() {
			t.Errorf("thread %q may start threads", thread.Title)
		}
	}
	var author, title string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT author_kind, refs #>> '{started,title}' FROM messages WHERE id = $1`, started[0].ThreadID).Scan(&author, &title); err != nil || author != "agent" || title != "Checkout errors" {
		t.Errorf("the thread opens with a message of %q titled %q, %v", author, title, err)
	}

	again := w.mustStartThreads(ada, parent, "Payments latency", "Checkout errors")
	if again[0] != started[1] || again[1] != started[0] {
		t.Errorf("a repeated call started %+v, want %+v again", again, started)
	}

	child := w.claim(builtin)
	if _, err := w.startThreads(ada, child, "One more"); !errors.Is(err, ErrCannotStartThreads) {
		t.Errorf("a thread started a thread: %v", err)
	}
	w.end(parent.Row)
	if _, err := w.startThreads(ada, parent, "Too late"); !errors.Is(err, ErrCannotStartThreads) {
		t.Errorf("an ended run started a thread: %v", err)
	}
}

func TestAThreadRequestNeedsATitleAndARequestAndACallTakesFour(t *testing.T) {
	t.Parallel()
	for name, asked := range map[string][]ThreadRequest{
		"none":                            nil,
		"five":                            make([]ThreadRequest, 5),
		"no title":                        {{Title: "  ", Request: "x"}},
		"a long title":                    {{Title: strings.Repeat("a", MaxThreadTitleRunes+1), Request: "x"}},
		"an empty request beside another": {{Title: "Checkout", Request: " "}, {Title: "Payments", Request: "x"}},
	} {
		var refusal *StartError
		if _, err := checkThreadRequests(asked); !errors.As(err, &refusal) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAThreadWithoutARequestIsLeftForTheReplyToOpen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	parent := w.mainRun(ada, "Create a new thread")
	empty := []ThreadRequest{{Title: "Cart checks", Request: " "}}
	started, err := w.svc.StartThreads(t.Context(), ada, parent.Row.ID, httpapi.Int32(parent.Request.ClaimEpoch), empty)
	if err != nil || len(started) != 0 {
		t.Fatalf("started %+v, %v", started, err)
	}
	var title string
	var children int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT input ->> 'reply_thread_title', (SELECT count(*) FROM runs c WHERE c.parent_id = r.id) FROM runs r WHERE id = $1`, parent.Row.ID).Scan(&title, &children); err != nil || title != "Cart checks" || children != 0 {
		t.Errorf("the reply opens %q beside %d runs, %v", title, children, err)
	}
	w.end(parent.Row)
	if _, err := w.svc.StartThreads(t.Context(), ada, parent.Row.ID, httpapi.Int32(parent.Request.ClaimEpoch), empty); !errors.Is(err, ErrCannotStartThreads) {
		t.Errorf("an ended run opened a thread: %v", err)
	}
}

func TestAPersonHasFourStartedThreadsAtMostOverAllChats(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	first := w.mainRun(ada, "Look at checkout")
	w.mustStartThreads(ada, first, "One", "Two", "Three")

	second := w.mainRun(ada, "Look at payments")
	var room *ThreadRoomError
	if _, err := w.startThreads(ada, second, "Four", "Five"); !errors.As(err, &room) || room.Free != 1 {
		t.Fatalf("two more threads = %v, want one free place", err)
	}
	if held, err := w.d.Queries().CountActiveStartedRunsBy(t.Context(), first.Row.RequestedByID); err != nil || held != 3 {
		t.Errorf("a refused call left %d threads, %v", held, err)
	}
	w.mustStartThreads(ada, second, "Four")
	if _, err := w.startThreads(ada, second, "Five"); !errors.As(err, &room) || room.Free != 0 {
		t.Errorf("a fifth thread = %v", err)
	}
	w.start(ada, map[string]any{"prompt": "What is an SLO?"})

	other := w.d.Queries()
	if held, err := other.CountActiveStartedRunsBy(t.Context(), mustUUID(t, grace.ID)); err != nil || held != 0 {
		t.Errorf("Grace holds %d threads, %v", held, err)
	}
}

func TestLongWorkInThreadsNeverRefusesAQuestionInTheMainChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	for i := range MaxActiveObservebasePerPrincipal {
		w.start(ada, map[string]any{"prompt": fmt.Sprintf("Build %d", i), "build_new": true})
	}
	if got := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "Build one more", "build_new": true}, http.StatusTooManyRequests); got["code"] == nil {
		t.Errorf("one more build = %v", got)
	}
	w.start(ada, map[string]any{"prompt": "What is an SLO?"})
}

func TestStoppingARunStopsTheThreadsItStarted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	parent := w.mainRun(ada, "Look at checkout")
	started := w.mustStartThreads(ada, parent, "Running", "Queued", "Ended")
	running := w.claim(builtin)
	if running.Row.ID != started[0].RunID {
		t.Fatalf("claimed %s first", running.Request.ID)
	}
	w.d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, started[2].RunID)

	if _, err := w.svc.Cancel(t.Context(), parent.Row.ID, ada); err != nil {
		t.Fatal(err)
	}
	for i, want := range []State{StateCanceling, StateCanceled, StateSucceeded} {
		if got := w.row(started[i].RunID.String()).State; got != string(want) {
			t.Errorf("thread %q is %s, want %s", started[i].Title, got, want)
		}
	}
}

func TestStopLocksARunAndItsThreadsInTheOrderOfTheSweep(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	ids := []string{w.start(ada, map[string]any{"prompt": "One"})["id"].(string), w.start(ada, map[string]any{"prompt": "Two"})["id"].(string)}
	slices.Sort(ids)
	thread, parent := mustUUID(t, ids[0]), mustUUID(t, ids[1])
	w.d.Exec(t, `UPDATE runs SET parent_id = $1 WHERE id = $2`, parent, thread)

	admin := w.d.SQLDB(t)
	sweep, err := admin.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sweep.Rollback() }()
	if _, err := sweep.ExecContext(t.Context(), `SELECT id FROM runs WHERE id = $1 FOR UPDATE`, thread); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan error, 1)
	go func() {
		_, err := w.svc.Cancel(t.Context(), parent, ada)
		stopped <- err
	}()
	waitForAWaitingLock(t, admin, "transactionid")
	if _, err := sweep.ExecContext(t.Context(), `SELECT id FROM runs WHERE id = $1 FOR UPDATE NOWAIT`, parent); err != nil {
		t.Errorf("Stop holds the run while it waits for its thread: %v", err)
	}
	if err := sweep.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if got := w.row(id).State; got != string(StateCanceled) {
			t.Errorf("run %s is %s after Stop", id, got)
		}
	}
}

func TestCancelOnAnEndedRunStopsTheThreadsItLeftRunning(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	parent := w.mainRun(ada, "Look at checkout")
	started := w.mustStartThreads(ada, parent, "Running", "Queued")
	if running := w.claim(builtin); running.Row.ID != started[0].RunID {
		t.Fatalf("claimed %s first", running.Request.ID)
	}
	w.d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, parent.Row.ID)
	before := w.row(parent.Request.ID)

	unknown := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	_, missing := w.svc.Cancel(t.Context(), unknown, grace)
	if _, err := w.svc.Cancel(t.Context(), parent.Row.ID, grace); err == nil || missing == nil || err.Error() != missing.Error() {
		t.Errorf("someone who can't see the chat gets %v, and %v for an unknown run", err, missing)
	}
	if got := w.row(started[1].RunID.String()).State; got != string(StateQueued) {
		t.Fatalf("a refused cancel left the queued thread %s", got)
	}

	got, err := w.svc.Cancel(t.Context(), parent.Row.ID, ada)
	if err != nil || got.ID != parent.Row.ID || got.State != before.State {
		t.Fatalf("cancel on the ended run = %s, %v, want it as it is", got.State, err)
	}
	if after := w.row(parent.Request.ID); after.State != before.State || after.FailureCode != before.FailureCode || !after.FinishedAt.Time.Equal(before.FinishedAt.Time) {
		t.Errorf("the ended run changed from %+v to %+v", before, after)
	}
	for i, want := range []State{StateCanceling, StateCanceled} {
		if got := w.row(started[i].RunID.String()).State; got != string(want) {
			t.Errorf("thread %q is %s, want %s", started[i].Title, got, want)
		}
	}
	var refusal *lifecycle.Refusal
	if _, err := w.svc.Cancel(t.Context(), parent.Row.ID, ada); !errors.As(err, &refusal) {
		t.Errorf("a second cancel = %v, want today's refusal", err)
	}
}

func TestThreadsLeaveTwoWorkersToTheMainChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithWorkers(3))
	ada := w.user("Ada", auth.RoleEditor)
	parent := w.mainRun(ada, "Look at checkout")
	started := w.mustStartThreads(ada, parent, "One", "Two")
	first := w.claim(builtin)
	w.noClaim(builtin)
	question := w.start(ada, map[string]any{"prompt": "What is an SLO?"})["id"]
	if got := w.claim(builtin).Request.ID; got != question {
		t.Errorf("claimed %s, want the main chat's question", got)
	}
	w.end(first.Row)
	if got := w.claim(builtin).Row.ID; got != started[1].RunID {
		t.Errorf("claimed %s once a place was free, want the second thread", got.String())
	}
}

func TestAThreadOnOneServerTakesNoPlaceOfAnother(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithWorkers(3))
	one, two := Claimant{Kind: AssignBuiltin, ID: "one"}, Claimant{Kind: AssignBuiltin, ID: "two"}
	ada := w.user("Ada", auth.RoleEditor)
	started := w.mustStartThreads(ada, w.mainRun(ada, "Look at checkout"), "One", "Two", "Three")
	held := func(c Claimant, thread int) Claimed {
		t.Helper()
		got := w.claim(c)
		if got.Row.ID != started[thread].RunID {
			t.Fatalf("server %s claimed %s, want thread %q", c.ID, got.Row.ID, started[thread].Title)
		}
		return got
	}
	held(one, 0)
	w.noClaim(one)
	second := held(two, 1)
	w.noClaim(two)

	w.end(second.Row)
	w.expireLease(started[0].RunID)
	held(two, 0)
	w.noClaim(two)
	held(one, 2)
}

func TestAServerWithFewWorkersStillRunsOneThread(t *testing.T) {
	t.Parallel()
	for workers, want := range map[int]int{1: 1, 2: 1, 3: 1, 4: 2, 8: 6} {
		if got := NewService(nil, nil, WithWorkers(workers)).threadPlaces; got != want {
			t.Errorf("%d workers give threads %d places, want %d", workers, got, want)
		}
	}
}

func TestAChatsRunIsReadOnlyFromItsOwnChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	parent, other := w.mainRun(ada, "Look at checkout"), w.mainRun(ada, "Look at payments")
	thread := w.mustStartThreads(ada, parent, "One")[0]
	if got, err := w.svc.ChatRun(t.Context(), parent.Row.ChatID, thread.RunID); err != nil || !got.InChat || got.KeptWithAdmins {
		t.Errorf("a thread of the chat = %+v, %v", got, err)
	}
	if got, err := w.svc.ChatRun(t.Context(), other.Row.ChatID, thread.RunID); err != nil || got.InChat {
		t.Errorf("a thread of another chat = %+v, %v", got, err)
	}
}
