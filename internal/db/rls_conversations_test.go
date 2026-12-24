package db_test

import (
	"context"
	"sync"
	"testing"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
)

const (
	uniqueViolation = "23505"
	checkViolation  = "23514"
)

func idIn(ctx context.Context, w twoWorkspaces, sql string, args ...any) (string, error) {
	var id string
	err := db.ScopedPool(w.d).QueryRow(ctx, sql+` RETURNING id::text`, args...).Scan(&id)
	return id, err
}

func mustIDIn(ctx context.Context, t *testing.T, w twoWorkspaces, sql string, args ...any) string {
	t.Helper()
	id, err := idIn(ctx, w, sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func execIn(ctx context.Context, w twoWorkspaces, sql string, args ...any) error {
	_, err := db.ScopedPool(w.d).Exec(ctx, sql, args...)
	return err
}

const (
	newConversation = `INSERT INTO conversations (subject_kind, dashboard_id, visibility, owner_kind, owner_id) VALUES ($1, $2, $3, 'user', $4)`
	newMessage      = `INSERT INTO messages (conversation_id, thread_id, author_kind, author_id, author_name, body) VALUES ($1, $2, 'user', $3, 'Ada', 'hello')`
	newRun          = `INSERT INTO runs (conversation_id, message_id, dashboard_id, kind, intent, state, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ($1, $2, $3, $4, $5, $6, 'user', $7, 'Ada', 'user')`
)

func TestConversationsMessagesAndRunsOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	boardA := dashboardIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "Board")
	boardB := dashboardIn(w.b, t, q, folderIn(w.b, t, q, "Ops").ID, w.user, "Board")

	chatA := mustIDIn(w.a, t, w, newConversation, "dashboard", boardA.ID, "shared", w.user)
	chatB := mustIDIn(w.b, t, w, newConversation, "dashboard", boardB.ID, "shared", w.user)
	rootA := mustIDIn(w.a, t, w, newMessage, chatA, nil, w.user)
	rootB := mustIDIn(w.b, t, w, newMessage, chatB, nil, w.user)
	runA := mustIDIn(w.a, t, w, newRun, chatA, rootA, nil, "ask", "ask", "queued", w.user)
	runB := mustIDIn(w.b, t, w, newRun, chatB, rootB, nil, "ask", "ask", "queued", w.user)
	if err := execIn(w.b, w, `INSERT INTO run_events (run_id, seq, kind) VALUES ($1, 1, 'step')`, runB); err != nil {
		t.Fatal(err)
	}
	if err := execIn(w.b, w, `INSERT INTO run_outputs (run_id, seq, kind) VALUES ($1, 1, 'result')`, runB); err != nil {
		t.Fatal(err)
	}
	if err := execIn(w.b, w, `INSERT INTO message_reactions (message_id, actor_kind, actor_id, actor_name, emoji) VALUES ($1, 'user', $2, 'Ada', 'x')`, rootB, w.user); err != nil {
		t.Fatal(err)
	}

	for table, id := range map[string]string{"conversations": chatB, "messages": rootB, "runs": runB} {
		if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM `+table+` WHERE id = $1`, id); got != w.bID {
			t.Errorf("a row of %s made in workspace B landed in %s", table, got)
		}
	}
	for _, table := range []string{"conversations", "messages", "runs"} {
		if n := w.countIn(w.a, t, `SELECT count(*) FROM `+table); n != 1 {
			t.Errorf("workspace A sees %d rows of %s, want its own 1", n, table)
		}
	}
	for _, table := range []string{"run_events", "run_outputs", "message_reactions"} {
		if n := w.countIn(w.a, t, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("workspace A sees %d rows of %s of workspace B", n, table)
		}
	}
	for table, id := range map[string]string{"conversations": chatB, "messages": rootB, "runs": runB} {
		tag, err := db.ScopedPool(w.d).Exec(w.a, `UPDATE `+table+` SET created_at = now() WHERE id = $1`, id)
		if err != nil || tag.RowsAffected() != 0 {
			t.Errorf("workspace A updated workspace B's row of %s: %v, %v", table, tag, err)
		}
	}

	agentA := mustIDIn(w.a, t, w, `INSERT INTO agents (name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES ('Watcher', 'user', $1, 'Watch', 1, 'custom')`, w.user)
	triggerA := mustIDIn(w.a, t, w, `INSERT INTO agent_triggers (agent_id, kind, filter) VALUES ($1, 'event', '{}')`, agentA)
	refusals := map[string]error{
		"a conversation on workspace B's dashboard": execIn(w.a, w, newConversation, "dashboard", boardB.ID, "private", w.user),
		"a message in workspace B's conversation":   execIn(w.a, w, newMessage, chatB, nil, w.user),
		"a reply to workspace B's message":          execIn(w.a, w, newMessage, chatA, rootB, w.user),
		"a run in workspace B's conversation":       execIn(w.a, w, newRun, chatB, nil, nil, "ask", "ask", "queued", w.user),
		"a run started by workspace B's message":    execIn(w.a, w, newRun, chatA, rootB, nil, "ask", "ask", "queued", w.user),
		"a run on workspace B's dashboard":          execIn(w.a, w, newRun, chatA, nil, boardB.ID, "revise", "apply", "queued", w.user),
		"a re-run of workspace B's run":             execIn(w.a, w, `INSERT INTO runs (rerun_of, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ($1, 'ask', 'ask', 'user', $2, 'Ada', 'user')`, runB, w.user),
		"a message carrying workspace B's run":      execIn(w.a, w, `UPDATE messages SET run_id = $1 WHERE id = $2`, runB, rootA),
		"an event of workspace B's run":             execIn(w.a, w, `INSERT INTO run_events (run_id, seq, kind) VALUES ($1, 2, 'step')`, runB),
		"an output of workspace B's run":            execIn(w.a, w, `INSERT INTO run_outputs (run_id, seq, kind) VALUES ($1, 2, 'placement')`, runB),
		"a reaction on workspace B's message":       execIn(w.a, w, `INSERT INTO message_reactions (message_id, actor_kind, actor_id, actor_name, emoji) VALUES ($1, 'user', $2, 'Ada', 'y')`, rootB, w.user),
		"a firing's wake in workspace B":            execIn(w.a, w, `INSERT INTO agent_trigger_firings (agent_id, trigger_id, trigger_kind, outcome, summary, message_id) VALUES ($1, $2, 'event', 'woke', 'Woke', $3)`, agentA, triggerA, rootB),
		"a run token of workspace B's run":          execIn(w.a, w, `INSERT INTO run_tokens (token_hash, attempt, expires_at, claim_epoch, run_id) VALUES (sha256('stray'), 1, now() + interval '1 hour', 1, $1)`, runB),
		"a version made by workspace B's run":       execIn(w.a, w, `UPDATE dashboard_versions SET run_id = $1 WHERE dashboard_id = $2`, runB, boardA.ID),
	}
	for what, err := range refusals {
		if sqlState(err) != foreignKeyViolation {
			t.Errorf("%s from workspace A = %v, want a foreign key refusal", what, err)
		}
	}
	if err := execIn(w.a, w, `UPDATE messages SET run_id = $1 WHERE id = $2`, runA, rootA); err != nil {
		t.Errorf("workspace A links its own run to its message: %v", err)
	}
}

func TestAThreadStaysInOneConversationAndOnlyItsRootIsResolved(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	one := mustIDIn(w.a, t, w, newConversation, "home", nil, "private", w.user)
	other := mustIDIn(w.a, t, w, newConversation, "home", nil, "private", w.user)
	root := mustIDIn(w.a, t, w, newMessage, one, nil, w.user)

	if err := execIn(w.a, w, newMessage, other, root, w.user); sqlState(err) != foreignKeyViolation {
		t.Errorf("a reply in another conversation than its root's = %v, want a foreign key refusal", err)
	}
	reply := mustIDIn(w.a, t, w, newMessage, one, root, w.user)
	for what, statement := range map[string]string{
		"resolving a reply":            `UPDATE messages SET resolved_at = now(), resolved_by_kind = 'user', resolved_by_id = author_id WHERE id = $1`,
		"a digest on a reply":          `UPDATE messages SET digest = '{}' WHERE id = $1`,
		"a last reply time on a reply": `UPDATE messages SET last_reply_at = now() WHERE id = $1`,
	} {
		if err := execIn(w.a, w, statement, reply); sqlState(err) != checkViolation {
			t.Errorf("%s = %v, want a check refusal", what, err)
		}
	}
	if err := execIn(w.a, w, `UPDATE messages SET resolved_at = now() WHERE id = $1`, root); sqlState(err) != checkViolation {
		t.Errorf("resolving a root without saying who = %v, want a check refusal", err)
	}
	if err := execIn(w.a, w, `UPDATE messages SET resolved_at = now(), resolved_by_kind = 'user', resolved_by_id = author_id, digest = '{}', last_reply_at = now() WHERE id = $1`, root); err != nil {
		t.Errorf("resolving a root: %v", err)
	}
	if err := execIn(w.a, w, `DELETE FROM messages WHERE id = $1`, root); err != nil {
		t.Fatal(err)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM messages WHERE id = $1`, reply); n != 0 {
		t.Error("a reply outlived its root")
	}
}

func TestAQueuedFollowUpAndAClientKeyAreOnePerPlace(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	chat := mustIDIn(w.a, t, w, newConversation, "home", nil, "private", w.user)
	root := mustIDIn(w.a, t, w, newMessage, chat, nil, w.user)
	queued := `INSERT INTO messages (conversation_id, thread_id, state, author_kind, author_id, author_name, body) VALUES ($1, $2, 'queued', 'user', $3, 'Ada', 'next')`
	if err := execIn(w.a, w, queued, chat, nil, w.user); err != nil {
		t.Fatal(err)
	}
	if err := execIn(w.a, w, queued, chat, nil, w.user); sqlState(err) != uniqueViolation {
		t.Errorf("a second queued follow-up at the top level = %v, want a unique refusal", err)
	}
	if err := execIn(w.a, w, queued, chat, root, w.user); err != nil {
		t.Errorf("a queued follow-up in a thread beside one at the top level: %v", err)
	}
	if err := execIn(w.a, w, queued, chat, root, w.user); sqlState(err) != uniqueViolation {
		t.Errorf("a second queued follow-up in one thread = %v, want a unique refusal", err)
	}

	sent := `INSERT INTO messages (conversation_id, author_kind, author_id, author_name, body, client_id) VALUES ($1, 'user', $2, 'Ada', 'hi', 'resend-1')`
	if err := execIn(w.a, w, sent, chat, w.user); err != nil {
		t.Fatal(err)
	}
	if err := execIn(w.a, w, sent, chat, w.user); sqlState(err) != uniqueViolation {
		t.Errorf("a resend with the same client key = %v, want a unique refusal", err)
	}
	if err := execIn(w.b, w, `INSERT INTO conversations (id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', $2)`, chat, w.user); sqlState(err) != uniqueViolation {
		t.Errorf("reusing a conversation id in workspace B = %v, want a unique refusal", err)
	}
}

func TestAConversationIsAboutOneSubjectAndSharedOnce(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := dashboardIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "Board")

	if err := execIn(w.a, w, newConversation, "home", board.ID, "private", w.user); sqlState(err) != checkViolation {
		t.Errorf("a home conversation naming a dashboard = %v, want a check refusal", err)
	}
	if err := execIn(w.a, w, newConversation, "dashboard", board.ID, "shared", w.user); err != nil {
		t.Fatal(err)
	}
	if err := execIn(w.a, w, newConversation, "dashboard", board.ID, "shared", w.user); sqlState(err) != uniqueViolation {
		t.Errorf("a second shared conversation on one dashboard = %v, want a unique refusal", err)
	}
	for range 2 {
		if err := execIn(w.a, w, newConversation, "dashboard", board.ID, "private", w.user); err != nil {
			t.Errorf("a private conversation on a dashboard with a shared one: %v", err)
		}
	}
	if err := execIn(w.a, w, `DELETE FROM dashboards WHERE id = $1`, board.ID); err != nil {
		t.Fatal(err)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM conversations WHERE subject_kind = 'dashboard' AND dashboard_id IS NULL`); n != 3 {
		t.Errorf("%d conversations kept their kind after their dashboard went, want 3", n)
	}
}

func TestOneRunningChangePerDashboardAndOneLiveApplyPerAnswer(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := dashboardIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "Board")

	if _, err := idIn(w.a, w, newRun, nil, nil, board.ID, "revise", "apply", "running", w.user); err != nil {
		t.Fatal(err)
	}
	if err := execIn(w.a, w, newRun, nil, nil, board.ID, "build", "apply", "running", w.user); sqlState(err) != uniqueViolation {
		t.Errorf("a second running change on one dashboard = %v, want a unique refusal", err)
	}
	if err := execIn(w.a, w, newRun, nil, nil, board.ID, "revise", "apply", "queued", w.user); err != nil {
		t.Errorf("a queued change beside a running one: %v", err)
	}

	answer := mustIDIn(w.a, t, w, newRun, nil, nil, nil, "investigate", "ask", "succeeded", w.user)
	apply := `INSERT INTO runs (applies_run_id, kind, intent, state, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ($1, 'revise', 'apply', $2, 'user', $3, 'Ada', 'user')`
	if err := execIn(w.a, w, apply, answer, "failed", w.user); err != nil {
		t.Fatal(err)
	}
	if err := execIn(w.a, w, apply, answer, "queued", w.user); err != nil {
		t.Errorf("applying an answer again after a failed apply: %v", err)
	}
	if err := execIn(w.a, w, apply, answer, "queued", w.user); sqlState(err) != uniqueViolation {
		t.Errorf("a second live apply of one answer = %v, want a unique refusal", err)
	}
	if err := execIn(w.a, w, `INSERT INTO answers (answer_id, run_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name)
		SELECT gen_random_uuid(), $1, 't', 'm', now() - interval '1 hour', now(), 'user', $2, 'Ada' FROM generate_series(1, 2)`, answer, w.user); sqlState(err) != uniqueViolation {
		t.Errorf("two answers of one run = %v, want a unique refusal", err)
	}

	other := dashboardIn(w.a, t, q, folderIn(w.a, t, q, "Other").ID, w.user, "Other")
	if err := execIn(w.a, w, `UPDATE dashboard_versions SET run_id = $1 WHERE dashboard_id = $2`, answer, board.ID); err != nil {
		t.Fatal(err)
	}
	if err := execIn(w.a, w, `UPDATE dashboard_versions SET run_id = $1 WHERE dashboard_id = $2`, answer, other.ID); sqlState(err) != uniqueViolation {
		t.Errorf("a second version made by one run = %v, want a unique refusal", err)
	}
}

func TestEventSeqsOfOneRunComeFromItsCounterOnePerCaller(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	run := mustIDIn(w.a, t, w, newRun, nil, nil, nil, "ask", "ask", "running", w.user)
	const callers = 8
	seqs := make([]int64, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			errs[i] = db.ScopedPool(w.d).QueryRow(w.a, `UPDATE runs SET last_event_seq = last_event_seq + 1 WHERE id = $1 RETURNING last_event_seq`, run).Scan(&seqs[i])
		})
	}
	wg.Wait()
	seen := map[int64]bool{}
	for i, seq := range seqs {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if seen[seq] {
			t.Errorf("two allocations got seq %d", seq)
		}
		seen[seq] = true
		if err := execIn(w.a, w, `INSERT INTO run_events (run_id, seq, kind) VALUES ($1, $2, 'step')`, run, seq); err != nil {
			t.Errorf("an event with allocated seq %d: %v", seq, err)
		}
	}
	if got := rawScalar[int64](t, raw, `SELECT last_event_seq FROM runs WHERE id = $1`, run); got != callers {
		t.Errorf("the counter reads %d after %d allocations", got, callers)
	}
}

func TestRunEventsLandInTheMonthOfTheirTime(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	run := mustIDIn(w.a, t, w, newRun, nil, nil, nil, "ask", "ask", "running", w.user)
	if err := execIn(w.a, w, `INSERT INTO run_events (run_id, seq, kind, tool, data) VALUES ($1, 1, 'step', 'query', '{"ok": true}')`, run); err != nil {
		t.Fatal(err)
	}
	if got, want := rawScalar[string](t, raw, `SELECT tableoid::regclass::text FROM run_events WHERE run_id = $1`, run), rawScalar[string](t, raw, `SELECT 'run_events_' || to_char(now() AT TIME ZONE 'UTC', 'YYYYMM')`); got != want {
		t.Errorf("the event landed in %s, want %s", got, want)
	}
	if added := rawScalar[bool](t, raw, `SELECT run_events_add_partition(current_date)`); added {
		t.Error("adding this month's partition again added one")
	}
	if !rawScalar[bool](t, raw, `SELECT run_events_add_partition('2020-01-15')`) {
		t.Error("adding an old month's partition added none")
	}
	if err := execIn(w.a, w, `INSERT INTO run_events (run_id, seq, kind, at) VALUES ($1, 2, 'note', '2020-01-31 23:59:59+00')`, run); err != nil {
		t.Errorf("an event in an added month: %v", err)
	}
	if err := execIn(w.a, w, `INSERT INTO run_events (run_id, seq, kind, data) VALUES ($1, 3, 'usage', jsonb_build_object('big', repeat('x', 40000)))`, run); sqlState(err) != checkViolation {
		t.Errorf("an event with an oversized payload = %v, want a check refusal", err)
	}
	if err := execIn(w.a, w, `DELETE FROM runs WHERE id = $1`, run); err != nil {
		t.Fatal(err)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM run_events WHERE run_id = $1`, run); n != 0 {
		t.Errorf("%d events outlived their run", n)
	}
}
