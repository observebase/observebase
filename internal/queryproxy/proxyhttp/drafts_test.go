package proxyhttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	guuid "github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/internal/public"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

func draftPanel(id, ds, text string) map[string]any {
	return map[string]any{"id": id, "title": id, "type": "timeseries", "datasource": ds, "gridPos": map[string]int{"x": 0, "y": 0, "w": 12, "h": 8}, "queries": []map[string]any{{"ref": "A", "query": text}}}
}

func preview(body map[string]any) map[string]any {
	out := map[string]any{"dashboard_id": dashID, "version": 1, "panel_id": "ts", "panel": draftPanel("ts", "prom", "draft")}
	for k, v := range body {
		out[k] = v
	}
	return out
}

func TestPreviewRunsADraftPanelUnderDraftLimits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rec := e.post("viewer", "/api/v1/datasources/prom/preview", preview(map[string]any{"from": "2024-03-01T00:00:00Z", "to": "2024-03-01T01:00:00Z", "max_data_points": 60, "variables": map[string][]string{"job": {"db"}}}))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview = %d %s", rec.Code, rec.Body)
	}
	got := decode[dataJSON](t, rec)
	if got.Meta.StepMS != 60000 || len(got.Frames) != 1 || got.Frames[0].Labels["q"] != "draft" || got.Meta.Cached {
		t.Errorf("preview = %s", rec.Body)
	}
	run := e.prom.ran()
	if len(run) != 1 || run[0].Text != "draft" || run[0].Limits != queryproxy.DraftLimits || !run[0].Bounded {
		t.Errorf("draft ran as %+v", run)
	}
	capped := draftPanel("ts", "prom", "draft")
	capped["maxDataPoints"] = 30
	if got := decode[dataJSON](t, e.post("viewer", "/api/v1/datasources/prom/preview", preview(map[string]any{"from": "2024-03-01T00:00:00Z", "to": "2024-03-01T01:00:00Z", "max_data_points": 60, "panel": capped}))); got.Meta.StepMS != 120000 {
		t.Errorf("the panel's own cap wins: %+v", got.Meta)
	}
	again := decode[dataJSON](t, e.post("viewer", "/api/v1/datasources/prom/preview", preview(map[string]any{"from": "2024-03-01T00:00:00Z", "to": "2024-03-01T01:00:00Z", "max_data_points": 60, "variables": map[string][]string{"job": {"db"}}})))
	if again.Meta.Cached || len(e.prom.ran()) != 3 {
		t.Errorf("a preview is never cached: cached=%v, %d runs", again.Meta.Cached, len(e.prom.ran()))
	}
}

