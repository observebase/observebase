package studio

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func (e *env) record(as string, agent *Agent, body string) string {
	e.t.Helper()
	d := NewDraft{Body: json.RawMessage(body)}
	if agent != nil {
		d.AgentID, d.BaseVersion = e.id(*agent), agent.Version
	}
	id, err := e.service.RecordDraft(e.t.Context(), e.users[as], d)
	if err != nil {
		e.t.Fatalf("record a draft: %v", err)
	}
	e.scalar(`UPDATE runs SET usage = '{"model_calls": 2, "cost_usd": 0.25}' WHERE id = $1 RETURNING kind`, id)
	return id
}

func (e *env) readDraft(as, runID string) (StoredDraft, error) {
	e.t.Helper()
	var id pgtype.UUID
	if err := id.Scan(runID); err != nil {
		e.t.Fatal(err)
	}
	return e.service.ReadDraft(e.t.Context(), e.users[as], id)
}

func TestADraftIsKeptOnAHiddenRunThatOnlyItsDrafterReads(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	id := e.record("Ed", &agent, `{"agent":{"number":1}}`)

	if got := e.scalar(`SELECT kind || '/' || origin || '/' || state || '/' || requested_by_name FROM runs WHERE id = $1`, id); got != "draft/system/succeeded/Ed" {
		t.Errorf("the draft run is %s, want a finished system run of kind draft by Ed", got)
	}
	if got := e.scalar(`SELECT count(*)::text FROM run_drafts WHERE run_id = $1 AND kind = 'agent' AND agent_id = $2 AND base_version = $3`, id, agent.ID, agent.Version); got != "1" {
		t.Errorf("%s draft outputs point at the agent, want 1", got)
	}
	if got := e.scalar(`SELECT count(*)::text FROM messages WHERE run_id = $1 OR conversation_id IN (SELECT conversation_id FROM runs WHERE id = $1)`, id); got != "0" {
		t.Errorf("the draft made %s chat messages, want none", got)
	}
	read, err := e.readDraft("Ed", id)
	if err != nil || read.AgentID != agent.ID || read.BaseVersion != agent.Version || string(read.Body) != `{"agent": {"number": 1}}` {
		t.Errorf("read back %+v, %v", read, err)
	}
	for _, who := range []string{"Eve", "Ada", "Vic"} {
		if _, err := e.readDraft(who, id); !errors.Is(err, ErrDraftNotFound) {
			t.Errorf("%s read Ed's draft: %v, want not found", who, err)
		}
	}
}

func TestADraftOfANewAgentPointsAtNoAgentAndANoneSuchAgentIsRefused(t *testing.T) {
	e := newEnv(t)
	id := e.record("Ed", nil, `{"agent":{"number":1}}`)
	read, err := e.readDraft("Ed", id)
	if err != nil || read.AgentID != "" || read.BaseVersion != 0 {
		t.Errorf("a draft of a new agent read back as %+v, %v", read, err)
	}
	var gone pgtype.UUID
	if err := gone.Scan("00000000-0000-0000-0000-000000000009"); err != nil {
		t.Fatal(err)
	}
	_, err = e.service.RecordDraft(t.Context(), e.users["Ed"], NewDraft{AgentID: gone, BaseVersion: 1, Body: json.RawMessage(`{"agent":{}}`)})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("a draft of an agent that is gone: %v, want not found", err)
	}
	if got := e.scalar(`SELECT count(*)::text FROM runs WHERE kind = 'draft'`); got != "1" {
		t.Errorf("%s draft runs, want only the first", got)
	}
}

