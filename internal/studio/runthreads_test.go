package studio

import (
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/workspace"
)

type threadsEnv struct {
	*env
	agent, chat, trigger string
}

func newThreadsEnv(t *testing.T) *threadsEnv {
	e := &threadsEnv{env: newEnv(t)}
	a := e.create("Ed", basic("Latency watcher"))
	e.agent = a.ID
	e.chat = e.scalar(`SELECT id::text FROM conversations WHERE subject_kind = 'agent' AND agent_id = $1`, e.agent)
	e.trigger = e.scalar(`INSERT INTO agent_triggers (workspace_id, agent_id, kind, filter) VALUES ($1, $2, 'rule', '{}') RETURNING id::text`, workspace.DefaultID, e.agent)
	return e
}

func (e *threadsEnv) root(kind, body, at string) string {
	e.t.Helper()
	refs := `{}`
	if kind == "wake" {
		refs = `{"wake": {"trigger_id": "` + e.trigger + `", "trigger_kind": "rule"}}`
	}
	return e.scalar(`INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body, refs, created_at)
VALUES ($1, $2, $3, 'agent', $4, 'Latency watcher', $5, $6::jsonb, $7) RETURNING id::text`, workspace.DefaultID, e.chat, kind, e.agent, body, refs, at)
}

func (e *threadsEnv) reply(thread, at string) {
	e.t.Helper()
	e.scalar(`INSERT INTO messages (workspace_id, conversation_id, thread_id, kind, author_kind, author_id, author_name, body, created_at)
VALUES ($1, $2, $3, 'run', 'agent', $4, 'Latency watcher', 'Looked.', $5) RETURNING id::text`, workspace.DefaultID, e.chat, thread, e.agent, at)
}

func (e *threadsEnv) run(thread, state, at string) string {
	e.t.Helper()
	return e.runOn(thread, thread, state, at)
}

func (e *threadsEnv) runOn(thread, message, state, at string) string {
	e.t.Helper()
	return e.scalar(`INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, agent_id, conversation_id, thread_id, message_id, input, created_at)
VALUES ($1, 'investigate', 'ask', 'user', $2, 'Ed', 'agent', $3, $4, $5, $6, $7, '{}', $8) RETURNING id::text`, workspace.DefaultID, e.users["Ed"].ID, state, e.agent, e.chat, thread, message, at)
}

func (e *threadsEnv) finding(run, title string, noIncident bool) {
	e.t.Helper()
	e.findingIn(run, title, noIncident, e.scalar(`SELECT observation_id::text FROM agents WHERE id = $1`, e.agent))
}

func (e *threadsEnv) findingIn(run, title string, noIncident bool, observation any) {
	e.t.Helper()
	e.scalar(`INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name, no_incident, observation_id)
VALUES ($1, $2, $2, $3, 'Body', now() - interval '1 hour', now(), 'user', $4, 'Ed', $5, $6) RETURNING id::text`, workspace.DefaultID, run, title, e.users["Ed"].ID, noIncident, observation)
}

func (e *threadsEnv) refused(summary, reason, at string) string {
	e.t.Helper()
	return e.scalar(`INSERT INTO agent_trigger_firings (workspace_id, agent_id, trigger_id, trigger_kind, fired_at, outcome, reason, summary)
VALUES ($1, $2, $3, 'rule', $4, 'refused', $5, $6) RETURNING id::text`, workspace.DefaultID, e.agent, e.trigger, at, reason, summary)
}

func (e *threadsEnv) threads(as, show, cursor string, limit int) ([]RunThread, string) {
	e.t.Helper()
	got, next, err := e.service.RunThreads(e.t.Context(), e.users[as], e.id(Agent{ID: e.agent}), show, cursor, limit)
	if err != nil {
		e.t.Fatalf("run threads: %v", err)
	}
	return got, next
}

func texts(got []RunThread) []string {
	out := make([]string, len(got))
	for i, g := range got {
		out[i] = g.Text
	}
	return out
}