func TestPreviewRefusesKeysBadBodiesAndOtherDatasources(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	reusing := map[string]any{"id": "tbl", "title": "tbl", "type": "timeseries", "gridPos": map[string]int{"x": 0, "y": 8, "w": 12, "h": 8}, "queries": []map[string]any{{"source": map[string]string{"panel": "bad"}}}}
	text := map[string]any{"id": "tbl", "title": "t", "type": "text", "gridPos": map[string]int{"x": 0, "y": 8, "w": 12, "h": 8}, "content": "hi"}
	mixed := draftPanel("ts", "prom", "x")
	mixed["queries"] = []map[string]any{{"ref": "A", "query": "x", "datasource": "prom2"}}
	viaVar := draftPanel("ts", "${ds}", "x")
	mixedVar := draftPanel("ts", "prom", "x")
	mixedVar["queries"] = []map[string]any{{"ref": "A", "query": "x", "datasource": "${ds}"}}
	invalid := draftPanel("ts", "prom", "x")
	invalid["type"] = "nope"
	timeFrom := draftPanel("ts", "prom", "x")
	timeFrom["timeFrom"] = "now-500d"
	cases := []struct {
		name    string
		as, uid string
		body    any
		status  int
		code    string
		message string
	}{
		{"key", "key", "prom", preview(nil), 403, "user_session_required", "the draft preview is for signed-in users; MCP clients and scripts use query_range"},
		{"empty body", "viewer", "prom", "", 400, "invalid_request", "request body is empty; send a JSON object"},
		{"bad id", "viewer", "prom", preview(map[string]any{"dashboard_id": "x"}), 400, "invalid_request", "dashboard_id must be a UUID"},
		{"bad version", "viewer", "prom", preview(map[string]any{"version": 0}), 400, "invalid_request", "version must be a positive 32-bit integer"},
		{"no panel id", "viewer", "prom", preview(map[string]any{"panel_id": ""}), 400, "invalid_request", "panel_id must be from 1 to 64 characters"},
		{"long panel id", "viewer", "prom", preview(map[string]any{"panel_id": strings.Repeat("p", 65)}), 400, "invalid_request", "panel_id must be from 1 to 64 characters"},
		{"panel not an object", "viewer", "prom", preview(map[string]any{"panel": []int{}}), 400, "invalid_request", "panel must be a JSON object"},
		{"unnamed variable", "viewer", "prom", preview(map[string]any{"variables": map[string][]string{"": {"x"}}}), 400, "invalid_request", "variables needs non-empty names"},
		{"empty variable", "viewer", "prom", preview(map[string]any{"variables": map[string][]string{"job": {}}}), 400, "invalid_request", "variables.job needs at least one value"},
		{"unknown datasource", "viewer", "nope", preview(nil), 404, "not_found", "datasource not found"},
		{"unknown version", "viewer", "prom", preview(map[string]any{"version": 9}), 404, "not_found", "dashboard not found"},
		{"other panel id", "viewer", "prom", preview(map[string]any{"panel": draftPanel("other", "prom", "x")}), 400, "invalid_request", "the panel's id must be ts"},
		{"not a data panel", "viewer", "prom", preview(map[string]any{"panel_id": "tbl", "panel": text}), 400, "invalid_request", "only data panels can be previewed"},
		{"reuse", "viewer", "prom", preview(map[string]any{"panel_id": "tbl", "panel": reusing}), 400, "invalid_request", "a panel that reuses another panel's results has no preview"},
		{"other panel datasource", "viewer", "prom", preview(map[string]any{"panel": draftPanel("ts", "prom2", "x")}), 400, "invalid_request", "the panel's datasource must be prom"},
		{"other query datasource", "viewer", "prom", preview(map[string]any{"panel": mixed}), 400, "invalid_request", "every query of the panel must use datasource prom"},
		{"variable resolving elsewhere", "viewer", "prom", preview(map[string]any{"panel": viaVar, "variables": map[string][]string{"ds": {"prom2"}}}), 400, "invalid_request", "the panel's datasource must be prom"},
		{"query variable resolving elsewhere", "viewer", "prom", preview(map[string]any{"panel": mixedVar, "variables": map[string][]string{"ds": {"prom2"}}}), 400, "invalid_request", "every query of the panel must use datasource prom"},
		{"bad time", "viewer", "prom", preview(map[string]any{"from": "soon"}), 400, "invalid_request", "invalid request: from is not a valid time"},
		{"long panel range", "viewer", "prom", preview(map[string]any{"panel": timeFrom}), 400, "invalid_request", "invalid request: the time range must be at most 400 days"},
		{"datasource down", "viewer", "prom", preview(map[string]any{"panel": draftPanel("ts", "prom", "down")}), 502, "datasource_unavailable", "datasource unavailable: secret host 10.0.0.1 refused"},
		{"unknown variable", "viewer", "prom", preview(map[string]any{"variables": map[string][]string{"nope": {"x"}}}), 400, "invalid_request", `unknown variable: "nope"`},
		{"few points", "viewer", "prom", preview(map[string]any{"max_data_points": 5}), 400, "invalid_request", "invalid request: max_data_points must be an integer from 10 to 11000"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantError(t, e.post(c.as, "/api/v1/datasources/"+c.uid+"/preview", c.body), c.status, c.code, c.message)
		})
	}
	rec := e.post("viewer", "/api/v1/datasources/prom/preview", preview(map[string]any{"panel": invalid}))
	if body := decode[struct {
		Code   string       `json:"code"`
		Error  string       `json:"error"`
		Issues []spec.Issue `json:"issues"`
	}](t, rec); rec.Code != 422 || body.Code != "invalid_spec" || body.Error != "the draft panel is not valid" || len(body.Issues) == 0 {
		t.Errorf("invalid panel = %d %s", rec.Code, rec.Body)
	}
	if len(e.prom.ran()) != 1 {
		t.Errorf("only the failing draft ran: %+v", e.prom.ran())
	}
}

func TestPreviewNeedsCommentOnTheDashboard(t *testing.T) {
	t.Parallel()
	cases := []struct {
		access  folders.DashboardAccess
		err     error
		status  int
		code    string
		message string
	}{
		{folders.DashboardAccess{Abilities: folders.Abilities{View: true}}, nil, 403, forbidden.Code, forbidden.RoleMessage},
		{folders.DashboardAccess{}, folders.ErrForbidden, 403, forbidden.Code, forbidden.RoleMessage},
		{folders.DashboardAccess{}, folders.ErrNotFound, 404, "not_found", "dashboard not found"},
		{folders.DashboardAccess{}, folders.ErrNoAccess, 404, "not_found", "dashboard not found"},
		{folders.DashboardAccess{}, errors.New("db down"), 500, "internal", "internal error"},
	}
	for _, c := range cases {
		e := newEnv(t)
		e.access.access, e.access.err = c.access, c.err
		wantError(t, e.post("viewer", "/api/v1/datasources/prom/preview", preview(nil)), c.status, c.code, c.message)
	}
}

func TestBuildRoutesServeTheRequestersBuildUncached(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	base := "/api/v1/runs/" + dashID + "/build"
	first := decode[dataJSON](t, e.get("viewer", base+"/panels/tbl/data"))
	second := decode[dataJSON](t, e.get("viewer", base+"/panels/tbl/data"))
	if first.Meta.Cached || second.Meta.Cached || len(e.prom.ran()) != 2 {
		t.Errorf("a build is never cached: %v %v %d", first.Meta.Cached, second.Meta.Cached, len(e.prom.ran()))
	}
	if run := e.prom.ran()[0]; run.Limits != queryproxy.DraftLimits || !run.Bounded {
		t.Errorf("a build runs under draft limits: %+v", run)
	}
	if got := decode[valuesResponse](t, e.get("viewer", base+"/variables/env/values")); !reflect.DeepEqual(got.Values, []string{"prod", "dev"}) {
		t.Errorf("values = %+v", got)
	}
	cases := []struct {
		as, target string
		status     int
		code, msg  string
	}{
		{"key", base + "/panels/tbl/data", 403, "user_session_required", userSessionRequiredMessage},
		{"key", base + "/variables/env/values", 403, "user_session_required", userSessionRequiredMessage},
		{"viewer", "/api/v1/runs/x/build/panels/tbl/data", 400, "invalid_request", "invalid request: id must be a UUID"},
		{"viewer", base + "/panels/tbl/data?max=1", 400, "invalid_request", "invalid request: unknown query parameter"},
		{"viewer", base + "/variables/env/values?max_data_points=10", 400, "invalid_request", "invalid request: unknown query parameter"},
	}
	for _, c := range cases {
		wantError(t, e.get(c.as, c.target), c.status, c.code, c.msg)
	}
	for _, c := range []struct {
		err       error
		status    int
		code, msg string
	}{
		{dashboards.ErrBuildNotFound, 404, "not_found", "build not found"},
		{errors.New("db"), 500, "internal", "internal error"},
	} {
		e.builds.err = c.err
		wantError(t, e.get("viewer", base+"/panels/tbl/data"), c.status, c.code, c.msg)
		wantError(t, e.get("viewer", base+"/variables/env/values"), c.status, c.code, c.msg)
	}
}

