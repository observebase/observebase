package observations_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
)

type blockEnvelope struct {
	Block blockJSON `json:"block"`
}

func (w *world) addBlock(t *testing.T, as, observation, body string) blockJSON {
	t.Helper()
	rec := w.api.do(t, as, http.MethodPost, "/api/v1/observations/"+observation+"/blocks", body)
	wantStatus(t, rec, http.StatusCreated)
	return decode[blockEnvelope](t, rec).Block
}

func (w *world) blocks(t *testing.T, as, observation string) []blockJSON {
	t.Helper()
	rec := w.api.do(t, as, http.MethodGet, "/api/v1/observations/"+observation, "")
	wantStatus(t, rec, http.StatusOK)
	return decode[envelopeJSON](t, rec).Observation.Blocks
}

func kinds(blocks []blockJSON) string {
	out := make([]string, len(blocks))
	for i, b := range blocks {
		out[i] = fmt.Sprintf("%s@%d", b.Kind, b.Position)
		if md, ok := b.Body["markdown"].(string); ok {
			out[i] = md + "@" + fmt.Sprint(b.Position)
		}
	}
	return strings.Join(out, ",")
}

func TestBlocksAreAddedWhereTheReaderAsksAndTheirBodiesAreChecked(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Blocks", textBlock("one"), textBlock("two"))
	w.addBlock(t, "ed", o.ID, `{"kind":"text","body":{"markdown":"first"},"position":0}`)
	w.addBlock(t, "ed", o.ID, `{"kind":"text","body":{"markdown":"last"},"position":99}`)
	w.addBlock(t, "ed", o.ID, `{"kind":"text","body":{"markdown":"middle"},"position":-5}`)
	panel := w.addBlock(t, "ed", o.ID, `{"kind":"panel","body":{"panel":`+errorsPanel+`,"from":"2026-11-01T10:00:00+02:00","to":"2026-11-01T09:00:00Z"},"width":"two_thirds","height":300}`)
	if panel.Kind != "panel" || panel.Width != "two_thirds" || *panel.Height != 300 || panel.Position != 5 || panel.Body["from"] != "2026-11-01T08:00:00Z" {
		t.Errorf("panel block = %+v", panel)
	}
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "middle@0,first@1,one@2,two@3,last@4,panel@5" {
		t.Errorf("blocks = %s", got)
	}
	values := w.addBlock(t, "ed", o.ID, `{"kind":"panel","body":{"panel":{"type":"stat","title":"Up","datasource":"prom","queries":[{"query":"up{job=\"$job\"}"}]},"variable_values":{"job":["api","web"]}}}`)
	if vars, ok := values.Body["variables"].([]any); !ok || len(vars) != 1 || values.Body["variable_values"] != nil {
		t.Errorf("variable values are baked into variables: %+v", values.Body)
	}
	tooMany := map[string]string{}
	for i := range 21 {
		tooMany[fmt.Sprintf("v%d", i)] = `["x"]`
	}
	var many []string
	for name, v := range tooMany {
		many = append(many, `"`+name+`":`+v)
	}
	big := `{"type":"timeseries","title":"` + strings.Repeat("x", 70000) + `","datasource":"prom","queries":[{"query":"vector(2)"}]}`
	for _, c := range []struct {
		name, body string
		status     int
		code, msg  string
	}{
		{"not json", `{`, 400, "invalid_request", ""},
		{"from block id", `{"kind":"snapshot","from_block_id":"x"}`, 400, "invalid_request", "from_block_id must be a UUID"},
		{"long text", `{"kind":"text","body":{"markdown":"` + strings.Repeat("m", 8001) + `"}}`, 422, "invalid_block", ""},
		{"text height", `{"kind":"text","body":{"markdown":"m"},"height":300}`, 422, "invalid_block", "height applies only to panel and snapshot blocks; a text block keeps its natural height"},
		{"low height", `{"kind":"panel","body":{"panel":` + errorsPanel + `},"height":100}`, 422, "invalid_block", "height must be between 120 and 960 pixels, or null for the automatic height"},
		{"panel range", `{"kind":"panel","body":{"panel":` + errorsPanel + `,"from":"2026-11-01T10:00:00Z"}}`, 422, "invalid_range", ""},
		{"text panel", `{"kind":"panel","body":{"panel":{"type":"text","content":"hi"}}}`, 422, "invalid_panel", ""},
		{"no data panel", `{"kind":"panel","body":{"panel":{"type":"row","title":"r"}}}`, 422, "invalid_panel", ""},
		{"bad panel", `{"kind":"panel","body":{"panel":{"type":"timeseries","title":3}}}`, 422, "invalid_panel", "the panel is invalid"},
		{"missing variable", `{"kind":"panel","body":{"panel":{"type":"stat","title":"Up","datasource":"prom","queries":[{"query":"up{job=\"$job\"}"}]}}}`, 422, "variable_missing", `the panel uses the variable "job" and no value was given for it; give its value in variable_values`},
		{"both variable forms", `{"kind":"panel","body":{"panel":` + errorsPanel + `,"variables":[{"name":"a","type":"custom","options":[{"text":"x","value":"x"}]}],"variable_values":{"a":["x"]}}}`, 422, "invalid_block", "give either variables or variable_values, not both"},
		{"empty value", `{"kind":"panel","body":{"panel":` + errorsPanel + `,"variable_values":{"a":[""]}}}`, 422, "invalid_block", "variable_values.a needs at least one value, none empty"},
		{"many values", `{"kind":"panel","body":{"panel":` + errorsPanel + `,"variable_values":{` + strings.Join(many, ",") + `}}}`, 422, "invalid_block", "a panel block takes at most 20 variables"},
		{"large panel", `{"kind":"panel","body":{"panel":` + big + `}}`, 422, "invalid_panel", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/blocks", c.body), c.status, c.code, c.msg)
		})
	}
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/x/blocks", `{}`), 400, "invalid_request", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+unknownID+"/blocks", `{"kind":"text","body":{"markdown":"m"}}`), 404, "not_found", "observation not found")
}

