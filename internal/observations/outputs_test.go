package observations_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/pkg/spec"
)

func TestTheLayoutReordersAndResizesBlocksInOneChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	w.user(t, "co", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Layout", textBlock("a"), textBlock("b"), panelBlock(errorsPanel))
	blocks := w.blocks(t, "ed", o.ID)
	a, p := blocks[0].ID, blocks[2].ID
	path := "/api/v1/observations/" + o.ID + "/layout"
	rec := w.api.do(t, "ed", http.MethodPut, path, `{"blocks":[{"id":"`+p+`","width":"half","height":400},{"id":"`+a+`"}]}`)
	wantStatus(t, rec, http.StatusOK)
	got := decode[struct {
		Blocks []blockJSON `json:"blocks"`
	}](t, rec).Blocks
	if kinds(got) != "panel@0,a@1,b@2" || got[0].Width != "half" || *got[0].Height != 400 {
		t.Errorf("layout = %s", rec.Body)
	}
	if data := w.text(t, `SELECT data::text FROM activity WHERE target_id = $1 AND type = 'observation.updated'`, o.ID); !strings.Contains(data, "Layout") {
		t.Errorf("arranged event = %s", data)
	}
	wantStatus(t, w.api.do(t, "ed", http.MethodPut, path, `{"blocks":[{"id":"`+p+`","width":"half","height":400}]}`), http.StatusOK)
	if n := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1 AND type = 'observation.updated'`, o.ID); n != 1 {
		t.Errorf("an unchanged layout is recorded: %d", n)
	}
	rec = w.api.do(t, "ed", http.MethodPut, path, `{"blocks":[{"id":"`+p+`","height":null}]}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[struct {
		Blocks []blockJSON `json:"blocks"`
	}](t, rec).Blocks; got[0].Height != nil {
		t.Errorf("height cleared = %s", rec.Body)
	}
	asked := w.addBlock(t, "co", o.ID, `{"kind":"text","body":{"markdown":"mine"}}`)
	var hundred []string
	for range 101 {
		hundred = append(hundred, `{"id":"`+unknownID+`"}`)
	}
	for _, c := range []struct {
		as, body  string
		status    int
		code, msg string
	}{
		{"ed", `{`, 400, "invalid_request", ""},
		{"ed", `{"blocks":[{"id":"x"}]}`, 400, "invalid_request", "blocks.id must be a UUID"},
		{"ed", `{"blocks":[` + strings.Join(hundred, ",") + `]}`, 422, "invalid_block", "a layout names at most 100 blocks"},
		{"ed", `{"blocks":[{"id":"` + a + `"},{"id":"` + a + `"}]}`, 422, "invalid_block", "a layout names block " + a + " twice"},
		{"ed", `{"blocks":[{"id":"` + a + `","width":"big"}]}`, 422, "invalid_block", ""},
		{"ed", `{"blocks":[{"id":"` + a + `","height":10}]}`, 422, "invalid_block", ""},
		{"ed", `{"blocks":[{"id":"` + a + `","height":200}]}`, 422, "invalid_block", "block " + a + ": height applies only to panel and snapshot blocks; a text block keeps its natural height"},
		{"ed", `{"blocks":[{"id":"` + unknownID + `"}]}`, 422, "invalid_block", "block " + unknownID + " is not on this observation"},
		{"vi", `{"blocks":[{"id":"` + a + `"}]}`, 403, "forbidden_role", ""},
		{"co", `{"blocks":[{"id":"` + asked.ID + `"}]}`, 403, "forbidden_role", ""},
	} {
		wantError(t, w.api.do(t, c.as, http.MethodPut, path, c.body), c.status, c.code, c.msg)
	}
	wantError(t, w.api.do(t, "ed", http.MethodPut, "/api/v1/observations/x/layout", `{}`), 400, "invalid_request", "")
}