type fakeFindings struct {
	evidence answers.Evidence
	err      error
}

func (f *fakeFindings) EvidenceDashboard(context.Context, auth.Principal, pgtype.UUID) (answers.Evidence, error) {
	return f.evidence, f.err
}

func TestAnswerDataRunsTheCheckedQueryInItsWindow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	source := &fakeFindings{evidence: answers.Evidence{Dashboard: board(), Windows: map[string]answers.Window{"tbl": {From: t0, To: t0.Add(time.Hour)}}}}
	NewAnswerData(e.h, source).Register(e.api)
	base := "/api/v1/runs/" + dashID + "/answer/panels/"
	rec := e.get("viewer", base+"tbl/data")
	got := decode[dataJSON](t, rec)
	if rec.Code != 200 || got.Meta.From != "2024-03-01T00:00:00Z" || got.Meta.To != "2024-03-01T01:00:00Z" {
		t.Errorf("answer data = %d %+v", rec.Code, got.Meta)
	}
	moved := decode[dataJSON](t, e.get("viewer", base+"tbl/data?from=2024-03-02T00:00:00Z&to=2024-03-02T01:00:00Z"))
	if moved.Meta.From != "2024-03-02T00:00:00Z" {
		t.Errorf("an explicit range wins: %+v", moved.Meta)
	}
	if gone := e.get("viewer", "/api/v1/findings/"+dashID+"/panels/tbl/data"); gone.Code != http.StatusNotFound {
		t.Errorf("the finding data route = %d, want 404", gone.Code)
	}
	wantError(t, e.get("key", base+"tbl/data"), 403, "user_session_required", answerSessionRequiredMessage)
	wantError(t, e.get("viewer", base+"tbl/data?query=x"), 403, "query_not_in_spec", "the query proxy only runs saved panel queries")
	wantError(t, e.get("viewer", base+"tbl/data?x=1"), 400, "invalid_request", "invalid request: unknown query parameter")
	wantError(t, e.get("viewer", "/api/v1/runs/x/answer/panels/tbl/data"), 400, "invalid_request", "invalid request: id must be a UUID")
	for _, c := range []struct {
		err       error
		status    int
		code, msg string
	}{
		{answers.ErrNotFound, 404, "not_found", "finding not found"},
		{errors.New("db"), 500, "internal", "internal error"},
	} {
		source.err = c.err
		wantError(t, e.get("viewer", base+"tbl/data"), c.status, c.code, c.msg)
	}
}

type fakeProposals struct {
	dashboard *spec.Dashboard
	err       error
}

func (p *fakeProposals) PreviewDashboard(context.Context, auth.Principal, pgtype.UUID) (*spec.Dashboard, error) {
	return p.dashboard, p.err
}

func TestProposalDataReadsTheHeadRevisionUncached(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	source := &fakeProposals{dashboard: board()}
	NewProposalData(e.h, source).Register(e.api)
	base := "/api/v1/proposals/" + dashID
	for range 2 {
		if got := decode[dataJSON](t, e.get("viewer", base+"/panels/tbl/data")); got.Meta.Cached {
			t.Error("a proposal is never cached")
		}
	}
	if run := e.prom.ran(); len(run) != 2 || run[0].Limits != queryproxy.DraftLimits {
		t.Errorf("runs = %+v", run)
	}
	if got := decode[valuesResponse](t, e.get("viewer", base+"/variables/job/values")); !reflect.DeepEqual(got.Values, []string{"api", "db"}) || got.Cached {
		t.Errorf("values = %+v", got)
	}
	wantError(t, e.get("key", base+"/panels/tbl/data"), 403, "user_session_required", proposalSessionRequiredMessage)
	wantError(t, e.get("viewer", base+"/panels/tbl/data?sql=1"), 403, "query_not_in_spec", "the query proxy only runs saved panel queries")
	wantError(t, e.get("viewer", base+"/variables/job/values?max_data_points=10"), 400, "invalid_request", "invalid request: unknown query parameter")
	wantError(t, e.get("viewer", "/api/v1/proposals/x/panels/tbl/data"), 400, "invalid_request", "invalid request: id must be a UUID")
	for _, c := range []struct {
		err       error
		status    int
		code, msg string
	}{
		{proposals.ErrNotFound, 404, "not_found", "proposal not found"},
		{context.DeadlineExceeded, 504, "query_timeout", "query timed out"},
		{errors.New("db"), 500, "internal", "internal error"},
	} {
		source.err = c.err
		wantError(t, e.get("viewer", base+"/panels/tbl/data"), c.status, c.code, c.msg)
	}
	if len(e.h.slots.held) != 0 {
		t.Errorf("a refused proposal read keeps no slot: %v", e.h.slots.held)
	}
}