func TestAnEditOfADraftThatChangedMeanwhileIsRefused(t *testing.T) {
	e := newEnv(t)
	id := e.record("Ed", nil, `{"agent":{"number":1}}`)
	first, err := e.readDraft("Ed", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.service.WriteDraft(t.Context(), first, json.RawMessage(`{"agent":{"number":2}}`)); err != nil {
		t.Fatalf("the first write: %v", err)
	}
	err = e.service.WriteDraft(t.Context(), first, json.RawMessage(`{"agent":{"number":3}}`))
	wantInvalid(t, err, CodeDraftChanged)
	read, err := e.readDraft("Ed", id)
	if err != nil || string(read.Body) != `{"agent": {"number": 2}}` {
		t.Errorf("the draft after a refused write is %s, %v, want the first write", read.Body, err)
	}
}

func TestADraftIsDeletedWithItsAgentButItsSpendStays(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	other := e.create("Ed", basic("Payments"))
	mine := e.record("Ed", &agent, `{"agent":{"number":1}}`)
	theirs := e.record("Ed", &other, `{"agent":{"number":1}}`)
	fresh := e.record("Ed", nil, `{"agent":{"number":1}}`)

	since := pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}
	before, err := e.d.DB.Queries().BuiltinSpendSince(t.Context(), since)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.service.Delete(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.readDraft("Ed", mine); !errors.Is(err, ErrDraftNotFound) {
		t.Errorf("the deleted agent's draft: %v, want gone", err)
	}
	for name, id := range map[string]string{"another agent's": theirs, "a new agent's": fresh} {
		if _, err := e.readDraft("Ed", id); err != nil {
			t.Errorf("%s draft after the delete: %v, want kept", name, err)
		}
	}
	if got := e.scalar(`SELECT count(*)::text FROM runs WHERE kind = 'draft'`); got != "3" {
		t.Errorf("%s draft runs after the delete, want all 3 kept for the spend", got)
	}
	if after, err := e.d.DB.Queries().BuiltinSpendSince(t.Context(), since); err != nil || after != before || before == 0 {
		t.Errorf("the built-in spend went from %v to %v, %v, want the deleted agent's draft usage kept", before, after, err)
	}
}

func TestADraftsUsageCountsTowardTheBuiltInSpendAndItsRunIsNotCounted(t *testing.T) {
	e := newEnv(t)
	e.record("Ed", nil, `{"agent":{"number":1}}`)
	e.record("Eve", nil, `{"agent":{"number":1}}`)

	spent, err := e.d.DB.Queries().BuiltinSpendSince(t.Context(), pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true})
	if err != nil || spent != 0.5 {
		t.Errorf("the built-in spend is %v, %v, want 0.5 from the two drafts", spent, err)
	}
	if got := e.scalar(`SELECT count(*)::text FROM runs WHERE intent <> 'suggest' AND origin <> 'system'`); got != "0" {
		t.Errorf("%s runs would be listed, want no draft run in any run list", got)
	}
	started, err := e.d.DB.Queries().CountBuiltinRunsStartedSince(t.Context(), pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true})
	if err != nil || started != 0 {
		t.Errorf("runs started = %d, %v, want drafts left out of the count", started, err)
	}
}

func TestAProposalMovesWhoIsToldAndTheModelOnlyWhenTheyAreSent(t *testing.T) {
	e := newTriggerEnv(t)
	start := basic("Checkout")
	start.TellUserIDs = []pgtype.UUID{e.userID("Ed")}
	agent := e.create("Ed", start)
	base, err := e.service.ChangeBase(t.Context(), e.users["Ed"], e.id(agent))
	if err != nil {
		t.Fatal(err)
	}

	if p := base.Propose(basic("Checkout")); !p.Change.Empty() {
		t.Errorf("a definition that says nothing about tell and model proposed %+v", p)
	}
	same := basic("Checkout")
	same.TellUserIDs, same.TellTeamIDs = []pgtype.UUID{e.userID("Ed")}, []pgtype.UUID{}
	if p := base.Propose(same); !p.Change.Empty() {
		t.Errorf("the same tell proposed %+v", p)
	}

	wanted := basic("Checkout")
	wanted.TellUserIDs = []pgtype.UUID{e.userID("Eve"), e.userID("Ed")}
	model, effort := " gpt-test ", "low"
	wanted.Model, wanted.Effort = &model, &effort
	p := base.Propose(wanted)
	if !slices.Equal(p.Fields, []string{"tell", "model"}) || p.Change.Patch.TellUserIDs == nil || p.Change.Patch.TellTeamIDs != nil ||
		p.Change.Patch.Model == nil || *p.Change.Patch.Model != "gpt-test" || p.Change.Patch.Effort == nil || *p.Change.Patch.Effort != "low" {
		t.Fatalf("proposal %+v", p)
	}
	got, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), p.Change)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 2 || len(got.Tell.Users) != 2 || got.Model == nil || *got.Model != "gpt-test" || got.Effort == nil || *got.Effort != "low" {
		t.Errorf("applied %+v", got)
	}

	after, err := e.service.ChangeBase(t.Context(), e.users["Ed"], e.id(agent))
	if err != nil {
		t.Fatal(err)
	}
	cleared := wanted
	empty := ""
	cleared.Model, cleared.Effort = &empty, &empty
	p = after.Propose(cleared)
	if !slices.Equal(p.Fields, []string{"model"}) || p.Change.Patch.Model == nil || *p.Change.Patch.Model != "" {
		t.Errorf("clearing the model proposed %+v", p)
	}
}

func TestCheckForRefusesAUserOrTeamToTellThatDoesNotExist(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	var stranger pgtype.UUID
	if err := stranger.Scan("00000000-0000-0000-0000-0000000000aa"); err != nil {
		t.Fatal(err)
	}
	in := basic("Checkout")
	in.TellUserIDs = []pgtype.UUID{stranger}
	wantInvalid(t, e.service.CheckFor(t.Context(), e.users["Ed"], e.id(agent), in), CodeInvalid)
	in.TellUserIDs = []pgtype.UUID{e.userID("Eve")}
	if err := e.service.CheckFor(t.Context(), e.users["Ed"], e.id(agent), in); err != nil {
		t.Errorf("telling a user who exists: %v", err)
	}
}