func TestASnapshotFreezesAPanelBlockAndFollowsTheBlockRule(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "co2", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Snapshots", panelBlock(errorsPanel), textBlock("words"))
	source := w.blocks(t, "ed", o.ID)
	snap := w.addBlock(t, "ed", o.ID, `{"kind":"snapshot","from_block_id":"`+source[0].ID+`","height":360}`)
	if snap.Kind != "snapshot" || snap.SnapshotID == nil || snap.Body["snapshot_id"] != *snap.SnapshotID || *snap.Height != 360 {
		t.Fatalf("snapshot block = %+v", snap)
	}
	if len(w.freezer.calls) != 1 || w.freezer.calls[0] != "ed:Snapshots:block" {
		t.Errorf("freeze calls = %v", w.freezer.calls)
	}
	titles := w.text(t, `SELECT string_agg(data->>'block_kind' || ':' || coalesce(data->>'block_title', '-'), ',' ORDER BY seq) FROM activity WHERE target_id = $1 AND type = 'observation.block_added'`, o.ID)
	if titles != "panel:Errors,text:-,snapshot:Errors" {
		t.Errorf("block titles = %s", titles)
	}
	rec := w.api.do(t, "vi", http.MethodGet, "/api/v1/snapshots/"+*snap.SnapshotID, "")
	wantStatus(t, rec, http.StatusOK)
	got := decode[map[string]any](t, rec)
	if got["observation_id"] != o.ID || fmt.Sprint(got["query"]) != "[map[query:vector(1)]]" || got["user_scoped"] != false {
		t.Errorf("snapshot = %s", rec.Body)
	}
	if panel := got["panel"].(map[string]any); panel["queries"] != nil || panel["title"] != "Errors" {
		t.Errorf("the frozen panel keeps its queries apart: %v", panel)
	}
	if fmt.Sprint(got["data"]) != "map[frames:[map[name:up points:[[1 2]]]]]" {
		t.Errorf("data = %v", got["data"])
	}
	if refs := w.text(t, `SELECT array_to_string(datasource_uids, ',') FROM snapshots WHERE id = $1`, *snap.SnapshotID); refs != "prom,extra" {
		t.Errorf("datasource refs = %s", refs)
	}
	asked := w.addBlock(t, "co", o.ID, `{"kind":"snapshot","from_block_id":"`+source[0].ID+`"}`)
	wantStatus(t, w.api.do(t, "co", http.MethodGet, "/api/v1/snapshots/"+*asked.SnapshotID, ""), http.StatusOK)
	wantStatus(t, w.api.do(t, "ed", http.MethodGet, "/api/v1/snapshots/"+*asked.SnapshotID, ""), http.StatusOK)
	wantError(t, w.api.do(t, "co2", http.MethodGet, "/api/v1/snapshots/"+*asked.SnapshotID, ""), 404, "not_found", "observation not found")
	wantError(t, w.api.do(t, "vi", http.MethodGet, "/api/v1/snapshots/"+unknownID, ""), 404, "not_found", "observation not found")
	wantError(t, w.api.do(t, "vi", http.MethodGet, "/api/v1/snapshots/x", ""), 400, "invalid_request", "")
	other := w.create(t, ed, w.general, "Other", panelBlock(errorsPanel))
	foreign := w.blocks(t, "ed", other.ID)[0].ID
	for _, c := range []struct{ name, body, code, msg string }{
		{"with body", `{"kind":"snapshot","body":{"x":1},"from_block_id":"` + source[0].ID + `"}`, "invalid_block", "a snapshot block takes no body; name the panel block with from_block_id"},
		{"no source", `{"kind":"snapshot"}`, "invalid_block", "from_block_id must name a panel block of this observation"},
		{"text source", `{"kind":"snapshot","from_block_id":"` + source[1].ID + `"}`, "invalid_block", "from_block_id must name a panel block of this observation"},
		{"foreign source", `{"kind":"snapshot","from_block_id":"` + foreign + `"}`, "invalid_block", "from_block_id must name a panel block of this observation"},
		{"unknown source", `{"kind":"snapshot","from_block_id":"` + unknownID + `"}`, "invalid_block", "from_block_id must name a panel block of this observation"},
		{"hidden source", `{"kind":"snapshot","from_block_id":"` + w.blocks(t, "co", o.ID)[3].ID + `"}`, "invalid_block", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantError(t, w.api.do(t, "co2", http.MethodPost, "/api/v1/observations/"+o.ID+"/blocks", c.body), 422, c.code, c.msg)
		})
	}
	w.freezer.data = []byte(`"` + strings.Repeat("x", 2<<20) + `"`)
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/blocks", `{"kind":"snapshot","from_block_id":"`+source[0].ID+`"}`), 422, "snapshot_too_large", "")
	w.freezer.data = nil
	w.freezer.fail(fmt.Errorf("prometheus: %w", datasource.ErrUnavailable))
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/blocks", `{"kind":"snapshot","from_block_id":"`+source[0].ID+`"}`), 502, "datasource_unavailable", "")
	w.freezer.fail(fmt.Errorf("prometheus: %w", datasource.ErrTimeout))
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/blocks", `{"kind":"snapshot","from_block_id":"`+source[0].ID+`"}`), http.StatusGatewayTimeout)
}