type fakeObservations struct {
	dashboard *spec.Dashboard
	folder    folders.Folder
	err       error
	panel     json.RawMessage
}

func (o *fakeObservations) PanelData(context.Context, auth.Principal, pgtype.UUID) (*spec.Dashboard, folders.Folder, error) {
	return o.dashboard, o.folder, o.err
}

func (o *fakeObservations) DraftPanelData(_ context.Context, _ auth.Principal, _, _ pgtype.UUID, panel json.RawMessage) (*spec.Dashboard, folders.Folder, error) {
	o.panel = panel
	return o.dashboard, o.folder, o.err
}

func blockBoard() *spec.Dashboard {
	return &spec.Dashboard{SpecVersion: spec.Version, Title: "Block", Time: spec.TimeRange{From: "now-1h", To: "now"}, Panels: []spec.Panel{panel(observations.BlockPanelID, spec.Table, "prom", q("A", "block"))}}
}

func TestObservationBlocksServeStoredAndDraftPanels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	source := &fakeObservations{dashboard: blockBoard()}
	NewObservationData(e.h, source).Register(e.api)
	data := "/api/v1/blocks/" + dashID + "/data"
	previewPath := "/api/v1/observations/" + dashID + "/blocks/preview"
	if got := decode[dataJSON](t, e.get("viewer", data)); len(got.Frames) != 1 || got.Frames[0].Labels["q"] != "block" {
		t.Errorf("block data = %+v", got)
	}
	body := map[string]any{"block_id": otherID, "panel": map[string]string{"type": "table"}, "from": "now-2h", "to": "now"}
	if rec := e.post("viewer", previewPath, body); rec.Code != 200 || string(source.panel) != `{"type":"table"}` {
		t.Errorf("block preview = %d %s, panel %s", rec.Code, rec.Body, source.panel)
	}
	if run := e.prom.ran(); len(run) != 2 || run[1].Limits != queryproxy.DraftLimits || run[1].Range.To.Sub(run[1].Range.From) != 2*time.Hour {
		t.Errorf("runs = %+v", run)
	}
	cases := []struct {
		as, method, target string
		body               any
		status             int
		code, msg          string
	}{
		{"key", "GET", data, nil, 403, "user_session_required", observationSessionRequiredMessage},
		{"key", "POST", previewPath, body, 403, "user_session_required", blockPreviewSessionRequiredMessage},
		{"viewer", "GET", data + "?q=1", nil, 403, "query_not_in_spec", "the query proxy only runs saved panel queries"},
		{"viewer", "GET", data + "?x=1", nil, 400, "invalid_request", "invalid request: unknown query parameter"},
		{"viewer", "GET", "/api/v1/blocks/x/data", nil, 400, "invalid_request", "invalid request: id must be a UUID"},
		{"viewer", "POST", "/api/v1/observations/x/blocks/preview", body, 400, "invalid_request", "id must be a UUID"},
		{"viewer", "POST", previewPath, map[string]any{"block_id": "x", "panel": map[string]string{}}, 400, "invalid_request", "block_id must be a UUID"},
		{"viewer", "POST", previewPath, map[string]any{"panel": "x"}, 400, "invalid_request", "panel must be a JSON object"},
		{"viewer", "POST", previewPath, map[string]any{"panel": map[string]string{}, "variables": map[string][]string{"": {"x"}}}, 400, "invalid_request", "variables needs non-empty names"},
		{"viewer", "POST", previewPath, map[string]any{"panel": map[string]string{}, "tz": "Mars/Base"}, 400, "invalid_request", "invalid request: tz is not a known time zone"},
		{"viewer", "POST", previewPath, "{", 400, "invalid_request", "request body is not valid JSON; send one JSON object"},
	}
	for _, c := range cases {
		wantError(t, e.do(c.as, c.method, c.target, c.body), c.status, c.code, c.msg)
	}
	for _, c := range []struct {
		err       error
		status    int
		code, msg string
		draftMsg  string
	}{
		{observations.ErrNotFound, 404, "not_found", "block not found", "observation not found"},
		{folders.ErrForbidden, 403, forbidden.Code, forbidden.RoleMessage, forbidden.RoleMessage},
		{context.Canceled, 500, "internal", "internal error", "internal error"},
		{errors.New("db"), 500, "internal", "internal error", "internal error"},
	} {
		source.err = c.err
		wantError(t, e.get("viewer", data), c.status, c.code, c.msg)
		wantError(t, e.post("viewer", previewPath, body), c.status, c.code, c.draftMsg)
	}
	for _, issues := range [][]spec.Issue{nil, {{Path: "/type", Code: "invalid", Message: "bad"}}} {
		source.err = &observations.InvalidInputError{Code: "invalid_panel", Message: "the panel is not valid", Issues: issues}
		rec := e.post("viewer", previewPath, body)
		got := decode[struct {
			Error  string       `json:"error"`
			Code   string       `json:"code"`
			Issues []spec.Issue `json:"issues"`
		}](t, rec)
		want := issues
		if want == nil {
			want = []spec.Issue{}
		}
		if rec.Code != 422 || got.Code != "invalid_panel" || got.Error != "the panel is not valid" || !reflect.DeepEqual(got.Issues, want) {
			t.Errorf("invalid draft = %d %s", rec.Code, rec.Body)
		}
	}
}

type fakeLinks struct {
	resolved public.Resolved
	err      error
}