func TestRunThreadsListEachWakeAndRunNowWithItsLatestRunFindingAndReplies(t *testing.T) {
	e := newThreadsEnv(t)
	spike := e.root("wake", "p99 > 800 (now 1.2)", "2026-12-01T10:00:00Z")
	first := e.run(spike, "failed", "2026-12-01T10:00:01Z")
	retry := e.run(spike, "succeeded", "2026-12-01T10:02:00Z")
	e.finding(retry, "Checkout slowed after the deploy", false)
	e.reply(spike, "2026-12-01T10:03:00Z")
	e.reply(spike, "2026-12-01T10:04:00Z")
	manual := e.root("system", "Run now by Ed", "2026-12-01T11:00:00Z")
	e.run(manual, "running", "2026-12-01T11:00:01Z")
	firing := e.refused("p99 > 800 (now 1.3)", "paused", "2026-12-01T12:00:00Z")

	got, next := e.threads("Ed", ShowAll, "", 20)
	if next != "" || len(got) != 3 {
		t.Fatalf("got %d threads and cursor %q: %+v", len(got), next, got)
	}
	refused, now, woke := got[0], got[1], got[2]
	if refused.Kind != NotWokenItem || refused.FiringID != firing || refused.ThreadID != "" || refused.Reason != "paused" || refused.TriggerID != e.trigger || refused.RunID != "" || refused.Finding != nil {
		t.Errorf("refused wake: %+v", refused)
	}
	if now.Kind != ThreadItem || now.RootKind != "system" || now.By != "Latency watcher" || now.TriggerID != "" || now.RunState != "running" || now.Finding != nil || now.Replies != 0 {
		t.Errorf("Run now: %+v", now)
	}
	if woke.ThreadID != spike || woke.RootKind != "wake" || woke.TriggerID != e.trigger || woke.TriggerKind != "rule" || woke.RunID != retry || woke.RunState != "succeeded" || woke.Replies != 2 {
		t.Errorf("wake: %+v, want the retry %s, not %s", woke, retry, first)
	}
	if woke.Finding == nil || woke.Finding.Title != "Checkout slowed after the deploy" || woke.Finding.NoIncident {
		t.Errorf("wake finding: %+v", woke.Finding)
	}
}

func TestRunThreadsFilterByWhatTheRunFound(t *testing.T) {
	e := newThreadsEnv(t)
	found := e.root("wake", "found", "2026-12-01T10:00:00Z")
	e.finding(e.run(found, "succeeded", "2026-12-01T10:00:01Z"), "A spike", false)
	allClear := e.root("wake", "nothing wrong", "2026-12-01T10:10:00Z")
	e.finding(e.run(allClear, "succeeded", "2026-12-01T10:10:01Z"), "All clear", true)
	e.run(e.root("system", "silent", "2026-12-01T10:20:00Z"), "succeeded", "2026-12-01T10:20:01Z")
	e.run(e.root("wake", "failed", "2026-12-01T10:30:00Z"), "failed", "2026-12-01T10:30:01Z")
	e.root("wake", "queued", "2026-12-01T10:40:00Z")
	e.refused("refused", "over_budget", "2026-12-01T10:50:00Z")

	for show, want := range map[string][]string{
		ShowAll:      {"refused", "queued", "failed", "silent", "nothing wrong", "found"},
		ShowFindings: {"found"},
		ShowQuiet:    {"silent", "nothing wrong"},
		ShowNotWoken: {"refused"},
		"":           {"refused", "queued", "failed", "silent", "nothing wrong", "found"},
	} {
		got, _ := e.threads("Ed", show, "", 20)
		if g := texts(got); !slices.Equal(g, want) {
			t.Errorf("show %q: %v, want %v", show, g, want)
		}
	}
}

func TestRunThreadsPageNewestFirstAcrossThreadsAndRefusedWakes(t *testing.T) {
	e := newThreadsEnv(t)
	e.root("wake", "a", "2026-12-01T10:00:00Z")
	e.refused("b", "paused", "2026-12-01T10:01:00Z")
	e.root("system", "c", "2026-12-01T10:02:00Z")
	e.refused("d", "paused", "2026-12-01T10:03:00Z")
	e.root("wake", "e", "2026-12-01T10:04:00Z")

	var seen []string
	cursor := ""
	for range 3 {
		got, next := e.threads("Ed", ShowAll, cursor, 2)
		seen = append(seen, texts(got)...)
		if next == "" {
			break
		}
		cursor = next
	}
	if want := []string{"e", "d", "c", "b", "a"}; !slices.Equal(seen, want) {
		t.Errorf("pages: %v, want %v", seen, want)
	}
}