func TestMakingADashboardFromAnObservationIsIdempotentPerReader(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "other", auth.RoleEditor)
	w.key(t, "bot", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Made", textBlock("t"), panelBlock(errorsPanel), panelBlock(`{"type":"stat","title":"Up","datasource":"prom","queries":[{"query":"vector(2)"}]}`))
	path := "/api/v1/observations/" + o.ID + "/dashboard"
	rec := w.api.do(t, "ed", http.MethodPost, path, `{}`)
	wantStatus(t, rec, http.StatusCreated)
	made := decode[map[string]any](t, rec)
	first := made["dashboard"].(map[string]any)["id"].(string)
	if rec.Header().Get("Location") != "/api/v1/dashboards/"+first {
		t.Errorf("location = %q", rec.Header().Get("Location"))
	}
	panels := made["version"].(map[string]any)["spec"].(map[string]any)["panels"].([]any)
	if len(panels) != 2 || made["version"].(map[string]any)["spec"].(map[string]any)["title"] != "Made" {
		t.Errorf("made = %s", rec.Body)
	}
	rec = w.api.do(t, "ed", http.MethodPost, path, `{}`)
	wantStatus(t, rec, http.StatusOK)
	if again := decode[map[string]any](t, rec)["dashboard"].(map[string]any)["id"]; again != first {
		t.Errorf("made again = %v, want %s", again, first)
	}
	rec = w.api.do(t, "ed", http.MethodPost, path, `{"new":true}`)
	wantStatus(t, rec, http.StatusCreated)
	fresh := decode[map[string]any](t, rec)["dashboard"].(map[string]any)["id"].(string)
	if fresh == first {
		t.Error("new: true made the same dashboard")
	}
	wantStatus(t, w.api.do(t, "other", http.MethodPost, path, `{}`), http.StatusCreated)
	rec = w.api.do(t, "bot", http.MethodPost, path, `{}`)
	wantStatus(t, rec, http.StatusCreated)
	if folder := decode[map[string]any](t, rec)["dashboard"].(map[string]any)["folder"].(map[string]any); folder["general"] != true {
		t.Errorf("a key's copy goes to %v", folder)
	}
	block := w.blocks(t, "ed", o.ID)[1].ID
	rec = w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+block+"/dashboard", `{}`)
	wantStatus(t, rec, http.StatusCreated)
	if one := decode[map[string]any](t, rec)["version"].(map[string]any)["spec"].(map[string]any)["panels"].([]any); len(one) != 1 {
		t.Errorf("a block's dashboard holds %d panels", len(one))
	}
	text := w.blocks(t, "ed", o.ID)[0].ID
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+text+"/dashboard", `{}`), 404, "not_found", "observation not found")
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+unknownID+"/dashboard", `{}`), 404, "not_found", "observation not found")
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/x/dashboard", `{}`), 400, "invalid_request", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/x/dashboard", `{}`), 400, "invalid_request", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{`), 400, "invalid_request", "")
	empty := w.create(t, ed, w.general, "Empty", textBlock("only words"))
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+empty.ID+"/dashboard", `{}`), 409, "observation_has_no_panels", "the observation has no live panel blocks to make a dashboard from")
	w.db.Exec(t, `DELETE FROM dashboards WHERE id = $1`, fresh)
	rec = w.api.do(t, "ed", http.MethodPost, path, `{}`)
	wantStatus(t, rec, http.StatusCreated)
	if remade := decode[map[string]any](t, rec)["dashboard"].(map[string]any)["id"]; remade == fresh || remade == first {
		t.Errorf("a deleted dashboard is made again: %v", remade)
	}
}

func TestADashboardMadeFromARunsPanelTakesItsChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	run := w.run(t, ed, nil, "why is checkout slow")
	w.chatOf(t, run)
	w.db.Exec(t, `UPDATE runs SET state = 'failed' WHERE id = $1`, run)
	o := w.create(t, ed, w.general, "Run panels", panelBlock(errorsPanel))
	block := w.blocks(t, "ed", o.ID)[0].ID
	w.db.Exec(t, `UPDATE observation_blocks SET run_id = $2 WHERE id = $1`, block, run)
	rec := w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+block+"/dashboard", `{}`)
	wantStatus(t, rec, http.StatusCreated)
	made := decode[map[string]any](t, rec)["dashboard"].(map[string]any)["id"].(string)
	if got := w.text(t, `SELECT coalesce(dashboard_id::text, '') FROM conversations WHERE id = $1`, run); got != made {
		t.Errorf("chat dashboard = %q, want %s", got, made)
	}
}

func TestPinningMarksTheObservationOnADashboardOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	board := w.dashboard(t, ed, w.general, "Board")
	run := w.run(t, ed, board, "why")
	o := w.create(t, ed, w.general, "Pinned")
	path := "/api/v1/observations/" + o.ID + "/pin"
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{}`), 409, "observation_has_no_dashboard", "the observation names no dashboard to pin to")
	w.db.Exec(t, `UPDATE observations SET run_id = $2, time_from = '2026-11-01T09:00:00Z', time_to = '2026-11-01T10:00:00Z' WHERE id = $1`, o.ID, run)
	rec := w.api.do(t, "ed", http.MethodGet, "/api/v1/observations/"+o.ID, "")
	if got := decode[envelopeJSON](t, rec).Observation; got.DashboardID == nil || *got.DashboardID != board.String() || got.Pinned || !got.CanPin {
		t.Errorf("before = %s", rec.Body)
	}
	rec = w.api.do(t, "ed", http.MethodPost, path, `{}`)
	wantStatus(t, rec, http.StatusCreated)
	pin := decode[map[string]string](t, rec)
	if pin["dashboard_id"] != board.String() || rec.Header().Get("Location") != "/api/v1/annotations/"+pin["annotation_id"] {
		t.Errorf("pin = %s %v", rec.Body, rec.Header())
	}
	if text := w.text(t, `SELECT text || '|' || array_to_string(tags, ',') || '|' || to_char(time_from AT TIME ZONE 'UTC', 'HH24:MI') FROM annotations WHERE id = $1`, pin["annotation_id"]); text != "Pinned /o/"+o.ID+"|finding|10:00" {
		t.Errorf("annotation = %q", text)
	}
	rec = w.api.do(t, "ed", http.MethodPost, path, `{"dashboard_id":"`+board.String()+`"}`)
	wantStatus(t, rec, http.StatusOK)
	if again := decode[map[string]string](t, rec); again["annotation_id"] != pin["annotation_id"] {
		t.Errorf("pinned twice: %v", again)
	}
	rec = w.api.do(t, "vi", http.MethodGet, "/api/v1/observations/"+o.ID, "")
	if got := decode[envelopeJSON](t, rec).Observation; !got.Pinned || got.CanPin {
		t.Errorf("viewer reads = %s", rec.Body)
	}
	other := w.dashboard(t, ed, w.general, "Other")
	wantError(t, w.api.do(t, "vi", http.MethodPost, path, `{"dashboard_id":"`+other.String()+`"}`), 403, "forbidden_role", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{"dashboard_id":"nope"}`), 400, "invalid_request", "dashboard_id must be a UUID")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{`), 400, "invalid_request", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/x/pin", `{}`), 400, "invalid_request", "")
	w.db.Exec(t, `ALTER TABLE observation_links RENAME TO observation_links_gone`)
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{"dashboard_id":"`+other.String()+`"}`), 500, "internal", "internal error")
	if n := w.count(t, `SELECT count(*) FROM annotations WHERE dashboard_id = $1`, other); n != 0 {
		t.Errorf("a pin that failed to record kept its annotation: %d", n)
	}
	w.db.Exec(t, `ALTER TABLE observation_links_gone RENAME TO observation_links`)
	w.db.Exec(t, `ALTER TABLE annotations RENAME TO annotations_gone`)
	w.db.Exec(t, `UPDATE runs SET state = 'failed' WHERE id = $1`, run)
	admin := w.user(t, "root", auth.RoleAdmin)
	if err := w.svc.Delete(ctxAs(t, admin), admin, id(t, o.ID)); err != nil {
		t.Fatal(err)
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "delete the pin of a deleted observation"), "observation_unpin_failed", "does not exist")
}

func TestAnObservationNeverNamesADashboardItsReaderCannotSee(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	personal, err := w.access.CreationFolder(ctxAs(t, ed), ed, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	private, shared := w.dashboard(t, ed, personal.ID, "Private"), w.dashboard(t, ed, w.general, "Shared")
	o := w.create(t, ed, w.general, "Moved out")
	w.db.Exec(t, `UPDATE observations SET run_id = $2 WHERE id = $1`, o.ID, w.run(t, ed, private, "why"))
	read, pin := "/api/v1/observations/"+o.ID, "/api/v1/observations/"+o.ID+"/pin"
	onto := func(dashboard pgtype.UUID) string { return `{"dashboard_id":"` + dashboard.String() + `"}` }
	for _, body := range []string{`{}`, onto(shared)} {
		wantStatus(t, w.api.do(t, "ed", http.MethodPost, pin, body), http.StatusCreated)
	}

	rec := w.api.do(t, "vi", http.MethodGet, read, "")
	if got := decode[envelopeJSON](t, rec).Observation; got.DashboardID != nil || got.Pinned || got.CanPin {
		t.Errorf("the reader is told about the hidden dashboard: %s", rec.Body)
	}
	for _, body := range []string{`{}`, onto(private), `{"dashboard_id":"0190a0a0-0000-7000-8000-0000000000ff"}`} {
		wantError(t, w.api.do(t, "vi", http.MethodPost, pin, body), 404, "not_found", "dashboard not found")
	}
	wantError(t, w.api.do(t, "vi", http.MethodPost, pin, onto(shared)), 403, "forbidden_role", "")
	if got := decode[envelopeJSON](t, w.api.do(t, "ed", http.MethodGet, read, "")).Observation; got.DashboardID == nil || !got.Pinned || !got.CanPin {
		t.Errorf("its owner reads %+v", got)
	}
}

func TestADashboardMadeFromPanelsThatShareAVariableHoldsItOnceAndTakesTheObservationsRange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	withVariable := func(title string) observations.BlockInput {
		return observations.BlockInput{Kind: observations.KindPanel, Body: json.RawMessage(`{"panel":{"type":"stat","title":"` + title + `","datasource":"prom","queries":[{"query":"vector($n)"}]},
			"variables":[{"name":"n","type":"custom","options":[{"text":"1","value":"1"}]}]}`)}
	}
	o := w.create(t, ed, w.general, "Shared", withVariable("One"), withVariable("Two"))
	w.db.Exec(t, `UPDATE observations SET time_from = '2026-11-01T09:00:00Z', time_to = '2026-11-01T10:00:00Z' WHERE id = $1`, o.ID)
	rec := w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/dashboard", `{}`)
	wantStatus(t, rec, http.StatusCreated)
	made := decode[struct {
		Version struct {
			Spec spec.Dashboard `json:"spec"`
		} `json:"version"`
	}](t, rec).Version.Spec
	if len(made.Panels) != 2 || len(made.Variables) != 1 || made.Variables[0].Name != "n" {
		t.Errorf("made %d panels with variables %+v, want both panels and the variable once", len(made.Panels), made.Variables)
	}
	if !strings.HasPrefix(made.Time.From, "2026-11-01T09:00:00") || !strings.HasPrefix(made.Time.To, "2026-11-01T10:00:00") {
		t.Errorf("time = %+v, want the observation's range", made.Time)
	}
}

func TestADashboardThatCannotBeRecordedOnItsObservationIsNotKept(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Unrecorded", panelBlock(errorsPanel))
	w.db.Exec(t, `ALTER TABLE observation_links ADD CONSTRAINT refuse_links CHECK (false) NOT VALID`)
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/dashboard", `{}`), 500, "internal", "internal error")
	if n := w.count(t, `SELECT count(*) FROM live_dashboards WHERE title = 'Unrecorded'`); n != 0 {
		t.Errorf("%d dashboards kept, want none", n)
	}
}