func TestACommenterRequestsABlockThatAnEditorKeepsOrTheRequesterDiscards(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "co2", auth.RoleCommenter)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Requests", textBlock("base"))
	asked := w.addBlock(t, "co", o.ID, `{"kind":"text","body":{"markdown":"please look"},"position":0}`)
	if asked.State != "requested" || strings.Join(asked.AllowedActions, ",") != "discard" || asked.Position != 0 {
		t.Errorf("requested block = %+v", asked)
	}
	if got := kinds(w.blocks(t, "co2", o.ID)); got != "base@0" {
		t.Errorf("another commenter sees %s", got)
	}
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "please look@0,base@1" {
		t.Errorf("an editor sees %s", got)
	}
	if got := w.blocks(t, "ed", o.ID)[0].AllowedActions; strings.Join(got, ",") != "update,keep,discard" {
		t.Errorf("editor actions = %v", got)
	}
	wantError(t, w.api.do(t, "vi", http.MethodPost, "/api/v1/observations/"+o.ID+"/blocks", `{"kind":"text","body":{"markdown":"m"}}`), 403, "forbidden_role", "")
	wantError(t, w.api.do(t, "co2", http.MethodPost, "/api/v1/blocks/"+asked.ID+"/discard", ""), 403, "forbidden_role", "")
	refused := w.api.do(t, "co", http.MethodPost, "/api/v1/blocks/"+asked.ID+"/keep", `{"version":1}`)
	wantError(t, refused, 409, "invalid_transition", "keep is not allowed while the observation_block is requested")
	if got := decode[map[string]any](t, refused)["allowed_actions"]; fmt.Sprint(got) != "[discard]" {
		t.Errorf("the requester is offered %v", got)
	}
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+asked.ID+"/keep", `{}`), 400, "invalid_request", "version is required")
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+asked.ID+"/keep", `{`), 400, "invalid_request", "")
	stale := w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+asked.ID+"/keep", `{"version":7}`)
	wantError(t, stale, 409, "version_conflict", "the block changed since you read it")
	if current := decode[struct {
		Current blockJSON `json:"current"`
	}](t, stale).Current; current.ID != asked.ID || current.Version != 1 {
		t.Errorf("conflict = %s", stale.Body)
	}
	rec := w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+asked.ID+"/keep", `{"version":1}`)
	wantStatus(t, rec, http.StatusOK)
	if kept := decode[blockEnvelope](t, rec).Block; kept.State != "live" || kept.Version != 2 {
		t.Errorf("kept = %s", rec.Body)
	}
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+asked.ID+"/keep", `{"version":2}`), 409, "invalid_transition", "")
	if got := kinds(w.blocks(t, "co2", o.ID)); got != "please look@0,base@1" {
		t.Errorf("after keep another commenter sees %s", got)
	}
	again := w.addBlock(t, "co", o.ID, `{"kind":"text","body":{"markdown":"second"}}`)
	wantStatus(t, w.api.do(t, "co", http.MethodPost, "/api/v1/blocks/"+again.ID+"/discard", ""), http.StatusNoContent)
	third := w.addBlock(t, "co", o.ID, `{"kind":"text","body":{"markdown":"third"}}`)
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+third.ID+"/discard", ""), http.StatusNoContent)
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+third.ID+"/discard", ""), 404, "not_found", "observation not found")
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/x/discard", ""), 400, "invalid_request", "")
	events := w.text(t, `SELECT string_agg(type || ':' || coalesce(data->>'state', ''), ',' ORDER BY seq) FROM activity WHERE target_id = $1`, o.ID)
	want := "observation.created:,observation.block_added:live,observation.block_added:requested,observation.block_kept:,observation.block_added:requested,observation.block_discarded:,observation.block_added:requested,observation.block_discarded:"
	if events != want {
		t.Errorf("events = %v", events)
	}
}