func TestRunThreadsAreReadOnlyByThoseWhoCanSeeTheAgent(t *testing.T) {
	e := newThreadsEnv(t)
	e.root("wake", "a", "2026-12-01T10:00:00Z")
	id := e.id(Agent{ID: e.agent})
	if _, _, err := e.service.RunThreads(t.Context(), e.users["Eve"], id, ShowAll, "", 20); !errors.Is(err, ErrNotFound) {
		t.Errorf("Eve: %v, want not found", err)
	}
	if got, _ := e.threads("Ada", ShowAll, "", 20); len(got) != 1 {
		t.Errorf("an Admin sees %d threads", len(got))
	}
	if _, _, err := e.service.RunThreads(t.Context(), e.users["Ed"], id, ShowAll, "not a cursor", 20); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("a bad cursor: %v", err)
	}
}

func TestRunThreadsLeaveOutOtherChatsAndOtherAgentsWakes(t *testing.T) {
	e := newThreadsEnv(t)
	e.root("wake", "mine", "2026-12-01T10:00:00Z")
	other := e.create("Ed", basic("Another watcher"))
	otherChat := e.scalar(`SELECT id::text FROM conversations WHERE subject_kind = 'agent' AND agent_id = $1`, other.ID)
	e.scalar(`INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES ($1, $2, 'wake', 'agent', $3, 'Another watcher', 'theirs') RETURNING id::text`, workspace.DefaultID, otherChat, other.ID)
	otherTrigger := e.scalar(`INSERT INTO agent_triggers (workspace_id, agent_id, kind, filter) VALUES ($1, $2, 'rule', '{}') RETURNING id::text`, workspace.DefaultID, other.ID)
	e.scalar(`INSERT INTO agent_trigger_firings (workspace_id, agent_id, trigger_id, trigger_kind, outcome, reason, summary) VALUES ($1, $2, $3, 'rule', 'refused', 'paused', 'theirs refused') RETURNING id::text`, workspace.DefaultID, other.ID, otherTrigger)
	e.scalar(`INSERT INTO agent_trigger_firings (workspace_id, agent_id, trigger_id, trigger_kind, outcome, summary) VALUES ($1, $2, $3, 'rule', 'woke', 'woke without a message') RETURNING id::text`, workspace.DefaultID, e.agent, e.trigger)

	got, _ := e.threads("Ed", ShowAll, "", 20)
	if g := texts(got); !slices.Equal(g, []string{"mine"}) {
		t.Errorf("threads: %v", g)
	}
}

func TestTheRunsRouteShowsThreadsAsJSONAndRefusesAnUnknownShow(t *testing.T) {
	e := newThreadsEnv(t)
	spike := e.root("wake", "p99 > 800 (now 1.2)", "2026-12-01T10:00:00Z")
	e.finding(e.run(spike, "succeeded", "2026-12-01T10:00:01Z"), "A spike", false)
	e.refused("p99 > 800 (now 1.3)", "paused", "2026-12-01T10:05:00Z")

	body := decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+e.agent+"/threads?show=all&limit=1", ""), http.StatusOK)
	threads := body["threads"].([]any)
	refused := threads[0].(map[string]any)
	if len(threads) != 1 || body["next_cursor"] == nil || refused["kind"] != "not_woken" || refused["thread_id"] != nil || refused["reason_text"] == nil || refused["run"] != nil || refused["finding"] != nil {
		t.Errorf("first page %v", body)
	}
	body = decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+e.agent+"/threads?show=findings", ""), http.StatusOK)
	woke := body["threads"].([]any)[0].(map[string]any)
	if woke["thread_id"] != spike || woke["firing_id"] != nil || woke["reason"] != nil || woke["run"].(map[string]any)["state"] != "succeeded" || woke["finding"].(map[string]any)["title"] != "A spike" || body["next_cursor"] != nil {
		t.Errorf("findings %v", body)
	}
	for _, query := range []string{"show=everything", "show=", "limit=101", "cursor=nope"} {
		decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+e.agent+"/threads?"+query, ""), http.StatusBadRequest)
	}
	decodeBody(t, e.do("Eve", http.MethodGet, "/custom-agents/"+e.agent+"/threads", ""), http.StatusNotFound)
}

