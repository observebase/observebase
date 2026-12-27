package transcript

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders/foldertest"
)

func texts(ds []Digest) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.Text
	}
	return out
}

func parse(t *testing.T, id string) pgtype.UUID {
	t.Helper()
	out, err := db.ParseUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAPrivateHomeChatSeesNoOtherChat(t *testing.T) {
	e := newCauseEnv(t)
	var home, other string
	mustScan(t, e.d, &home, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', gen_random_uuid()) RETURNING id::text`, workspaceID)
	mustScan(t, e.d, &other, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', gen_random_uuid()) RETURNING id::text`, workspaceID)
	e.postIn(t, home, chatMessage{kind: "message", body: "mine", at: at(0), digest: `{"v":1,"root":"mine"}`})
	e.postIn(t, other, chatMessage{kind: "message", body: "theirs", at: at(0), digest: `{"v":1,"root":"theirs"}`})
	siblings, err := ReadSiblings(t.Context(), e.d.Queries(), SiblingRequest{Place: PlaceRequest{ConversationID: parse(t, home), Before: at(5)}})
	if err != nil || siblings == nil || len(siblings) != 0 {
		t.Errorf("siblings = %#v, %v, want none", siblings, err)
	}
}

func TestADashboardRunSeesTheOpenThreadsOfItsDiscussion(t *testing.T) {
	e := newCauseEnv(t)
	folder := foldertest.Open(t, e.d, "Checkout")
	var dashboard, shared, private string
	mustScan(t, e.d, &dashboard, `INSERT INTO dashboards (workspace_id, folder_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
VALUES ($1, $2, 'Checkout', 1, 'user', gen_random_uuid(), 'Ada', 'direct') RETURNING id::text`, workspaceID, folder)
	mustScan(t, e.d, &shared, `INSERT INTO conversations (workspace_id, subject_kind, dashboard_id, visibility) VALUES ($1, 'dashboard', $2, 'shared') RETURNING id::text`, workspaceID, dashboard)
	mustScan(t, e.d, &private, `INSERT INTO conversations (workspace_id, subject_kind, dashboard_id, visibility, owner_kind, owner_id) VALUES ($1, 'dashboard', $2, 'private', 'user', gen_random_uuid()) RETURNING id::text`, workspaceID, dashboard)
	for i := range openThreads + 2 {
		e.postIn(t, shared, chatMessage{kind: "message", body: fmt.Sprintf("open %d", i), at: at(i), digest: fmt.Sprintf(`{"v":1,"root":"open %d"}`, i)})
	}
	resolved := e.postIn(t, shared, chatMessage{kind: "message", body: "resolved", at: at(20), digest: `{"v":1,"root":"resolved"}`})
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE messages SET resolved_at = now(), resolved_by_kind = 'user', resolved_by_id = gen_random_uuid(), resolved_by_name = 'Ada' WHERE id = $1`, resolved.String()); err != nil {
		t.Fatal(err)
	}
	e.postIn(t, shared, chatMessage{kind: "message", body: "a bare discussion message", at: at(21)})
	replied := e.postIn(t, shared, chatMessage{kind: "message", body: "replied, no digest yet", at: at(22)})
	e.postIn(t, shared, chatMessage{kind: "message", body: "a reply", thread: replied.String(), at: at(23)})
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE messages SET last_reply_at = $1 WHERE id = $2`, at(23), replied.String()); err != nil {
		t.Fatal(err)
	}
	own := e.postIn(t, shared, chatMessage{kind: "message", body: "the run's own thread", at: at(24), digest: `{"v":1,"root":"own"}`})
	e.postIn(t, shared, chatMessage{kind: "message", body: "after", at: at(40), digest: `{"v":1,"root":"after"}`})

	siblings, err := ReadSiblings(t.Context(), e.d.Queries(), SiblingRequest{Place: PlaceRequest{ConversationID: parse(t, shared), ThreadID: own, Before: at(30)}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"open 3", "open 4", "open 5", "open 6", "open 7", "open 8", "open 9", "open 10", "open 11", "replied, no digest yet"}
	if fmt.Sprint(texts(siblings)) != fmt.Sprint(want) {
		t.Errorf("siblings = %v, want %v", texts(siblings), want)
	}
	fromPrivate, err := ReadSiblings(t.Context(), e.d.Queries(), SiblingRequest{Place: PlaceRequest{ConversationID: parse(t, private), Before: at(30)}})
	if err != nil || len(fromPrivate) != openThreads || fromPrivate[openThreads-1].Text != "own" {
		t.Errorf("a private chat on the dashboard sees %v, %v, want the discussion's open threads", texts(fromPrivate), err)
	}
}

func TestACustomAgentRunSeesItsLastFiveWakesAndEarlierWakesOfItsTrigger(t *testing.T) {
	e := newCauseEnv(t)
	var other string
	mustScan(t, e.d, &other, `INSERT INTO agent_triggers (workspace_id, agent_id, kind, filter) VALUES ($1, $2, 'schedule', '{}') RETURNING id::text`, workspaceID, e.agent)
	wake := func(trigger, body string, minute int) pgtype.UUID {
		id := e.post(t, chatMessage{kind: "wake", body: body, at: at(minute)})
		if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `INSERT INTO agent_trigger_firings (workspace_id, agent_id, trigger_id, trigger_kind, fired_at, outcome, summary, hop, message_id)
VALUES ($1, $2, $3, 'rule', $4, 'woke', $5, 0, $6)`, workspaceID, e.agent, trigger, at(minute), body, id.String()); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for i := range 8 {
		wake(e.trigger, fmt.Sprintf("rule %d", i), i)
	}
	for i := range 6 {
		wake(other, fmt.Sprintf("schedule %d", i), 10+i)
	}
	e.post(t, chatMessage{kind: "system", body: "Run now by Ada", at: at(16)})
	own := wake(e.trigger, "rule now", 17)
	e.react(t, own, "👍")

	siblings, err := ReadSiblings(t.Context(), e.d.Queries(), SiblingRequest{Place: PlaceRequest{ConversationID: e.conversationID(t), ThreadID: own, CauseID: own, Before: at(17)}, TriggerID: parse(t, e.trigger)})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"rule 3", "rule 4", "rule 5", "rule 6", "rule 7", "schedule 1", "schedule 2", "schedule 3", "schedule 4", "schedule 5"}
	if fmt.Sprint(texts(siblings)) != fmt.Sprint(want) {
		t.Errorf("siblings = %v, want %v", texts(siblings), want)
	}

	runNow, err := ReadSiblings(t.Context(), e.d.Queries(), SiblingRequest{Place: PlaceRequest{ConversationID: e.conversationID(t), Before: at(3)}})
	if err != nil || fmt.Sprint(texts(runNow)) != fmt.Sprint([]string{"rule 0", "rule 1", "rule 2", "rule 3"}) {
		t.Errorf("a Run now sees %v, %v, want the wakes before it", texts(runNow), err)
	}
}

type failingSiblingReads struct {
	NoteReads
	kind    string
	fail    string
	private bool
}

func (f failingSiblingReads) GetAgentNotebook(context.Context, pgtype.UUID) (dbsqlc.GetAgentNotebookRow, error) {
	return dbsqlc.GetAgentNotebookRow{}, errRead
}

func (f failingSiblingReads) GetSiblingChat(context.Context, pgtype.UUID) (dbsqlc.GetSiblingChatRow, error) {
	switch f.fail {
	case "chat":
		return dbsqlc.GetSiblingChatRow{}, errRead
	case "gone":
		return dbsqlc.GetSiblingChatRow{}, pgx.ErrNoRows
	}
	return dbsqlc.GetSiblingChatRow{SubjectKind: f.kind, Private: f.private, SharedID: pgtype.UUID{Bytes: [16]byte{9}, Valid: true}}, nil
}

func (f failingSiblingReads) ListOpenThreadDigests(context.Context, dbsqlc.ListOpenThreadDigestsParams) ([]dbsqlc.ListOpenThreadDigestsRow, error) {
	return nil, errRead
}

func (f failingSiblingReads) ListWakeDigests(context.Context, dbsqlc.ListWakeDigestsParams) ([]dbsqlc.ListWakeDigestsRow, error) {
	if f.fail == "wakes" {
		return nil, errRead
	}
	return nil, nil
}

func (f failingSiblingReads) ListTriggerWakeDigests(context.Context, dbsqlc.ListTriggerWakeDigestsParams) ([]dbsqlc.ListTriggerWakeDigestsRow, error) {
	return nil, errRead
}

func TestAFailedReadOfTheSiblingsIsAnError(t *testing.T) {
	t.Parallel()
	place := PlaceRequest{ConversationID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, Before: t0}
	trigger := pgtype.UUID{Bytes: [16]byte{3}, Valid: true}
	for _, f := range []failingSiblingReads{{fail: "chat"}, {kind: "dashboard"}, {kind: "agent", fail: "wakes"}, {kind: "agent"}, {kind: "agent", private: true}} {
		if _, err := ReadSiblings(t.Context(), f, SiblingRequest{Place: place, TriggerID: trigger}); !errors.Is(err, errRead) {
			t.Errorf("%+v: error = %v", f, err)
		}
	}
	if got, err := ReadSiblings(t.Context(), failingSiblingReads{fail: "gone"}, SiblingRequest{Place: place}); err != nil || len(got) != 0 {
		t.Errorf("a gone chat = %v, %v, want none", got, err)
	}
	if got, err := ReadSiblings(t.Context(), failingSiblingReads{}, SiblingRequest{}); err != nil || got == nil || len(got) != 0 {
		t.Errorf("no chat = %#v, %v, want an empty list", got, err)
	}
	if _, err := ReadSiblings(t.Context(), failingSiblingReads{}, SiblingRequest{Place: PlaceRequest{ConversationID: place.ConversationID}}); !errors.Is(err, ErrNoCutoff) {
		t.Errorf("no cutoff = %v, want ErrNoCutoff", err)
	}
}

func TestTheEarlierWakesOfATriggerKeepTiesSkipRefusalsAndRepeatNoWake(t *testing.T) {
	e := newCauseEnv(t)
	wake := func(body string, minute int, id string) {
		m := e.post(t, chatMessage{kind: "wake", body: body, at: at(minute)})
		if id != "" {
			if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE messages SET id = $1 WHERE id = $2`, id, m.String()); err != nil {
				t.Fatal(err)
			}
			m = parse(t, id)
		}
		if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `INSERT INTO agent_trigger_firings (workspace_id, agent_id, trigger_id, trigger_kind, fired_at, outcome, summary, hop, message_id)
VALUES ($1, $2, $3, 'rule', $4, 'woke', $5, 0, $6)`, workspaceID, e.agent, e.trigger, at(minute), body, m.String()); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(minute int) {
		if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `INSERT INTO agent_trigger_firings (workspace_id, agent_id, trigger_id, trigger_kind, fired_at, outcome, summary, hop)
VALUES ($1, $2, $3, 'rule', $4, 'refused', 'refused', 0)`, workspaceID, e.agent, e.trigger, at(minute)); err != nil {
			t.Fatal(err)
		}
	}
	trigger := parse(t, e.trigger)
	wake("older", 0, "")
	wake("tied, sorts first", 1, "00000000-0000-4000-8000-000000000001")
	wake("tied, sorts last", 1, "ffffffff-0000-4000-8000-000000000001")
	refused(2)
	for i := range 4 {
		wake(fmt.Sprintf("recent %d", i), 3+i, "")
	}
	refused(8)

	few, err := ReadSiblings(t.Context(), e.d.Queries(), SiblingRequest{Place: PlaceRequest{ConversationID: e.conversationID(t), Before: at(1)}, TriggerID: trigger})
	if err != nil || fmt.Sprint(texts(few)) != fmt.Sprint([]string{"older", "tied, sorts first", "tied, sorts last"}) {
		t.Errorf("with fewer than five wakes = %v, %v, want each wake once", texts(few), err)
	}
	all, err := ReadSiblings(t.Context(), e.d.Queries(), SiblingRequest{Place: PlaceRequest{ConversationID: e.conversationID(t), Before: at(9)}, TriggerID: trigger})
	want := []string{"older", "tied, sorts first", "tied, sorts last", "recent 0", "recent 1", "recent 2", "recent 3"}
	if err != nil || fmt.Sprint(texts(all)) != fmt.Sprint(want) {
		t.Errorf("siblings = %v, %v, want %v", texts(all), err, want)
	}
}

func TestADashboardRunSeesOnlyItsOwnDashboardsDiscussion(t *testing.T) {
	e := newCauseEnv(t)
	folder := foldertest.Open(t, e.d, "Checkout")
	discussion := func(title string) string {
		var dashboard, shared string
		mustScan(t, e.d, &dashboard, `INSERT INTO dashboards (workspace_id, folder_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
VALUES ($1, $2, $3, 1, 'user', gen_random_uuid(), 'Ada', 'direct') RETURNING id::text`, workspaceID, folder, title)
		mustScan(t, e.d, &shared, `INSERT INTO conversations (workspace_id, subject_kind, dashboard_id, visibility) VALUES ($1, 'dashboard', $2, 'shared') RETURNING id::text`, workspaceID, dashboard)
		e.postIn(t, shared, chatMessage{kind: "message", body: title, at: at(0), digest: fmt.Sprintf(`{"v":1,"root":%q}`, title)})
		return shared
	}
	checkout := discussion("Checkout")
	discussion("Payments")
	got, err := ReadSiblings(t.Context(), e.d.Queries(), SiblingRequest{Place: PlaceRequest{ConversationID: parse(t, checkout), Before: at(5)}})
	if err != nil || fmt.Sprint(texts(got)) != "[Checkout]" {
		t.Errorf("siblings = %v, %v, want only the Checkout discussion", texts(got), err)
	}
}