func (l *fakeLinks) Resolve(context.Context, string) (public.Resolved, error) {
	return l.resolved, l.err
}

func publicEnv(t *testing.T, mode public.Mode) (*env, *fakeLinks) {
	t.Helper()
	e := newEnv(t)
	links := &fakeLinks{resolved: public.Resolved{LinkID: uuid(t, otherID), DashboardID: uuid(t, dashID), Version: 1, Mode: mode, Selections: map[string][]string{"job": {"api"}}}}
	NewPublicData(e.h, links).RegisterPublic(e.public)
	return e, links
}

const publicData = "/api/v1/public/tok/panels/"

func TestPublicDataHidesQueryTextAndDatasourceErrors(t *testing.T) {
	t.Parallel()
	e, _ := publicEnv(t, public.ModeFrozen)
	rec := e.get("", publicData+"ts/data?var-job=db")
	got := decode[dataJSON](t, rec)
	if rec.Code != 200 || len(got.Meta.Queries) != 1 || got.Meta.Queries[0].Executed != "" || got.Frames[0].Labels["q"] != `up{job="api"}` {
		t.Errorf("public data = %d %s", rec.Code, rec.Body)
	}
	if again := decode[dataJSON](t, e.get("", publicData+"ts/data")); !again.Meta.Cached {
		t.Error("a public panel is cached")
	}
	cases := []struct {
		target    string
		status    int
		code, msg string
		ref       string
	}{
		{"bad/data", 422, "query_invalid", "a query of this panel is not valid", "A"},
		{"down/data", 502, "datasource_unavailable", "a datasource is unavailable", "A"},
		{"slow/data", 504, "query_timeout", "a query timed out", "A"},
		{"nope/data", 404, "panel_not_found", "panel not found", ""},
		{"ts/data?from=soon", 400, "invalid_request", "the request is not valid", ""},
		{"ts/data?query=up", 403, "query_not_in_spec", "the query proxy only runs saved panel queries", ""},
	}
	for _, c := range cases {
		rec := e.get("", publicData+c.target)
		got := decode[errorBody](t, rec)
		if rec.Code != c.status || got.Code != c.code || got.Error != c.msg || got.Ref != c.ref {
			t.Errorf("%s = %d %+v", c.target, rec.Code, got)
		}
	}
	if publicFailureMessage("something_new") != "the request failed" {
		t.Error("an unlisted code gets the generic message")
	}
}

func TestPublicLinksResolveOrAnswerNotFound(t *testing.T) {
	t.Parallel()
	e, links := publicEnv(t, public.ModeFrozen)
	links.err = public.ErrNotFound
	wantError(t, e.get("", publicData+"ts/data"), 404, "not_found", "public link not found")
	links.err = errors.New("db")
	wantError(t, e.get("", publicData+"ts/data"), 500, "internal", "internal error")
	links.err = nil
	links.resolved.Version = 7
	wantError(t, e.get("", publicData+"ts/data"), 404, "not_found", "public link not found")
	links.resolved.Version = 1
	user := board()
	user.Panels = append(user.Panels, panel("me", spec.Table, "prom", q("A", "${__user.id}")))
	e.specs.versions[1] = user
	wantError(t, e.get("", publicData+"ts/data"), 404, "not_found", "public link not found")
	restricted := board()
	restricted.Panels = append(restricted.Panels, panel("s", spec.Table, "secret", q("A", "x")))
	e.specs.versions[1] = restricted
	e.h.caches = newCaches(e.h.logger)
	wantError(t, e.get("", publicData+"ts/data"), 404, "not_found", "public link not found")
	e.specs.err = errors.New("db")
	e.h.caches = newCaches(e.h.logger)
	wantError(t, e.get("", publicData+"ts/data"), 500, "internal", "internal error")
}

func TestPublicSlotsAreKeyedByTheLink(t *testing.T) {
	t.Parallel()
	e, links := publicEnv(t, public.ModeFrozen)
	for range maxInFlightPerPrincipal {
		if _, ok := e.h.slots.acquire(publicSlot(links.resolved)); !ok {
			t.Fatal("refused below the cap")
		}
	}
	wantError(t, e.get("", publicData+"ts/data"), 429, "too_many_requests", "too many in-flight query requests")
	if rec := e.get("viewer", path("ts")); rec.Code != 200 {
		t.Errorf("a signed-in reader is not held back by a link: %d", rec.Code)
	}
}

func TestAFreePublicLinkAcceptsOnlyComputedOptions(t *testing.T) {
	t.Parallel()
	e, _ := publicEnv(t, public.ModeFree)
	got := decode[dataJSON](t, e.get("", publicData+"ts/data?var-job=db"))
	if len(got.Frames) != 1 || got.Frames[0].Labels["q"] != `up{job="db"}` {
		t.Errorf("free link = %+v", got)
	}
	wantError(t, e.get("", publicData+"ts/data?var-job=zzz"), 400, "selection_not_allowed", "a variable value is not one this public link allows")
	if got := decode[valuesResponse](t, e.get("", "/api/v1/public/tok/variables/env/values?var-job=db")); !reflect.DeepEqual(got.Values, []string{"prod", "dev"}) {
		t.Errorf("env values = %+v", got)
	}
	e.prom.values = func(datasource.Query) ([]string, error) {
		return nil, datasource.Errorf(datasource.ErrUnavailable, "secret")
	}
	e.h.caches = newCaches(e.h.logger)
	wantError(t, e.get("", publicData+"ts/data?var-job=db"), 502, "datasource_unavailable", "a datasource is unavailable")
	wantError(t, e.get("", "/api/v1/public/tok/variables/env/values?from=x"), 400, "invalid_request", "the request is not valid")
	wantError(t, e.get("", "/api/v1/public/tok/variables/env/values?max_data_points=10"), 400, "invalid_request", "the request is not valid")
}

