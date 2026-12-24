package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
)

func TestARuleSummaryKeepsItsValueApart(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, trigger, value string }{
		{"p99_latency for checkout > 800 (now 1.2)", "p99_latency for checkout > 800", "1.2"},
		{"scheduled every 5 minutes", "scheduled every 5 minutes", ""},
		{"dashboard.updated on dashboard d1", "dashboard.updated on dashboard d1", ""},
		{"a (now 1) and (now 2)", "a (now 1) and", "2"},
		{"unclosed (now 3", "unclosed (now 3", ""},
	}
	for _, c := range cases {
		if trigger, value := splitRuleSummary(c.in); trigger != c.trigger || value != c.value {
			t.Errorf("splitRuleSummary(%q) = %q, %q, want %q, %q", c.in, trigger, value, c.trigger, c.value)
		}
	}
}

func TestAPointerSeparatesTheBlockFromTheRestOfTheAnchor(t *testing.T) {
	t.Parallel()
	req := CauseRequest{ObservationID: "obs1", ThreadAsk: true}

	p := pointerOf(json.RawMessage(`{"block_id":"b1"}`), req)
	if p.BlockID == nil || *p.BlockID != "b1" || p.Anchor != nil || p.ObservationID == nil || *p.ObservationID != "obs1" || !p.ThreadAsk {
		t.Errorf("a block anchor = %+v", p)
	}
	p = pointerOf(json.RawMessage(`{"kind":"point","pos":{"x":0.5,"y":0.5},"panel_id":"latency","annotation_id":"a1"}`), CauseRequest{})
	if p.BlockID != nil || p.ObservationID != nil || p.ThreadAsk || string(p.Anchor) != `{"kind":"point","pos":{"x":0.5,"y":0.5}}` {
		t.Errorf("a panel anchor keeps the ids of the objects it sits on = %+v", p)
	}
	if p := pointerOf(json.RawMessage(`{"panel_id":"rps"}`), CauseRequest{}); p.Anchor != nil {
		t.Errorf("a thread on a panel and nothing finer has no anchor for the harness to read = %s", p.Anchor)
	}
	if p := pointerOf(nil, CauseRequest{}); p.Anchor != nil || p.BlockID != nil {
		t.Errorf("no anchor = %+v", p)
	}
}

type causeEnv struct {
	d            *dbtest.Database
	agent        string
	conversation string
	trigger      string
}

func newCauseEnv(t *testing.T) *causeEnv {
	t.Helper()
	d := dbtest.New(t)
	e := &causeEnv{d: d}
	folder := foldertest.Open(t, d, "Payments")
	mustScan(t, d, &e.agent, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, folder_ids, datasource_uids, cost_cap_usd, kind)
VALUES ($1, 'Latency watcher', 'user', gen_random_uuid(), 'Find the first service that moved.', ARRAY[$2::uuid], ARRAY['prom'], 5, 'custom') RETURNING id::text`, workspaceID, folder)
	mustScan(t, d, &e.conversation, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, responder_id) VALUES ($1, 'agent', $2, 'shared', $2) RETURNING id::text`, workspaceID, e.agent)
	mustScan(t, d, &e.trigger, `INSERT INTO agent_triggers (workspace_id, agent_id, kind, filter) VALUES ($1, $2, 'rule', '{}') RETURNING id::text`, workspaceID, e.agent)
	return e
}

func mustScan(t *testing.T, d *dbtest.Database, dest *string, sql string, args ...any) {
	t.Helper()
	if err := d.SQLDB(t).QueryRowContext(t.Context(), sql, args...).Scan(dest); err != nil {
		t.Fatal(err)
	}
}