func TestRunThreadsShowTheWakesOwnRunAndNotAFollowUpInItsThread(t *testing.T) {
	e := newThreadsEnv(t)
	spike := e.root("wake", "spike", "2026-12-01T10:00:00Z")
	woke := e.run(spike, "succeeded", "2026-12-01T10:00:01Z")
	e.finding(woke, "A spike", false)
	e.reply(spike, "2026-12-01T10:05:00Z")
	question := e.scalar(`SELECT id::text FROM messages WHERE thread_id = $1`, spike)
	e.runOn(spike, question, "running", "2026-12-01T10:05:01Z")

	got, _ := e.threads("Ed", ShowFindings, "", 20)
	if len(got) != 1 || got[0].RunID != woke || got[0].RunState != "succeeded" || got[0].Replies != 1 {
		t.Errorf("threads %+v, want the wake's run %s", got, woke)
	}
}

func TestRunThreadsHideAFindingOutsideTheAgentsObservationAndARunKeptWithAdmins(t *testing.T) {
	e := newThreadsEnv(t)
	var obs pgtype.UUID
	_ = obs.Scan(e.scalar(`SELECT observation_id::text FROM agents WHERE id = $1`, e.agent))
	if _, err := e.notes.Move(t.Context(), e.users["Ed"], obs, foldertest.Open(t, e.d, "Shared")); err != nil {
		t.Fatalf("move the observation: %v", err)
	}
	unsaved := e.root("wake", "unsaved", "2026-12-01T10:00:00Z")
	e.findingIn(e.run(unsaved, "succeeded", "2026-12-01T10:00:01Z"), "Kept in the chat", false, nil)
	kept := e.root("wake", "kept", "2026-12-01T10:10:00Z")
	keptRun := e.run(kept, "succeeded", "2026-12-01T10:10:01Z")
	e.finding(keptRun, "Kept with Admins", false)
	e.d.Exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, keptRun)

	got, _ := e.threads("Vic", ShowAll, "", 20)
	if len(got) != 2 || got[0].RunID != "" || got[0].Finding != nil || got[1].RunState != "succeeded" || got[1].Finding != nil {
		t.Errorf("a viewer sees %+v", got)
	}
	if got, _ := e.threads("Vic", ShowFindings, "", 20); len(got) != 0 {
		t.Errorf("a viewer's findings %+v", got)
	}
	for _, who := range []string{"Ed", "Ada"} {
		got, _ := e.threads(who, ShowFindings, "", 20)
		if len(got) != 1 || got[0].Finding == nil || got[0].Finding.Title != "Kept with Admins" {
			t.Errorf("%s sees %+v", who, got)
		}
	}
}

func TestRunThreadsPageAcrossAThreadAndARefusedWakeAtTheSameTime(t *testing.T) {
	e := newThreadsEnv(t)
	thread := e.root("wake", "thread", "2026-12-01T10:00:00Z")
	firing := e.refused("refused", "paused", "2026-12-01T10:00:00Z")
	first, next := e.threads("Ed", ShowAll, "", 1)
	second, last := e.threads("Ed", ShowAll, next, 1)
	if len(first) != 1 || len(second) != 1 || last != "" {
		t.Fatalf("pages %+v %+v %q", first, second, last)
	}
	if got := []string{first[0].ThreadID + first[0].FiringID, second[0].ThreadID + second[0].FiringID}; !slices.Contains(got, thread) || !slices.Contains(got, firing) {
		t.Errorf("pages %v", got)
	}
}