func TestAPublicDatasourceVariableStaysFrozen(t *testing.T) {
	t.Parallel()
	e, links := publicEnv(t, public.ModeFree)
	links.resolved.Selections = map[string][]string{"job": {"api"}, "ds": {"prom"}}
	rec := e.get("", "/api/v1/public/tok/variables/ds/values?var-ds=prom2")
	if got := decode[valuesResponse](t, rec); rec.Code != 200 || !reflect.DeepEqual(got, valuesResponse{Values: []string{"prom"}}) {
		t.Errorf("ds values = %d %s", rec.Code, rec.Body)
	}
	via := decode[dataJSON](t, e.get("", publicData+"via/data?var-ds=prom2"))
	if len(via.Frames) != 1 || len(e.prom2.ran()) != 0 {
		t.Errorf("the panel ran on %d prom2 queries", len(e.prom2.ran()))
	}
	wantError(t, e.get("", "/api/v1/public/tok/variables/ds/values?from=soon"), 400, "invalid_request", "the request is not valid")
	if got := decode[valuesResponse](t, e.get("", "/api/v1/public/tok/variables/job/values")); !reflect.DeepEqual(got.Values, []string{"api", "db"}) {
		t.Errorf("job values = %+v", got)
	}
	links.resolved.Selections = map[string][]string{"job": {"api"}, "ds": {"gone"}}
	wantError(t, e.get("", "/api/v1/public/tok/variables/ds/values"), 400, "invalid_request", "the request is not valid")
}

func TestVariableOptionsReadsASavedVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	got, err := e.h.VariableOptions(viewerCtx(), uuid(t, dashID), 1, board(), "job", nil)
	if err != nil || !reflect.DeepEqual(got, []string{"api", "db"}) {
		t.Errorf("VariableOptions = %v, %v", got, err)
	}
	restricted := board()
	restricted.Panels = append(restricted.Panels, panel("s", spec.Table, "secret", q("A", "x")))
	if _, err := e.h.VariableOptions(viewerCtx(), uuid(t, dashID), 1, restricted, "job", nil); !errors.Is(err, dashboards.ErrNotFound) {
		t.Errorf("restricted = %v", err)
	}
	badTime := board()
	badTime.Time.From = "soon"
	if _, err := e.h.VariableOptions(viewerCtx(), uuid(t, dashID), 1, badTime, "job", nil); err == nil || err.Error() != "invalid request: from is not a valid time" {
		t.Errorf("bad time = %v", err)
	}
	for range maxInFlightPerPrincipal {
		e.h.slots.acquire("u1")
	}
	if _, err := e.h.VariableOptions(viewerCtx(), uuid(t, dashID), 1, board(), "job", nil); !errors.Is(err, errTooManyInFlight) {
		t.Errorf("busy = %v", err)
	}
}

func TestOptionsReadWithAGrantAreNotServedToAUserWithoutIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	granted := &fakeDS{typ: "prometheus"}
	if err := e.reg.Put(t.Context(), datasource.Instance{UID: "orders", Datasource: granted, Audience: datasource.AudienceAdmins}); err != nil {
		t.Fatal(err)
	}
	holder := auth.Principal{Kind: auth.KindUser, ID: "7a1f3f3e-6d0c-4f0e-9a5e-0d4e3d7f1b11", Role: auth.RoleViewer}
	e.reg.GrantWith(func(_ context.Context, id guuid.UUID) ([]string, error) {
		if id.String() == holder.ID {
			return []string{"orders"}, nil
		}
		return nil, nil
	})
	as := func(p auth.Principal, a datasource.Audience) context.Context {
		return datasource.WithAccess(auth.WithPrincipal(t.Context(), p), datasource.Access{By: p, Audience: a})
	}
	scope := func(ctx context.Context) string {
		_, _, scope := e.h.cacheScope(ctx, loadedVersion{dashboard: board()})
		return scope
	}
	viewer := principals["viewer"]
	if scope(as(viewer, "")) != "" || scope(as(holder, datasource.AudienceEveryone)) != "" {
		t.Error("readers without a grant do not share one cache")
	}
	if held := scope(as(holder, "")); held == "" || held == scope(as(principals["admin"], "")) {
		t.Errorf("a grant's reads are cached with scope %q", held)
	}

	d := board()
	d.Variables = append(d.Variables, spec.Variable{Name: "picked", Type: spec.QueryVariable, Datasource: "${ds}", Query: "label_values(job)"})
	picked := map[string][]string{"ds": {"orders"}}
	if _, err := e.h.VariableOptions(as(holder, ""), uuid(t, dashID), 1, d, "picked", picked); err != nil {
		t.Fatalf("the holder of the grant = %v", err)
	}
	for name, ctx := range map[string]context.Context{"another user": as(viewer, ""), "a run that everyone reads": as(holder, datasource.AudienceEveryone)} {
		if got, err := e.h.VariableOptions(ctx, uuid(t, dashID), 1, d, "picked", picked); err == nil {
			t.Errorf("%s got the options %v", name, got)
		}
	}
}