func TestAnEditorChangesABlockAtTheVersionTheyRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Edits", textBlock("a"), textBlock("b"), textBlock("c"))
	blocks := w.blocks(t, "ed", o.ID)
	panel := w.addBlock(t, "ed", o.ID, `{"kind":"panel","body":{"panel":`+errorsPanel+`,"from":"2026-11-01T08:00:00Z","to":"2026-11-01T09:00:00Z"}}`)
	patch := func(block, body string) blockJSON {
		t.Helper()
		rec := w.api.do(t, "ed", http.MethodPatch, "/api/v1/blocks/"+block, body)
		wantStatus(t, rec, http.StatusOK)
		return decode[blockEnvelope](t, rec).Block
	}
	a := patch(blocks[0].ID, `{"version":1,"body":{"markdown":"A"},"width":"third"}`)
	if a.Body["markdown"] != "A" || a.Width != "third" || a.Version != 2 {
		t.Errorf("a = %+v", a)
	}
	a = patch(blocks[0].ID, `{"version":2,"body":{"markdown":"A"}}`)
	if a.Version != 3 {
		t.Errorf("resending the same text still saves: %+v", a)
	}
	patch(blocks[0].ID, `{"version":3,"position":2}`)
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "b@0,c@1,A@2,panel@3" {
		t.Errorf("moved down = %s", got)
	}
	patch(blocks[0].ID, `{"version":4,"position":-1}`)
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "A@0,b@1,c@2,panel@3" {
		t.Errorf("moved up = %s", got)
	}
	patch(blocks[0].ID, `{"version":5,"position":0}`)
	p := patch(panel.ID, `{"version":1,"height":480}`)
	if *p.Height != 480 {
		t.Errorf("height = %+v", p)
	}
	p = patch(panel.ID, `{"version":2,"height":null}`)
	if p.Height != nil {
		t.Errorf("height cleared = %+v", p)
	}
	p = patch(panel.ID, `{"version":3,"follow_page":true}`)
	if p.Body["from"] != nil || p.Body["to"] != nil {
		t.Errorf("follow page = %+v", p.Body)
	}
	p = patch(panel.ID, `{"version":4,"body":{"panel":{"type":"stat","title":"Rate","datasource":"prom","queries":[{"query":"vector(2)"}]}}}`)
	if p.Body["panel"].(map[string]any)["title"] != "Rate" {
		t.Errorf("panel body = %+v", p.Body)
	}
	for _, c := range []struct {
		block, body string
		status      int
		code, msg   string
	}{
		{blocks[1].ID, `{`, 400, "invalid_request", ""},
		{blocks[1].ID, `{"body":{"markdown":"x"}}`, 400, "invalid_request", "version is required"},
		{blocks[1].ID, `{"version":1}`, 400, "invalid_request", "nothing to update"},
		{blocks[1].ID, `{"version":1,"width":"huge"}`, 422, "invalid_block", "width must be third, half, two_thirds or full"},
		{blocks[1].ID, `{"version":1,"height":5000}`, 422, "invalid_block", ""},
		{blocks[1].ID, `{"version":1,"height":200}`, 422, "invalid_block", "height applies only to panel and snapshot blocks; a text block keeps its natural height"},
		{blocks[1].ID, `{"version":1,"follow_page":true}`, 422, "invalid_block", "follow_page applies only to a panel block"},
		{blocks[1].ID, `{"version":1,"follow_page":true,"body":{"markdown":"x"}}`, 422, "invalid_block", "follow_page clears the panel's own range; send it without a body"},
		{blocks[1].ID, `{"version":1,"body":{"nope":1}}`, 422, "invalid_block", ""},
		{blocks[1].ID, `{"version":9,"body":{"markdown":"x"}}`, 409, "version_conflict", ""},
		{"x", `{"version":1,"body":{"markdown":"x"}}`, 400, "invalid_request", ""},
		{unknownID, `{"version":1,"body":{"markdown":"x"}}`, 404, "not_found", "observation not found"},
	} {
		wantError(t, w.api.do(t, "ed", http.MethodPatch, "/api/v1/blocks/"+c.block, c.body), c.status, c.code, c.msg)
	}
	wantError(t, w.api.do(t, "vi", http.MethodPatch, "/api/v1/blocks/"+blocks[1].ID, `{"version":1,"body":{"markdown":"x"}}`), 403, "forbidden_role", "")
	wantError(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/blocks/"+blocks[1].ID, ""), 400, "invalid_request", "version must be a positive integer")
	wantError(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/blocks/"+blocks[1].ID+"?version=4", ""), 409, "version_conflict", "")
	wantError(t, w.api.do(t, "vi", http.MethodDelete, "/api/v1/blocks/"+blocks[1].ID+"?version=1", ""), 403, "forbidden_role", "")
	wantError(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/blocks/x?version=1", ""), 400, "invalid_request", "")
	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/blocks/"+blocks[1].ID+"?version=1", ""), http.StatusNoContent)
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "A@0,c@1,panel@2" {
		t.Errorf("after removal = %s", got)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1 AND type = 'observation.block_removed'`, o.ID); n != 1 {
		t.Errorf("removed events = %d", n)
	}
	titles := w.text(t, `SELECT string_agg(type || ':' || coalesce(data->>'block_title', '-'), ',' ORDER BY seq) FROM activity WHERE target_id = $1 AND type IN ('observation.block_updated', 'observation.block_removed')`, o.ID)
	if !strings.HasSuffix(titles, "observation.block_updated:Rate,observation.block_removed:-") {
		t.Errorf("block titles = %s", titles)
	}
	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/blocks/"+panel.ID+"?version=5", ""), http.StatusNoContent)
	if last := w.text(t, `SELECT data->>'block_title' FROM activity WHERE target_id = $1 AND type = 'observation.block_removed' ORDER BY seq DESC LIMIT 1`, o.ID); last != "Rate" {
		t.Errorf("removed panel title = %q", last)
	}
}

func TestAKeyThatAddsAPanelHasItCheckedFirst(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.key(t, "bot", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Keys", panelBlock(errorsPanel))
	added := w.addBlock(t, "bot", o.ID, `{"kind":"panel","body":{"panel":`+errorsPanel+`}}`)
	if !added.AgentText || added.CreatedBy.Kind != "service_account" {
		t.Errorf("a key's block = %+v", added)
	}
	w.addBlock(t, "ed", o.ID, `{"kind":"panel","body":{"panel":`+errorsPanel+`}}`)
	w.addBlock(t, "bot", o.ID, `{"kind":"text","body":{"markdown":"t"}}`)
	wantError(t, w.api.do(t, "bot", http.MethodPost, "/api/v1/observations/"+o.ID+"/blocks", `{"kind":"panel","body":"not an object"}`), 422, "invalid_block", "")
	if w.checker.calls != 1 {
		t.Errorf("checker calls = %d", w.checker.calls)
	}
	w.checker.err = fmt.Errorf("check: %w", datasource.ErrUnavailable)
	rec := w.api.do(t, "bot", http.MethodPost, "/api/v1/observations/"+o.ID+"/blocks", `{"kind":"panel","body":{"panel":`+errorsPanel+`}}`)
	wantError(t, rec, 502, "datasource_unavailable", "")
	w.checker.err = fmt.Errorf("check: %w", datasource.ErrLimitExceeded)
	wantStatus(t, w.api.do(t, "bot", http.MethodPost, "/api/v1/observations/"+o.ID+"/blocks", `{"kind":"panel","body":{"panel":`+errorsPanel+`}}`), 422)
	w.checker.err = errors.New("boom")
	wantError(t, w.api.do(t, "bot", http.MethodPatch, "/api/v1/blocks/"+added.ID, `{"version":1,"body":{"panel":`+errorsPanel+`}}`), 500, "internal", "internal error")
	w.checker.err = nil
	rec = w.api.do(t, "bot", http.MethodPatch, "/api/v1/blocks/"+added.ID, `{"version":1,"body":{"panel":{"type":"stat","title":"New","datasource":"prom","queries":[{"query":"vector(2)"}]}}}`)
	wantStatus(t, rec, http.StatusOK)
	if b := decode[blockEnvelope](t, rec).Block; !b.AgentText {
		t.Errorf("a key's edit is agent text: %+v", b)
	}
	wantError(t, w.api.do(t, "bot", http.MethodPost, "/api/v1/observations/"+unknownID+"/blocks", `{"kind":"panel","body":{"panel":`+errorsPanel+`}}`), 404, "not_found", "observation not found")
	wantError(t, w.api.do(t, "bot", http.MethodPatch, "/api/v1/blocks/"+unknownID, `{"version":1,"body":{"panel":`+errorsPanel+`}}`), 404, "not_found", "observation not found")
}

func TestAnObservationHoldsAtMostTwentyFourPanelsAndAHundredBlocks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Full")
	w.db.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name)
		SELECT '00000000-0000-0000-0000-000000000001', $1, 'panel', 'live', g, 'full', $2, 'user', $3, 'ed' FROM generate_series(0, 23) g`, o.ID, `{"panel":`+errorsPanel+`}`, ed.ID)
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/blocks", `{"kind":"panel","body":{"panel":`+errorsPanel+`}}`), 422, "too_many_panels", "an observation holds at most 24 panel and snapshot blocks together")
	w.db.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name)
		SELECT '00000000-0000-0000-0000-000000000001', $1, 'text', 'live', g, 'full', '{"markdown":"m"}', 'user', $2, 'ed' FROM generate_series(24, 99) g`, o.ID, ed.ID)
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/blocks", `{"kind":"text","body":{"markdown":"m"}}`), 422, "too_many_blocks", "an observation holds at most 100 blocks")
}
