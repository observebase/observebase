package observations_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

type editedJSON struct {
	Blocks    []blockJSON       `json:"blocks"`
	IDs       map[string]string `json:"ids"`
	UpdatedAt string            `json:"updated_at"`
}

func (w *world) sendEdits(t *testing.T, as, observation, layout string, changes ...string) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"changes":[` + strings.Join(changes, ",") + `]`
	if layout != "" {
		body += `,"layout":[` + layout + `]`
	}
	return w.api.do(t, as, http.MethodPost, "/api/v1/observations/"+observation+"/edits", body+`}`)
}

func (w *world) edits(t *testing.T, as, observation string, changes ...string) editedJSON {
	t.Helper()
	rec := w.sendEdits(t, as, observation, "", changes...)
	wantStatus(t, rec, http.StatusOK)
	return decode[editedJSON](t, rec)
}

func updating(b blockJSON, markdown string) string {
	return fmt.Sprintf(`{"action":"update","id":%q,"version":%d,"body":{"markdown":%q}}`, b.ID, b.Version, markdown)
}

func removing(b blockJSON) string {
	return fmt.Sprintf(`{"action":"remove","id":%q,"version":%d}`, b.ID, b.Version)
}

func addingText(temp, after, markdown string) string {
	return fmt.Sprintf(`{"action":"add","temp_id":%q,"after":%q,"kind":"text","body":{"markdown":%q}}`, temp, after, markdown)
}

func addingPanel(temp, after string) string {
	return fmt.Sprintf(`{"action":"add","temp_id":%q,"after":%q,"kind":"panel","width":"half","height":300,"body":{"panel":%s}}`, temp, after, errorsPanel)
}

func wantRefusedChange(t *testing.T, rec *httptest.ResponseRecorder, index any, status int, code, message string) {
	t.Helper()
	wantError(t, rec, status, code, message)
	if got := decode[map[string]any](t, rec)["change"]; fmt.Sprint(got) != fmt.Sprint(index) {
		t.Errorf("the refused change = %v, want %v: %s", got, index, rec.Body)
	}
}

func TestTextBlocksAreJoinedAndSplitInOneCall(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Page", textBlock("one"), textBlock("two"), panelBlock(errorsPanel))
	blocks := w.blocks(t, "ed", o.ID)

	joined := w.edits(t, "ed", o.ID, updating(blocks[0], "one two"), removing(blocks[1]))
	if kinds(joined.Blocks) != "one two@0" || joined.Blocks[0].Version != 2 || len(joined.IDs) != 0 {
		t.Errorf("the join answers %+v", joined)
	}
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "one two@0,panel@1" {
		t.Errorf("after the join = %s", got)
	}
	if read := w.history(t, "ed", o.ID, "").UpdatedAt; read != joined.UpdatedAt {
		t.Errorf("updated_at = %s, want %s", joined.UpdatedAt, read)
	}

	first := joined.Blocks[0].ID
	rec := w.sendEdits(t, "ed", o.ID, fmt.Sprintf(`{"id":%q},{"id":%q,"width":"half","height":240},{"id":"rest"}`, first, blocks[2].ID),
		updating(joined.Blocks[0], "one"), addingText("rest", first, "two"))
	wantStatus(t, rec, http.StatusOK)
	split := decode[editedJSON](t, rec)
	page := w.blocks(t, "ed", o.ID)
	if kinds(page) != "one@0,panel@1,two@2" || page[2].ID != split.IDs["rest"] || page[1].Width != "half" || *page[1].Height != 240 {
		t.Errorf("a panel dropped into a text gives %+v", page)
	}
	if kinds(split.Blocks) != "one@0,two@2" {
		t.Errorf("the split answers %+v", split)
	}

	added := w.edits(t, "ed", o.ID, updating(page[0], "o"), addingPanel("p", page[0].ID), addingText("t", "p", "ne"),
		`{"action":"add","temp_id":"top","kind":"text","position":0,"body":{"markdown":"top"}}`)
	if kinds(added.Blocks) != "top@0,o@1,panel@2,ne@3" || len(added.IDs) != 3 || added.Blocks[2].Width != "half" {
		t.Errorf("a panel added inside a text answers %+v", added)
	}
}

func TestTypingOverAPanelReplacesItInOneCall(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Page", textBlock("one"), panelBlock(errorsPanel), textBlock("two"), textBlock("three"))
	blocks := w.blocks(t, "ed", o.ID)
	w.edits(t, "ed", o.ID, updating(blocks[0], "typed"), removing(blocks[1]), removing(blocks[2]))
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "typed@0,three@1" {
		t.Errorf("blocks = %s", got)
	}
	events := w.text(t, `SELECT string_agg(type || data::text, '|' ORDER BY seq) FROM activity WHERE target_id = $1 AND seq > (SELECT max(seq) FROM activity WHERE target_id = $1 AND type = 'observation.block_added')`, o.ID)
	if events != `observation.updated{"title": "Page"}` {
		t.Errorf("events = %s", events)
	}
	if data := w.text(t, `SELECT data->>'changed' FROM audit_events WHERE action = 'observation.edit' AND target_id = $1`, o.ID); data != `["remove", "update"]` {
		t.Errorf("the audit trail names %s", data)
	}
	w.edits(t, "ed", o.ID, removing(blocks[3]))
	if last := w.text(t, `SELECT type || ' ' || (data->>'block_id') FROM activity WHERE target_id = $1 ORDER BY seq DESC LIMIT 1`, o.ID); last != "observation.block_removed "+blocks[3].ID {
		t.Errorf("one removal is recorded as %s", last)
	}
}

func TestARefusedChangeUndoesTheWholeCall(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Page", textBlock("one"), textBlock("two"), panelBlock(errorsPanel))
	other := w.create(t, ed, w.general, "Other", textBlock("elsewhere"))
	private := w.create(t, ed, pgtype.UUID{}, "Private")
	blocks := w.blocks(t, "ed", o.ID)
	foreign := w.blocks(t, "ed", other.ID)[0]
	unknown := blockJSON{ID: unknownID, Version: 1}
	stale := blocks[1]
	stale.Version = 7
	good := updating(blocks[0], "changed")
	state := func() string {
		return w.text(t, `SELECT (SELECT count(*) FROM observation_block_versions WHERE observation_id = $1) || ' ' || (SELECT count(*) FROM activity WHERE target_id = $1) || ' ' || (SELECT updated_at FROM observations WHERE id = $1)`, o.ID)
	}
	before := state()

	conflict := w.sendEdits(t, "ed", o.ID, "", good, updating(stale, "x"))
	wantRefusedChange(t, conflict, 1, 409, "version_conflict", "the block changed since you read it")
	if current := decode[struct {
		Current blockJSON `json:"current"`
	}](t, conflict).Current; current.ID != stale.ID || current.Version != 1 || current.Body["markdown"] != "two" {
		t.Errorf("conflict = %s", conflict.Body)
	}
	for _, c := range []struct {
		name, change string
		status       int
		code         string
	}{
		{"a stale removal", removing(stale), 409, "version_conflict"},
		{"an update of another page's block", updating(foreign, "x"), 404, "not_found"},
		{"a removal of another page's block", removing(foreign), 404, "not_found"},
		{"an add after another page's block", addingText("t", foreign.ID, "x"), 404, "not_found"},
		{"an unknown block", updating(unknown, "x"), 404, "not_found"},
		{"an unknown temporary id", addingText("t", "nope", "x"), 404, "not_found"},
		{"a block named twice", removing(blocks[0]), 422, "invalid_block"},
		{"a long text", updating(blocks[1], strings.Repeat("m", 8001)), 422, "invalid_block"},
		{"no temporary id", addingText("", "", "x"), 422, "invalid_block"},
		{"after and position", `{"action":"add","temp_id":"t","after":"x","position":1,"kind":"text","body":{"markdown":"m"}}`, 422, "invalid_block"},
		{"a snapshot", `{"action":"add","temp_id":"t","kind":"snapshot"}`, 422, "kind_not_addable"},
		{"a run", `{"action":"add","temp_id":"t","kind":"run"}`, 422, "kind_not_addable"},
		{"no body", fmt.Sprintf(`{"action":"update","id":%q,"version":1}`, blocks[1].ID), 400, "invalid_request"},
		{"no version", fmt.Sprintf(`{"action":"remove","id":%q}`, blocks[1].ID), 400, "invalid_request"},
		{"an id that is no UUID", `{"action":"remove","id":"x","version":1}`, 400, "invalid_request"},
		{"a field of another action", fmt.Sprintf(`{"action":"update","id":%q,"version":1,"width":"half"}`, blocks[1].ID), 400, "invalid_request"},
		{"an unknown action", `{"action":"keep"}`, 400, "invalid_request"},
		{"no object", `3`, 400, "invalid_request"},
		{"more than its own route takes", updating(blocks[1], strings.Repeat("m", 128<<10)), 413, "too_large"},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantRefusedChange(t, w.sendEdits(t, "ed", o.ID, "", good, c.change), 1, c.status, c.code, "")
		})
	}
	foreignLayout := w.sendEdits(t, "ed", o.ID, `{"id":"`+foreign.ID+`"}`, good)
	wantRefusedChange(t, foreignLayout, nil, 422, "invalid_block", "")
	wantRefusedChange(t, w.sendEdits(t, "ed", o.ID, `{"id":"nope"}`, good), nil, 422, "invalid_block", "")
	wantRefusedChange(t, w.sendEdits(t, "ed", o.ID, `{"id":"`+blocks[1].ID+`"}`, good, removing(blocks[1])), nil, 422, "invalid_block", "")
	wantRefusedChange(t, w.sendEdits(t, "ed", o.ID, ""), nil, 400, "invalid_request", "nothing to update")
	many := make([]string, 201)
	for i := range many {
		many[i] = addingText(fmt.Sprint(i), "", "m")
	}
	wantRefusedChange(t, w.sendEdits(t, "ed", o.ID, "", many...), nil, 422, "invalid_block", "one request makes at most 200 changes")
	if after := state(); after != before || kinds(w.blocks(t, "ed", o.ID)) != "one@0,two@1,panel@2" {
		t.Errorf("refused calls changed the page from %s to %s", before, after)
	}

	add := addingText("t", "", "x")
	hidden, missing := w.sendEdits(t, "vi", private.ID, "", add), w.sendEdits(t, "vi", unknownID, "", add)
	wantRefusedChange(t, hidden, nil, 404, "not_found", "observation not found")
	if hidden.Body.String() != missing.Body.String() {
		t.Errorf("a hidden observation answers %s, an unknown one %s", hidden.Body, missing.Body)
	}
}

func TestAConflictShowsTheNewerBlockAsItsOwnRouteDoes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Page", panelBlock(errorsPanel))
	panel := w.blocks(t, "ed", o.ID)[0]
	w.db.Exec(t, `UPDATE observation_blocks SET body = jsonb_set(body, '{panel,exact}', '12345678901234567890.50') WHERE id = $1`, panel.ID)
	type conflict struct {
		Current json.RawMessage `json:"current"`
	}
	body := `"version":9,"body":{"panel":` + errorsPanel + `}`
	single := w.api.do(t, "ed", http.MethodPatch, "/api/v1/blocks/"+panel.ID, `{`+body+`}`)
	wantStatus(t, single, http.StatusConflict)
	together := w.sendEdits(t, "ed", o.ID, "", `{"action":"update","id":"`+panel.ID+`",`+body+`}`)
	wantRefusedChange(t, together, 0, 409, "version_conflict", "")
	want, got := string(decode[conflict](t, single).Current), string(decode[conflict](t, together).Current)
	if got != want || !strings.Contains(got, "12345678901234567890.50") {
		t.Errorf("the newer block = %s, want %s", got, want)
	}
}

func TestEachChangeNeedsItsOwnPermission(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "co2", auth.RoleCommenter)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Page", textBlock("base"))
	base := w.blocks(t, "ed", o.ID)[0]
	for _, change := range []string{addingText("t", "", "x"), updating(base, "x"), removing(base)} {
		wantRefusedChange(t, w.sendEdits(t, "vi", o.ID, "", change), 0, 403, "forbidden_role", "")
	}
	asked := w.edits(t, "co", o.ID, addingText("a", "", "ask"), addingText("b", "a", "ask more"))
	if kinds(asked.Blocks) != "ask@1,ask more@2" || asked.Blocks[0].State != "requested" {
		t.Errorf("a Commenter's blocks = %+v", asked.Blocks)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1 AND type = 'observation.block_added' AND data->>'state' = 'requested'`, o.ID); n != 2 {
		t.Errorf("the inbox reads %d requests, want 2", n)
	}
	wantRefusedChange(t, w.sendEdits(t, "co", o.ID, "", addingText("c", "", "x"), updating(base, "x")), 1, 403, "forbidden_role", "")
	wantRefusedChange(t, w.sendEdits(t, "co", o.ID, `{"id":"`+base.ID+`"}`, addingText("c", "", "x")), nil, 403, "forbidden_role", "")
	for _, change := range []string{updating(asked.Blocks[0], "x"), removing(asked.Blocks[0]), addingText("c", asked.Blocks[0].ID, "x")} {
		wantRefusedChange(t, w.sendEdits(t, "co2", o.ID, "", change), 0, 404, "not_found", "observation not found")
	}
	wantRefusedChange(t, w.sendEdits(t, "ed", o.ID, "", updating(base, "x"), removing(asked.Blocks[0])), 1, 409, "invalid_transition", "")
	w.edits(t, "ed", o.ID, updating(asked.Blocks[0], "ask, edited"))
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "base@0,ask, edited@1,ask more@2" {
		t.Errorf("blocks = %s", got)
	}
}