func TestARunThreadCarriesTheAgentsQuestionOnlyWhileItsRunWaitsForAnAnswer(t *testing.T) {
	e := newThreadsEnv(t)
	asking := e.root("system", "Run now by Ed", "2026-12-01T10:00:00Z")
	waiting := e.run(asking, "input_required", "2026-12-01T10:00:01Z")
	e.scalar(`INSERT INTO messages (workspace_id, conversation_id, thread_id, kind, author_kind, author_id, author_name, body, created_at)
VALUES ($1, $2, $3, 'message', 'agent', $4, 'Latency watcher', 'Which region?', '2026-12-01T10:01:00Z') RETURNING id::text`, workspace.DefaultID, e.chat, asking, e.agent)
	answered := e.root("system", "Run now by Ed", "2026-12-01T11:00:00Z")
	e.run(answered, "running", "2026-12-01T11:00:01Z")
	e.scalar(`INSERT INTO messages (workspace_id, conversation_id, thread_id, kind, author_kind, author_id, author_name, body, created_at)
VALUES ($1, $2, $3, 'message', 'agent', $4, 'Latency watcher', 'Which service?', '2026-12-01T11:01:00Z') RETURNING id::text`, workspace.DefaultID, e.chat, answered, e.agent)

	got, _ := e.threads("Ed", ShowAll, "", 20)
	if len(got) != 2 || got[0].ThreadID != answered || got[1].ThreadID != asking {
		t.Fatalf("threads: %+v", got)
	}
	if got[0].Question != "" {
		t.Errorf("a run that is working carries the question %q", got[0].Question)
	}
	if got[1].Question != "Which region?" || got[1].RunID != waiting {
		t.Errorf("a run waiting for an answer: %+v", got[1])
	}
}

func TestDeletingAnAgentKeepsItsRunsAsItsOwnAndEndsTheUnfinishedOnes(t *testing.T) {
	e := newThreadsEnv(t)
	done := e.run(e.root("wake", "Run now by Ed", "2026-07-01T10:00:00Z"), "succeeded", "2026-07-01T10:00:00Z")
	waiting := e.run(e.root("wake", "Run now by Ed", "2026-07-01T11:00:00Z"), "queued", "2026-07-01T11:00:00Z")
	e.d.Exec(t, `UPDATE runs SET usage = '{"cost_usd": 0.42}', finished_at = now(), agent_kind = 'custom', agent_name = 'Checkout watcher' WHERE id = $1`, done)
	if err := e.service.Delete(t.Context(), e.users["Ed"], e.id(Agent{ID: e.agent})); err != nil {
		t.Fatal(err)
	}
	kept := `SELECT concat_ws('|', state, agent_id, usage ->> 'cost_usd', failure_code) FROM runs WHERE id = $1`
	if got := e.scalar(kept, done); got != "succeeded|"+e.agent+"|0.42" {
		t.Errorf("the finished run = %s", got)
	}
	if got := e.scalar(kept, waiting); got != "failed|"+e.agent+"|agent_deleted" {
		t.Errorf("the queued run = %s", got)
	}
	rows, err := e.d.Queries().RunAgents(t.Context(), []pgtype.UUID{e.id(Agent{ID: done})})
	if err != nil || len(rows) != 1 || rows[0].Kind != "custom" || rows[0].Name != "Latency watcher" || !rows[0].Deleted {
		t.Errorf("the run's agent reads %+v %v", rows, err)
	}
	spent, err := e.d.Queries().BuiltinSpendSince(t.Context(), pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true})
	if err != nil || spent != 0.42 {
		t.Errorf("the day's spend after the delete = %v %v, want 0.42", spent, err)
	}
}