func TestOneRequestReadsWithTheGrantsThatItsCacheScopeNames(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	restricted := &fakeDS{typ: "prometheus", values: func(datasource.Query) ([]string, error) { return []string{"restricted"}, nil }}
	if err := e.reg.Put(t.Context(), datasource.Instance{UID: "aaa-orders", Datasource: restricted, Audience: datasource.AudienceAdmins}); err != nil {
		t.Fatal(err)
	}
	holder := auth.Principal{Kind: auth.KindUser, ID: "7a1f3f3e-6d0c-4f0e-9a5e-0d4e3d7f1b11", Role: auth.RoleViewer}
	failed := false
	e.reg.GrantWith(func(_ context.Context, id guuid.UUID) ([]string, error) {
		switch {
		case id.String() != holder.ID:
			return nil, nil
		case !failed:
			failed = true
			return nil, context.DeadlineExceeded
		}
		return []string{"aaa-orders"}, nil
	})
	d := board()
	d.Variables[1].Default = nil
	d.Variables = append(d.Variables, spec.Variable{Name: "picked", Type: spec.QueryVariable, Datasource: "${ds}", Query: "label_values(job)"})
	options := func(p auth.Principal) string {
		ctx := datasource.WithAccess(auth.WithPrincipal(t.Context(), p), datasource.Access{By: p})
		got, err := e.h.VariableOptions(ctx, uuid(t, dashID), 1, d, "picked", nil)
		return fmt.Sprint(got, err)
	}
	if got := options(holder); !failed || strings.Contains(got, "restricted") {
		t.Errorf("the request whose grants were not read got %s", got)
	}
	if got := options(principals["viewer"]); strings.Contains(got, "restricted") {
		t.Errorf("a viewer without a grant got %s", got)
	}
	if got := options(holder); !strings.Contains(got, "restricted") {
		t.Errorf("the holder of the grant got %s", got)
	}
	if got := options(principals["viewer"]); strings.Contains(got, "restricted") {
		t.Errorf("a viewer got what the grant read: %s", got)
	}
}

func TestFreezeStoresOnePanelsDataWithinTheSnapshotCap(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	by := principals["viewer"]
	d := board()
	d.Panels = append(d.Panels, panel("me", spec.Table, "prom", q("A", "${__user.id}")))
	frozen, err := e.h.Freeze(viewerCtx(), by, d, "via", t0, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	body := decode[dataJSON](t, recorderOf(frozen.Data))
	if !frozen.UserScoped || !reflect.DeepEqual(frozen.Datasources, []string{"prom"}) || body.Meta.From != "2024-03-01T00:00:00Z" || len(body.Frames) != 1 {
		t.Errorf("frozen = %+v / %s", frozen, frozen.Data)
	}
	if run := e.prom.ran(); run[0].Limits != queryproxy.DraftLimits {
		t.Errorf("a freeze runs under draft limits: %+v", run[0])
	}
	cases := []struct {
		name  string
		d     *spec.Dashboard
		panel string
		want  string
		is    error
	}{
		{"unknown panel", board(), "nope", `panel not found: "nope"`, queryproxy.ErrPanelNotFound},
		{"too large", board(), "huge", observations.ErrSnapshotTooLarge.Error(), observations.ErrSnapshotTooLarge},
		{"bad zone", zonedBoard("Mars/Base"), "ts", "invalid request: the dashboard time zone is not known", queryproxy.ErrInvalidRequest},
		{"failing query", board(), "bad", "", datasource.ErrInvalidQuery},
	}
	for _, c := range cases {
		_, err := e.h.Freeze(viewerCtx(), by, c.d, c.panel, t0, t0.Add(time.Hour))
		if !errors.Is(err, c.is) || (c.want != "" && err.Error() != c.want) {
			t.Errorf("%s = %v", c.name, err)
		}
	}
	if _, err := e.h.Freeze(viewerCtx(), by, board(), "ts", t0.Add(-500*24*time.Hour), t0); err == nil || err.Error() != "invalid request: the time range must be at most 400 days" {
		t.Errorf("long range = %v", err)
	}
	empty := board()
	empty.Variables[0].Query = "none"
	e.prom.values = func(q datasource.Query) ([]string, error) {
		if q.Text == "none" {
			return []string{}, nil
		}
		return []string{"api"}, nil
	}
	if _, err := e.h.Freeze(viewerCtx(), by, empty, "ts", t0, t0.Add(time.Hour)); !errors.Is(err, queryproxy.ErrVariableEmpty) {
		t.Errorf("empty variable = %v", err)
	}
	for range maxInFlightPerPrincipal {
		e.h.slots.acquire("u1")
	}
	if _, err := e.h.Freeze(viewerCtx(), by, board(), "ts", t0, t0.Add(time.Hour)); !errors.Is(err, queryproxy.ErrUpstreamBusy) {
		t.Errorf("busy = %v", err)
	}
}

func zonedBoard(zone string) *spec.Dashboard {
	d := board()
	d.Timezone = zone
	return d
}

func TestPanelDataSendsAChartOnlyWithinTheAppCap(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	req := func(panelID string) queryproxy.Request {
		return queryproxy.Request{Dashboard: board(), PanelID: panelID, Range: datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}, MaxDataPoints: 60, Selections: map[string]queryproxy.Selection{"job": {Values: []string{"api"}}, "ds": {Values: []string{"prom"}}, "env": {Values: []string{"prod"}}}}
	}
	got, err := PanelData(viewerCtx(), e.runner, nil, req("tbl"), true)
	if err != nil || got.Oversize != 0 || got.Result.Kind != queryproxy.KindInstant {
		t.Fatalf("PanelData = %+v, %v", got, err)
	}
	if body := decode[dataJSON](t, recorderOf(got.Body)); len(body.Frames) != 1 || body.Meta.Kind != "instant" {
		t.Errorf("body = %s", got.Body)
	}
	if got, err := PanelData(viewerCtx(), e.runner, nil, req("ts"), false); err != nil || got.Body != nil || got.Result.Step != time.Minute {
		t.Errorf("without body = %+v, %v", got, err)
	}
	big, err := PanelData(viewerCtx(), e.runner, nil, req("huge"), true)
	if err != nil || big.Body != nil || big.Oversize <= MaxAppDataBytes {
		t.Errorf("oversize = %d, %v", big.Oversize, err)
	}
	if _, err := PanelData(viewerCtx(), e.runner, nil, req("bad"), true); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("failure = %v", err)
	}
}