func TestTheLimitsApplyToThePageAfterAllChanges(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Full")
	fill := `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name)
		SELECT '00000000-0000-0000-0000-000000000001', $1, $4, 'live', g, 'full', $2, 'user', $3, 'ed' FROM generate_series($5::int, $6::int) g`
	w.db.Exec(t, fill, o.ID, `{"panel":`+errorsPanel+`}`, ed.ID, "panel", 0, 23)
	w.db.Exec(t, fill, o.ID, `{"markdown":"m"}`, ed.ID, "text", 24, 99)
	blocks := w.blocks(t, "ed", o.ID)
	wantRefusedChange(t, w.sendEdits(t, "ed", o.ID, "", addingText("t", "", "x"), updating(blocks[50], "x")), 0, 422, "too_many_blocks", "")
	wantRefusedChange(t, w.sendEdits(t, "ed", o.ID, "", removing(blocks[50]), addingPanel("p", ""), addingText("t", "", "x"), removing(blocks[51])), 1, 422, "too_many_panels", "")
	w.edits(t, "ed", o.ID, addingPanel("p", blocks[0].ID), removing(blocks[0]), addingText("t", blocks[99].ID, "x"), removing(blocks[99]))
	page := w.blocks(t, "ed", o.ID)
	if len(page) != 100 || page[0].Kind != "panel" || page[99].Body["markdown"] != "x" {
		t.Errorf("the full page holds %d blocks, the last is %+v", len(page), page[len(page)-1])
	}
}