func TestDeletingAnAgentKeepsWhatItsWorkingRunHasSpent(t *testing.T) {
	e := newThreadsEnv(t)
	working := e.run(e.root("wake", "Run now by Ed", "2026-07-01T10:00:00Z"), "running", "2026-07-01T10:00:00Z")
	requeued := e.run(e.root("wake", "Run now by Ed", "2026-07-01T11:00:00Z"), "queued", "2026-07-01T11:00:00Z")
	e.d.Exec(t, `UPDATE runs SET attempt = 1, session = '{"attempt": 1, "live": {"cost_usd": 3}, "before": {"cost_usd": 1}}' WHERE id = $1`, working)
	e.d.Exec(t, `UPDATE runs SET session = '{"attempt": 0, "before": {"cost_usd": 0.5}}' WHERE id = $1`, requeued)
	if err := e.service.Delete(t.Context(), e.users["Ed"], e.id(Agent{ID: e.agent})); err != nil {
		t.Fatal(err)
	}
	kept := `SELECT concat_ws('|', state, failure_code, usage ->> 'cost_usd') FROM runs WHERE id = $1`
	if got := e.scalar(kept, working); got != "failed|agent_deleted|3" {
		t.Errorf("the working run = %s", got)
	}
	if got := e.scalar(kept, requeued); got != "failed|agent_deleted|0.5" {
		t.Errorf("the requeued run = %s", got)
	}
	spent, err := e.d.Queries().BuiltinSpendSince(t.Context(), pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true})
	if err != nil || spent != 3.5 {
		t.Errorf("the day's spend after the delete = %v %v, want 3.5", spent, err)
	}
}

func TestDeletingAnAgentKeepsItsChatWithItsThreadsRepliesAndRuns(t *testing.T) {
	e := newThreadsEnv(t)
	thread := e.root("wake", "Run now by Ed", "2026-07-01T10:00:00Z")
	run := e.run(thread, "succeeded", "2026-07-01T10:00:00Z")
	e.reply(thread, "2026-07-01T10:05:00Z")
	if err := e.service.Delete(t.Context(), e.users["Ed"], e.id(Agent{ID: e.agent})); err != nil {
		t.Fatal(err)
	}
	if got := e.scalar(`SELECT count(*)::text FROM messages WHERE conversation_id = $1`, e.chat); got != "2" {
		t.Errorf("%s messages left in the deleted agent's chat, want its thread and reply", got)
	}
	if got := e.scalar(`SELECT concat_ws('|', conversation_id, thread_id) FROM runs WHERE id = $1`, run); got != e.chat+"|"+thread {
		t.Errorf("the run's place after the delete = %s, want its chat and thread", got)
	}
	if got := e.scalar(`SELECT concat_ws('|', name, (deleted_at IS NOT NULL)::text) FROM agents WHERE id = $1`, e.agent); got != "Latency watcher|true" {
		t.Errorf("the deleted agent's row = %s, want its name, marked deleted", got)
	}
	if got := e.scalar(`SELECT count(*)::text FROM agent_triggers WHERE agent_id = $1`, e.agent); got != "0" {
		t.Errorf("%s triggers outlived the agent", got)
	}
}

func TestDeletingAnAgentLetsGoOfThePrivateChatsAndThreadsThatFollowedIt(t *testing.T) {
	e := newThreadsEnv(t)
	private := e.scalar(`INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, owner_kind, owner_id, responder_id)
VALUES ($1, 'agent', $2, 'private', 'user', $3, $2) RETURNING id::text`, workspace.DefaultID, e.agent, e.users["Ed"].ID)
	shared := e.scalar(`INSERT INTO conversations (workspace_id, subject_kind, visibility) VALUES ($1, 'home', 'shared') RETURNING id::text`, workspace.DefaultID)
	followed := e.scalar(`INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body, agent_id)
VALUES ($1, $2, 'message', 'user', $3, 'Ed', 'why?', $4) RETURNING id::text`, workspace.DefaultID, shared, e.users["Ed"].ID, e.agent)
	if err := e.service.Delete(t.Context(), e.users["Ed"], e.id(Agent{ID: e.agent})); err != nil {
		t.Fatal(err)
	}
	if got := e.scalar(`SELECT concat_ws('|', coalesce(agent_id::text, '-'), coalesce(responder_id::text, '-')) FROM conversations WHERE id = $1`, private); got != "-|-" {
		t.Errorf("the private chat about the agent = %s, want it unlinked", got)
	}
	if got := e.scalar(`SELECT coalesce(agent_id::text, '-') FROM conversations WHERE id = $1`, e.chat); got != e.agent {
		t.Errorf("the agent's own chat = %s, want it still the agent's", got)
	}
	if got := e.scalar(`SELECT coalesce(agent_id::text, '-') FROM messages WHERE id = $1`, followed); got != "-" {
		t.Errorf("the thread that followed the agent still follows %s", got)
	}
}