type exemplarDS struct {
	*fakeDS
	exemplars []datasource.Frame
}

func (x *exemplarDS) QueryExemplars(context.Context, datasource.Query, datasource.TimeRange, time.Duration) ([]datasource.Frame, error) {
	return x.exemplars, nil
}

func TestPanelExemplarsAreSentBesideTheFramesUnlessTheyCannotBeConverted(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.DiscardHandler)
	source := &exemplarDS{fakeDS: &fakeDS{typ: "prometheus"}, exemplars: []datasource.Frame{series(map[string]string{"trace_id": "a"}, t0, 1.0)}}
	reg, err := datasource.NewRegistry(logger, datasource.Instance{UID: "prom", Datasource: source})
	if err != nil {
		t.Fatal(err)
	}
	runner := queryproxy.NewRunner(reg, logger)
	req := queryproxy.Request{Dashboard: board(), PanelID: "ex", Range: datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}, MaxDataPoints: 60, Exemplars: true, Selections: map[string]queryproxy.Selection{"job": {Values: []string{"api"}}, "ds": {Values: []string{"prom"}}, "env": {Values: []string{"prod"}}}}
	got, err := PanelData(viewerCtx(), runner, logger, req, true)
	if err != nil {
		t.Fatal(err)
	}
	if body := decode[dataJSON](t, recorderOf(got.Body)); len(body.Exemplars) != 1 || body.Exemplars[0].Labels["trace_id"] != "a" || body.Meta.Queries[0].Exemplars != "ok" {
		t.Errorf("exemplars = %s", got.Body)
	}
	source.exemplars = []datasource.Frame{{Fields: []datasource.Field{{Name: "Time", Type: datasource.FieldTime, Values: []any{t0}}, {Name: "Seen", Type: datasource.FieldTime, Values: []any{"x"}}}}}
	if _, err := PanelData(viewerCtx(), runner, logger, req, true); err == nil || err.Error() != "internal error" {
		t.Errorf("mistyped exemplars = %v", err)
	}
}

func TestEveryStoredAndDraftRouteHoldsTheCallersSlot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	NewAnswerData(e.h, &fakeFindings{evidence: answers.Evidence{Dashboard: board()}}).Register(e.api)
	NewObservationData(e.h, &fakeObservations{dashboard: blockBoard()}).Register(e.api)
	NewProposalData(e.h, &fakeProposals{dashboard: board()}).Register(e.api)
	for range maxInFlightPerPrincipal {
		e.h.slots.acquire("u1")
	}
	reads := []struct{ method, target string }{
		{http.MethodGet, "/api/v1/dashboards/" + dashID + "/versions/1/variables/job/values"},
		{http.MethodGet, "/api/v1/runs/" + dashID + "/answer/panels/tbl/data"},
		{http.MethodGet, "/api/v1/blocks/" + dashID + "/data"},
		{http.MethodPost, "/api/v1/observations/" + dashID + "/blocks/preview"},
		{http.MethodGet, "/api/v1/proposals/" + dashID + "/panels/tbl/data"},
	}
	for _, r := range reads {
		wantError(t, e.do("viewer", r.method, r.target, map[string]any{"panel": map[string]string{}}), http.StatusTooManyRequests, "too_many_requests", "too many in-flight query requests")
	}
}

func TestStoredRoutesReportLoadsCutShortAndFailingPanels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	source := &fakeFindings{err: context.Canceled}
	NewAnswerData(e.h, source).Register(e.api)
	wantError(t, e.get("viewer", "/api/v1/runs/"+dashID+"/answer/panels/tbl/data"), 500, "internal", "internal error")
	build := "/api/v1/runs/" + dashID + "/build/panels/"
	wantError(t, e.get("viewer", build+"bad/data"), 422, "query_invalid", "invalid query: secret parse error near bad")
	e.builds.err = context.DeadlineExceeded
	wantError(t, e.get("viewer", build+"tbl/data"), 504, "query_timeout", "query timed out")
}

func TestANilLoggerFallsBackToTheDefault(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if h := NewHandler(e.runner, e.specs, e.builds, e.access, e.reg, nil); h.logger != slog.Default() {
		t.Error("the handler has no logger")
	}
}

func TestPanelDataForAPanelTheDashboardLacksFailsInternally(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	req := queryproxy.Request{Dashboard: board(), PanelID: "nope", Range: datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}}
	if _, err := PanelData(viewerCtx(), e.runner, slog.New(slog.DiscardHandler), req, true); err == nil || err.Error() != "internal error" {
		t.Errorf("PanelData = %v", err)
	}
}