func TestTheAgentMarkFollowsTextToAnotherBlock(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.key(t, "bot", auth.RoleEditor)
	page := func(t *testing.T) (string, blockJSON, blockJSON) {
		o := w.create(t, ed, w.general, "Page", textBlock("person"))
		agents := w.addBlock(t, "bot", o.ID, `{"kind":"text","body":{"markdown":"agent <img>"}}`)
		return o.ID, w.blocks(t, "ed", o.ID)[0], agents
	}
	marks := func(t *testing.T, observation, want string) {
		t.Helper()
		var got []string
		for _, b := range w.blocks(t, "ed", observation) {
			got = append(got, fmt.Sprintf("%v:%v", b.Body["markdown"], b.AgentText))
		}
		if strings.Join(got, ",") != want {
			t.Errorf("marks = %v, want %s", got, want)
		}
	}
	t.Run("a join", func(t *testing.T) {
		o, person, agents := page(t)
		w.edits(t, "ed", o, updating(person, "person agent <img>"), removing(agents))
		marks(t, o, "person agent <img>:true")
		if v := w.history(t, "ed", o, "").Versions; v[0].BlockID == person.ID && !v[0].AgentText || v[1].BlockID == person.ID && !v[1].AgentText {
			t.Errorf("the version of the joined text has no mark: %+v", v)
		}
	})
	t.Run("a split", func(t *testing.T) {
		o, _, agents := page(t)
		w.edits(t, "ed", o, addingText("rest", agents.ID, "<img>"), updating(agents, "agent"))
		marks(t, o, "person:false,agent:true,<img>:true")
	})
	t.Run("an unrelated edit beside a removed agent block", func(t *testing.T) {
		o, person, agents := page(t)
		w.edits(t, "ed", o, updating(person, "person, edited"), removing(agents))
		marks(t, o, "person, edited:true")
	})
	t.Run("an edit that leaves agent text alone", func(t *testing.T) {
		o, person, agents := page(t)
		w.edits(t, "ed", o, updating(person, "person, edited"), addingText("t", "", "new"), updating(agents, "agent <img>"))
		marks(t, o, "person, edited:false,agent <img>:true,new:false")
	})
}