func (e *causeEnv) message(t *testing.T, kind, body, refs string) pgtype.UUID {
	t.Helper()
	var id string
	mustScan(t, e.d, &id, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body, refs, created_at)
VALUES ($1, $2, $3, 'agent', $4, 'Latency watcher', $5, $6::jsonb, '2026-12-01T10:05:30Z') RETURNING id::text`, workspaceID, e.conversation, kind, e.agent, body, refs)
	out, err := db.ParseUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (e *causeEnv) firing(t *testing.T, summary string, hop int) string {
	t.Helper()
	var id string
	mustScan(t, e.d, &id, `INSERT INTO agent_trigger_firings (workspace_id, agent_id, trigger_id, trigger_kind, fired_at, outcome, summary, hop)
VALUES ($1, $2, $3, 'rule', '2026-12-01T10:05:00Z', 'woke', $4, $5) RETURNING id::text`, workspaceID, e.agent, e.trigger, summary, hop)
	return id
}

func TestAWakesCauseHoldsItsTriggerRuleValueTimeAndHop(t *testing.T) {
	e := newCauseEnv(t)
	firing := e.firing(t, "p99_latency for checkout > 800 (now 1.2)", 2)
	message := e.message(t, "wake", "p99_latency for checkout > 800 (now 1.2)",
		`{"wake":{"firing_id":"`+firing+`","trigger_id":"`+e.trigger+`","trigger_kind":"rule","hop":2}}`)

	cause, err := ReadCause(t.Context(), e.d.Queries(), CauseRequest{MessageID: message})
	if err != nil {
		t.Fatal(err)
	}
	if cause.Kind != "wake" || cause.Message.Kind != "wake" || cause.Message.Author != "Latency watcher" || cause.Message.Body == "" {
		t.Errorf("cause = %+v", cause)
	}
	want := Wake{Trigger: "p99_latency for checkout > 800", Rule: "rule", Value: "1.2", At: time.Date(2026, 12, 1, 10, 5, 0, 0, time.UTC), Hop: 2}
	if cause.Wake == nil || !cause.Wake.At.Equal(want.At) || cause.Wake.Trigger != want.Trigger || cause.Wake.Rule != want.Rule || cause.Wake.Value != want.Value || cause.Wake.Hop != want.Hop {
		t.Errorf("wake = %+v, want %+v", cause.Wake, want)
	}
	if cause.Refs == nil || len(cause.Refs) != 0 {
		t.Errorf("refs = %#v, want an empty list", cause.Refs)
	}
}

func TestAWakeWhoseFiringIsGoneKeepsWhatItsMessageRecorded(t *testing.T) {
	e := newCauseEnv(t)
	firing := e.firing(t, "scheduled every 5 minutes", 0)
	message := e.message(t, "wake", "scheduled every 5 minutes",
		`{"wake":{"firing_id":"`+firing+`","trigger_id":"`+e.trigger+`","trigger_kind":"schedule","hop":1}}`)
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `DELETE FROM agent_trigger_firings WHERE id = $1`, firing); err != nil {
		t.Fatal(err)
	}

	cause, err := ReadCause(t.Context(), e.d.Queries(), CauseRequest{MessageID: message})
	if err != nil {
		t.Fatal(err)
	}
	if cause.Wake == nil || cause.Wake.Trigger != "scheduled every 5 minutes" || cause.Wake.Rule != "schedule" || cause.Wake.Hop != 1 || !cause.Wake.At.Equal(cause.Message.CreatedAt) {
		t.Errorf("wake = %+v", cause.Wake)
	}
}

func TestAStartMessageKeepsItsTypedRefsItsPointerAndTheContinueNote(t *testing.T) {
	e := newCauseEnv(t)
	message := e.message(t, "message", "why did it move?",
		`{"objects":[{"kind":"dashboard","id":"d1","name":"Payroll costs"},{"kind":"time_range","from":"2026-12-01T09:00:00Z","to":"2026-12-01T10:00:00Z"}],"anchor":{"block_id":"b1"},"mentions":[]}`)

	cause, err := ReadCause(t.Context(), e.d.Queries(), CauseRequest{MessageID: message, ObservationID: "obs1", ThreadAsk: true, ContinueNote: "check the deploys"})
	if err != nil {
		t.Fatal(err)
	}
	if cause.Kind != "message" || cause.Wake != nil || cause.ContinueNote != "check the deploys" {
		t.Errorf("cause = %+v", cause)
	}
	if len(cause.Refs) != 2 || cause.Refs[0].Kind != "dashboard" || cause.Refs[0].ID != "d1" || cause.Refs[0].Name != "" || cause.Refs[1].From != "2026-12-01T09:00:00Z" {
		t.Errorf("refs = %+v", cause.Refs)
	}
	if cause.Pointer.BlockID == nil || *cause.Pointer.BlockID != "b1" || cause.Pointer.ObservationID == nil || !cause.Pointer.ThreadAsk {
		t.Errorf("pointer = %+v", cause.Pointer)
	}
}

func TestASystemRootIsACauseWithNoWake(t *testing.T) {
	e := newCauseEnv(t)
	message := e.message(t, "system", "Run now by Dana Rao", `{}`)

	cause, err := ReadCause(t.Context(), e.d.Queries(), CauseRequest{MessageID: message})
	if err != nil || cause.Kind != "system" || cause.Wake != nil || cause.Message.Body != "Run now by Dana Rao" {
		t.Errorf("cause = %+v, %v", cause, err)
	}
}

func TestTheDefinitionOfACustomAgentIsReadFromItsRow(t *testing.T) {
	e := newCauseEnv(t)
	id, err := db.ParseUUID(e.agent)
	if err != nil {
		t.Fatal(err)
	}

	def, left, err := ReadDefinition(t.Context(), e.d.Queries(), id, "", nil, objects.Reader{})
	if err != nil || left != 0 {
		t.Fatalf("definition = %+v, %d, %v", def, left, err)
	}
	want := Definition{Kind: KindCustomAgent, Name: "Latency watcher", Instructions: "Find the first service that moved.", Scope: "Reads the folder Payments and the datasource prom."}
	if def != want {
		t.Errorf("definition = %+v, want %+v", def, want)
	}

	var admins string
	mustScan(t, e.d, &admins, `UPDATE folders SET admins_only = true WHERE title = 'Payments' RETURNING id::text`)
	for _, reader := range []objects.Reader{{InRun: true, ReadsAdmins: true}, {InRun: true}, {InRun: true, Everyone: true}, {InRun: true, Everyone: true, ReadsAdmins: true}} {
		def, left, err = ReadDefinition(t.Context(), e.d.Queries(), id, "", nil, reader)
		if err != nil || left != 1 || def.Scope != "Reads the datasource prom." {
			t.Errorf("an admins-only folder for %+v: %+v, %d, %v", reader, def, left, err)
		}
	}
}

func (e *causeEnv) agentRow(t *testing.T, sql string, args ...any) pgtype.UUID {
	t.Helper()
	var id string
	mustScan(t, e.d, &id, sql, args...)
	out, err := db.ParseUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheDefinitionOfEveryOtherKindOfAgentCarriesTheScopeItIsGiven(t *testing.T) {
	e := newCauseEnv(t)
	reads := []FolderName{{Name: "Payments"}}
	observer := e.agentRow(t, `SELECT id::text FROM agents WHERE builtin AND owner_id IS NULL AND workspace_id = $1`, workspaceID)
	account := e.agentRow(t, `WITH s AS (INSERT INTO service_accounts (workspace_id, name, takes_runs) VALUES ($1, 'ci-bot', true) RETURNING id)
INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, service_account_id, kind) SELECT $1, 'ci-bot', 'service_account', 1, id, 'service_account' FROM s RETURNING id::text`, workspaceID)

	cases := []struct {
		name  string
		agent pgtype.UUID
		want  Definition
	}{
		{"the observer", observer, Definition{Kind: KindObserver, Name: "Observer", Scope: "Dana Rao can read the folder Payments."}},
		{"a service account", account, Definition{Kind: KindServiceAccount, Name: "ci-bot", Scope: "ci-bot can read the folder Payments."}},
	}
	for _, c := range cases {
		def, left, err := ReadDefinition(t.Context(), e.d.Queries(), c.agent, "Dana Rao", reads, objects.Reader{})
		if err != nil || left != 0 || def != c.want {
			t.Errorf("%s: %+v, %d, %v, want %+v", c.name, def, left, err, c.want)
		}
	}
}

func TestADefinitionOfAnAgentThatIsGoneIsAnError(t *testing.T) {
	e := newCauseEnv(t)
	if _, _, err := ReadDefinition(t.Context(), e.d.Queries(), pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, "", nil, objects.Reader{}); err == nil {
		t.Error("a missing agent was read")
	}
}

func TestACauseOfAMessageThatIsGoneKeepsItsPointerAndBrokenRefsAreAnError(t *testing.T) {
	e := newCauseEnv(t)
	gone, err := ReadCause(t.Context(), e.d.Queries(), CauseRequest{MessageID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, ObservationID: "obs1", ContinueNote: "go on"})
	if err != nil || gone.Message.ID != "" || len(gone.Refs) != 0 || gone.Refs == nil || gone.ContinueNote != "go on" || gone.Pointer.ObservationID == nil {
		t.Errorf("a cause whose start message is gone = %+v, %v", gone, err)
	}
	broken := e.message(t, "message", "hi", `{"objects":"nope"}`)
	if _, err := ReadCause(t.Context(), e.d.Queries(), CauseRequest{MessageID: broken}); err == nil {
		t.Error("refs of the wrong shape were read")
	}
	badFiring := e.message(t, "wake", "woken", `{"wake":{"firing_id":"not-a-uuid","trigger_kind":"event","hop":0}}`)
	cause, err := ReadCause(t.Context(), e.d.Queries(), CauseRequest{MessageID: badFiring})
	if err != nil || cause.Wake == nil || cause.Wake.Rule != "event" || cause.Wake.Trigger != "woken" {
		t.Errorf("a wake with an unreadable firing id = %+v, %v", cause.Wake, err)
	}
}

func TestAnAnchorThatIsNotAnObjectIsKeptWhole(t *testing.T) {
	t.Parallel()
	if p := pointerOf(json.RawMessage(`[1,2]`), CauseRequest{}); string(p.Anchor) != `[1,2]` || p.BlockID != nil {
		t.Errorf("pointer = %+v", p)
	}
}

type fakeReads struct {
	agent   dbsqlc.GetDefinitionAgentRow
	folders error
	firing  error
	message dbsqlc.GetCauseMessageRow
	read    error
}

func (f fakeReads) GetDefinitionAgent(context.Context, pgtype.UUID) (dbsqlc.GetDefinitionAgentRow, error) {
	return f.agent, nil
}

func (f fakeReads) ListFolderNamesByID(context.Context, []pgtype.UUID) ([]dbsqlc.ListFolderNamesByIDRow, error) {
	return nil, f.folders
}

func (f fakeReads) GetCauseMessage(context.Context, pgtype.UUID) (dbsqlc.GetCauseMessageRow, error) {
	return f.message, f.read
}

func (f fakeReads) GetWakeFiring(context.Context, pgtype.UUID) (dbsqlc.GetWakeFiringRow, error) {
	return dbsqlc.GetWakeFiringRow{}, f.firing
}

func TestExternalAndConnectedAgentsAreNamedByTheKindTheyAre(t *testing.T) {
	t.Parallel()
	for kind, want := range map[string]string{"a2a": KindExternalAgent, "mcp": KindConnectedAgent} {
		f := fakeReads{agent: dbsqlc.GetDefinitionAgentRow{Name: "Remote", Kind: kind}}
		def, _, err := ReadDefinition(t.Context(), f, pgtype.UUID{}, "Dana Rao", []FolderName{{Name: "Payments"}}, objects.Reader{})
		if err != nil || def.Kind != want || def.Scope != "Dana Rao can read the folder Payments." {
			t.Errorf("%s: %+v, %v", kind, def, err)
		}
	}
}

func TestAFailingFolderReadFailsTheDefinition(t *testing.T) {
	t.Parallel()
	f := fakeReads{agent: dbsqlc.GetDefinitionAgentRow{Kind: "custom"}, folders: errors.New("down")}
	if _, _, err := ReadDefinition(t.Context(), f, pgtype.UUID{}, "", nil, objects.Reader{}); err == nil {
		t.Error("a failing folder read was swallowed")
	}
}

func TestAWakeWithNoFiringKeepsWhatItsMessageRecordedAndAFailingFiringReadFails(t *testing.T) {
	t.Parallel()
	message := dbsqlc.GetCauseMessageRow{Kind: "wake", Body: "woken", Refs: []byte(`{"wake":{"trigger_kind":"event","hop":1}}`)}

	cause, err := ReadCause(t.Context(), fakeReads{message: message}, CauseRequest{})
	if err != nil || cause.Wake == nil || cause.Wake.Rule != "event" || cause.Wake.Hop != 1 || cause.Wake.Trigger != "woken" {
		t.Errorf("a wake with no firing = %+v, %v", cause.Wake, err)
	}

	message.Refs = []byte(`{"wake":{"firing_id":"00000000-0000-4000-8000-000000000001","trigger_kind":"event"}}`)
	if _, err := ReadCause(t.Context(), fakeReads{message: message, firing: errors.New("down")}, CauseRequest{}); err == nil {
		t.Error("a failing firing read was swallowed")
	}
	if _, err := ReadCause(t.Context(), fakeReads{read: errors.New("down")}, CauseRequest{}); err == nil {
		t.Error("a failing start message read was swallowed")
	}
}