func TestAPageRestoreNeverLandsInsideAJoin(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Page", textBlock("one"), textBlock("two"))
	w.age(t, o.ID, "2 minutes")
	blocks := w.blocks(t, "ed", o.ID)
	then := w.history(t, "ed", o.ID, "").Versions[0].CreatedAt

	joined := w.edits(t, "ed", o.ID, updating(blocks[0], "one two"), removing(blocks[1])).Blocks[0]
	versions := w.history(t, "ed", o.ID, "").Versions
	if len(versions) != 4 || versions[0].CreatedAt != versions[1].CreatedAt || versions[1].CreatedAt == versions[2].CreatedAt {
		t.Fatalf("the versions of a join = %+v", versions)
	}
	for _, markdown := range []string{"one two three", "one two three four"} {
		joined = w.edits(t, "ed", o.ID, updating(joined, markdown)).Blocks[0]
	}
	latest := w.history(t, "ed", o.ID, "")
	if len(latest.Versions) != 4 {
		t.Errorf("autosaved edits made versions of their own: %s", latest.lines())
	}
	body, _ := json.Marshal(map[string]string{"at": then, "updated_at": latest.UpdatedAt})
	rec := w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/history/restore", string(body))
	wantStatus(t, rec, http.StatusOK)
	if got := decode[envelopeJSON](t, rec).Observation.Blocks; kinds(got) != "one@0,two@1" || got[1].ID != blocks[1].ID {
		t.Errorf("the page before the join = %s", kinds(got))
	}
}

func TestAnAdminOnlySourceIsRefusedInAnyChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.db.Exec(t, `INSERT INTO datasources (uid, type, name, config, audience, workspace_id) VALUES ('audit', 'prometheus', 'Audit', '{}', 'admins', '00000000-0000-0000-0000-000000000001')`)
	o := w.create(t, ed, w.general, "Page", textBlock("one"), panelBlock(errorsPanel))
	blocks := w.blocks(t, "ed", o.ID)
	secret := strings.Replace(errorsPanel, `"prom"`, `"audit"`, 1)
	for _, change := range []string{
		`{"action":"add","temp_id":"p","kind":"panel","body":{"panel":` + secret + `}}`,
		fmt.Sprintf(`{"action":"update","id":%q,"version":1,"body":{"panel":%s}}`, blocks[1].ID, secret),
	} {
		rec := w.sendEdits(t, "ed", o.ID, "", updating(blocks[0], "x"), change)
		wantRefusedChange(t, rec, 1, 409, "restricted_content", "")
		if got := decode[map[string]any](t, rec)["datasource"]; got != "audit" {
			t.Errorf("the refusal names %v", got)
		}
	}
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "one@0,panel@1" {
		t.Errorf("blocks = %s", got)
	}
}

func TestAKeysPanelsAreCheckedInEveryChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.key(t, "bot", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Page", panelBlock(errorsPanel))
	panel := w.blocks(t, "ed", o.ID)[0]
	foreign := w.blocks(t, "ed", w.create(t, ed, w.general, "Other", panelBlock(errorsPanel)).ID)[0]
	change := func(b blockJSON) string {
		return fmt.Sprintf(`{"action":"update","id":%q,"version":%d,"body":{"panel":%s}}`, b.ID, b.Version, strings.Replace(errorsPanel, "Errors", "Faults", 1))
	}
	edited := w.edits(t, "bot", o.ID, change(panel), addingPanel("p", ""), addingText("t", "", "note"))
	if w.checker.calls != 2 || !edited.Blocks[0].AgentText || !edited.Blocks[2].AgentText {
		t.Errorf("%d panels were checked, blocks = %+v", w.checker.calls, edited.Blocks)
	}
	wantRefusedChange(t, w.sendEdits(t, "bot", o.ID, "", addingText("t", "", "x"), change(foreign)), 1, 404, "not_found", "observation not found")
	if w.checker.calls != 2 {
		t.Error("a panel of another observation was read")
	}
	w.checker.err = errors.New("boom")
	wantRefusedChange(t, w.sendEdits(t, "bot", o.ID, "", addingText("t", "", "x"), addingPanel("p", "")), 1, 500, "internal", "internal error")
}
