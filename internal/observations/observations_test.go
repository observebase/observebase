package observations_test

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/observations"
)

type blockJSON struct {
	ID             string         `json:"id"`
	ObservationID  string         `json:"observation_id"`
	Kind           string         `json:"kind"`
	State          string         `json:"state"`
	Position       int            `json:"position"`
	Width          string         `json:"width"`
	Height         *int           `json:"height"`
	Version        int            `json:"version"`
	Body           map[string]any `json:"body"`
	SnapshotID     *string        `json:"snapshot_id"`
	RunID          *string        `json:"run_id"`
	AgentText      bool           `json:"agent_text"`
	AllowedActions []string       `json:"allowed_actions"`
	CreatedBy      struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"created_by"`
}

type observationJSON struct {
	ID             string      `json:"id"`
	FolderID       string      `json:"folder_id"`
	Title          string      `json:"title"`
	State          string      `json:"state"`
	Summary        *string     `json:"summary"`
	From           *string     `json:"from"`
	To             *string     `json:"to"`
	ThreadID       *string     `json:"thread_id"`
	RunID          *string     `json:"run_id"`
	DashboardID    *string     `json:"dashboard_id"`
	Pinned         bool        `json:"pinned"`
	CanPin         bool        `json:"can_pin"`
	MessageCount   int         `json:"message_count"`
	URL            string      `json:"url"`
	ResolvedAt     *string     `json:"resolved_at"`
	AllowedActions []string    `json:"allowed_actions"`
	Blocks         []blockJSON `json:"blocks"`
	ChatRename     string      `json:"chat_rename"`
	CreatedBy      struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"created_by"`
}

type envelopeJSON struct {
	Observation observationJSON `json:"observation"`
	Folder      struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		General  bool   `json:"general"`
		Personal bool   `json:"personal"`
	} `json:"folder"`
	Permissions map[string]bool `json:"permissions"`
	Confined    *struct {
		Reason string `json:"reason"`
	} `json:"confined"`
}

type listJSON struct {
	Observations []observationJSON `json:"observations"`
	NextCursor   *string           `json:"next_cursor"`
	TotalCount   int               `json:"total_count"`
}

func titles(l listJSON) string {
	out := make([]string, len(l.Observations))
	for i, o := range l.Observations {
		out[i] = o.Title
	}
	return strings.Join(out, ",")
}

func TestAnEditorCreatesAnObservationAndReadsItBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.user(t, "ed", auth.RoleEditor)
	rec := w.api.do(t, "ed", http.MethodPost, "/api/v1/observations",
		`{"title":"  Checkout latency  ","folder_id":"`+w.general.String()+`","from":"2026-11-01T10:00:00+01:00","to":"2026-11-01T11:00:00Z","first_block":{"kind":"text","body":{"markdown":"p99 doubled"},"width":"half"}}`)
	wantStatus(t, rec, http.StatusCreated)
	got := decode[envelopeJSON](t, rec)
	o := got.Observation
	if rec.Header().Get("Location") != "/api/v1/observations/"+o.ID {
		t.Errorf("location = %q", rec.Header().Get("Location"))
	}
	if o.Title != "Checkout latency" || o.State != "open" || o.FolderID != w.general.String() || *o.From != "2026-11-01T09:00:00Z" || *o.To != "2026-11-01T11:00:00Z" {
		t.Errorf("observation = %+v", o)
	}
	if o.URL != "https://observebase.example.com/o/"+o.ID || o.CreatedBy.Kind != "user" || o.CreatedBy.Name != "ed" || o.Summary != nil || o.ThreadID != nil || o.DashboardID != nil {
		t.Errorf("observation = %+v", o)
	}
	if strings.Join(o.AllowedActions, ",") != "update,move,resolve,publish,delete" {
		t.Errorf("allowed = %v", o.AllowedActions)
	}
	if !got.Folder.General || got.Folder.Personal || !got.Permissions["edit"] || got.Confined != nil {
		t.Errorf("envelope = %s", rec.Body)
	}
	if len(o.Blocks) != 1 || o.Blocks[0].Kind != "text" || o.Blocks[0].Width != "half" || o.Blocks[0].Body["markdown"] != "p99 doubled" || o.Blocks[0].State != "live" || o.Blocks[0].Version != 1 {
		t.Errorf("blocks = %+v", o.Blocks)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1 AND type IN ('observation.created', 'observation.block_added')`, o.ID); n != 2 {
		t.Errorf("activity rows = %d", n)
	}
	w.logs.Find(t, "observation created")
	again := w.api.do(t, "ed", http.MethodGet, "/api/v1/observations/"+o.ID, "")
	wantStatus(t, again, http.StatusOK)
	if read := decode[envelopeJSON](t, again).Observation; read.ID != o.ID || len(read.Blocks) != 1 {
		t.Errorf("read = %s", again.Body)
	}
}

func TestCreatingAnObservationRefusesBadInput(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.user(t, "ed", auth.RoleEditor)
	general := `"folder_id":"` + w.general.String() + `"`
	for _, c := range []struct {
		name, body string
		status     int
		code, msg  string
	}{
		{"not json", `{`, 400, "invalid_request", ""},
		{"folder id", `{"title":"t","folder_id":"x"}`, 400, "invalid_request", "folder_id must be a UUID"},
		{"empty title", `{"title":" ",` + general + `}`, 422, "invalid_title", ""},
		{"long title", `{"title":"` + strings.Repeat("a", 201) + `",` + general + `}`, 422, "invalid_title", ""},
		{"half range", `{"title":"t","from":"2026-01-01T00:00:00Z",` + general + `}`, 422, "invalid_range", "from and to are given together or not at all"},
		{"backwards", `{"title":"t","from":"2026-01-02T00:00:00Z","to":"2026-01-01T00:00:00Z",` + general + `}`, 422, "invalid_range", "from must be before to"},
		{"too long", `{"title":"t","from":"2024-01-01T00:00:00Z","to":"2026-01-01T00:00:00Z",` + general + `}`, 422, "invalid_range", "the time range is longer than 400 days"},
		{"run block", `{"title":"t",` + general + `,"first_block":{"kind":"run","body":{}}}`, 422, "kind_not_addable", ""},
		{"unknown kind", `{"title":"t",` + general + `,"first_block":{"kind":"video","body":{}}}`, 422, "invalid_block", "kind must be text, panel or snapshot"},
		{"bad width", `{"title":"t",` + general + `,"first_block":{"kind":"text","body":{"markdown":"m"},"width":"wide"}}`, 422, "invalid_block", "width must be third, half, two_thirds or full"},
		{"text body", `{"title":"t",` + general + `,"first_block":{"kind":"text","body":{"markdown":"m","extra":1}}}`, 422, "invalid_block", `a text block body is {"markdown": string}`},
		{"panel body", `{"title":"t",` + general + `,"first_block":{"kind":"panel","body":{"panel":[]}}}`, 422, "invalid_block", ""},
		{"snapshot first", `{"title":"t",` + general + `,"first_block":{"kind":"snapshot"}}`, 422, "invalid_block", "from_block_id must name a panel block of this observation"},
		{"unknown folder", `{"title":"t","folder_id":"` + unknownID + `"}`, 404, "not_found", "folder not found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations", c.body), c.status, c.code, c.msg)
		})
	}
	if n := w.count(t, `SELECT count(*) FROM observations`); n != 0 {
		t.Errorf("%d observations were written", n)
	}
}

func TestAnObservationWithNoFolderGoesToThePersonalFolderAndCannotBePublished(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.user(t, "vi", auth.RoleViewer)
	rec := w.api.do(t, "vi", http.MethodPost, "/api/v1/observations", `{"title":"Mine"}`)
	wantStatus(t, rec, http.StatusCreated)
	got := decode[envelopeJSON](t, rec)
	if !got.Folder.Personal || strings.Contains(strings.Join(got.Observation.AllowedActions, ","), "publish") {
		t.Errorf("envelope = %s", rec.Body)
	}
	wantError(t, w.api.do(t, "vi", http.MethodPost, "/api/v1/observations/"+got.Observation.ID+"/rcas", ""), 409, "personal_folder", "")
	wantError(t, w.api.do(t, "vi", http.MethodPost, "/api/v1/observations", `{"title":"Shared","folder_id":"`+w.general.String()+`"}`), 403, "forbidden_role", "")
}

func TestAHiddenDashboardAnswersTheSame404AsAnUnknownOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "root", auth.RoleAdmin)
	w.user(t, "ed", auth.RoleEditor)
	secret := foldertest.Restricted(t, w.db, "Secret", "sre")
	hidden := w.dashboard(t, admin, secret, "Hidden")
	o := w.create(t, admin, w.general, "Shared")
	pin := func(dashboard string) (int, []byte) {
		rec := w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/pin", `{"dashboard_id":"`+dashboard+`"}`)
		return rec.Code, rec.Body.Bytes()
	}
	hiddenStatus, hiddenBody := pin(hidden.String())
	unknownStatus, unknownBody := pin(unknownID)
	if hiddenStatus != http.StatusNotFound || hiddenStatus != unknownStatus || !bytes.Equal(hiddenBody, unknownBody) {
		t.Errorf("hidden dashboard = %d %s, unknown = %d %s", hiddenStatus, hiddenBody, unknownStatus, unknownBody)
	}
	if string(hiddenBody) != `{"code":"not_found","error":"dashboard not found"}` {
		t.Errorf("body = %s", hiddenBody)
	}
	inSecret := w.create(t, admin, secret, "Secret work")
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/observations/%s"},
		{http.MethodPost, "/api/v1/observations/%s/pin"},
		{http.MethodGet, "/api/v1/observations/%s/rcas"},
	} {
		seen := w.api.do(t, "ed", route.method, strings.Replace(route.path, "%s", inSecret.ID, 1), `{}`)
		unknown := w.api.do(t, "ed", route.method, strings.Replace(route.path, "%s", unknownID, 1), `{}`)
		if seen.Code != http.StatusNotFound || seen.Code != unknown.Code || seen.Body.String() != unknown.Body.String() {
			t.Errorf("%s %s: hidden %d %s, unknown %d %s", route.method, route.path, seen.Code, seen.Body, unknown.Code, unknown.Body)
		}
	}
}

func TestTheListFiltersSortsAndPagesWhatTheReaderCanSee(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	other := w.user(t, "other", auth.RoleEditor)
	admin := w.user(t, "root", auth.RoleAdmin)
	secret := foldertest.Restricted(t, w.db, "Secret", "sre")
	ops := foldertest.Open(t, w.db, "Ops")
	w.create(t, ed, w.general, "Alpha 100%")
	w.create(t, other, w.general, "beta_one")
	gamma := w.create(t, ed, ops, "Gamma")
	w.create(t, admin, secret, "Delta")
	if _, err := w.svc.Resolve(ctxAs(t, ed), ed, id(t, gamma.ID), "fixed"); err != nil {
		t.Fatal(err)
	}
	list := func(as, query string) listJSON {
		t.Helper()
		rec := w.api.do(t, as, http.MethodGet, "/api/v1/observations"+query, "")
		wantStatus(t, rec, http.StatusOK)
		return decode[listJSON](t, rec)
	}
	if got := titles(list("ed", "")); got != "Gamma,beta_one,Alpha 100%" {
		t.Errorf("default = %s", got)
	}
	if got := titles(list("root", "?sort=title")); got != "Alpha 100%,beta_one,Delta,Gamma" {
		t.Errorf("by title = %s", got)
	}
	if got := titles(list("ed", "?sort=created&order=asc")); got != "Alpha 100%,beta_one,Gamma" {
		t.Errorf("created ascending = %s", got)
	}
	if got := titles(list("ed", "?sort=title&order=desc")); got != "Gamma,beta_one,Alpha 100%" {
		t.Errorf("title descending = %s", got)
	}
	if got := titles(list("ed", "?state=resolved")); got != "Gamma" {
		t.Errorf("resolved = %s", got)
	}
	if got := titles(list("ed", "?q=100%25")); got != "Alpha 100%" {
		t.Errorf("percent is literal = %s", got)
	}
	if got := titles(list("ed", "?q=h_")); got != "" {
		t.Errorf("underscore is literal = %s", got)
	}
	if got := titles(list("ed", "?created_by=me")); got != "Gamma,Alpha 100%" {
		t.Errorf("mine = %s", got)
	}
	if got := titles(list("ed", "?folder_id="+ops.String())); got != "Gamma" {
		t.Errorf("folder = %s", got)
	}
	notebook := w.create(t, ed, w.general, "Checkout watcher")
	w.db.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind, observation_id) VALUES ('00000000-0000-0000-0000-000000000001', 'Checkout watcher', 'user', $1, 'x', 1, 'custom', $2)`, ed.ID, notebook.ID)
	if got := list("ed", "?q=watcher"); titles(got) != "" || got.TotalCount != 0 {
		t.Errorf("the list holds an agent's observation: %+v", got)
	}
	if got := list("ed", "?q=watcher&include_agents=true"); titles(got) != "Checkout watcher" || got.TotalCount != 1 {
		t.Errorf("with agents = %+v", got)
	}
	first := list("ed", "?limit=2")
	if titles(first) != "Gamma,beta_one" || first.NextCursor == nil || first.TotalCount != 3 {
		t.Fatalf("first page = %+v", first)
	}
	if second := list("ed", "?limit=2&cursor="+*first.NextCursor); titles(second) != "Alpha 100%" || second.NextCursor != nil || second.TotalCount != 3 {
		t.Errorf("second page = %+v", second)
	}
	paged := list("ed", "?limit=1&offset=1&sort=title")
	if titles(paged) != "beta_one" || paged.TotalCount != 3 || paged.NextCursor != nil {
		t.Errorf("offset page = %+v", paged)
	}
	if middle := list("ed", "?limit=1&offset=1"); titles(middle) != "beta_one" || middle.NextCursor == nil || middle.TotalCount != 3 {
		t.Errorf("an offset page in the default order continues with a cursor: %+v", middle)
	}
	if narrowed := list("ed", "?limit=250&state=resolved"); narrowed.TotalCount != len(narrowed.Observations) {
		t.Errorf("the count follows the filter: %+v", narrowed)
	}
	if lone := list("ed", "?limit=1&sort=title"); lone.NextCursor != nil {
		t.Errorf("a cursor is only given in the default order: %+v", lone)
	}
	wantError(t, w.api.do(t, "ed", http.MethodGet, "/api/v1/observations?folder_id="+secret.String(), ""), 404, "not_found", "folder not found")
	for query, message := range map[string]string{
		"?folder_id=x":                   "folder_id must be a UUID",
		"?state=closed":                  "state must be open or resolved",
		"?q=" + strings.Repeat("q", 201): "q must be at most 200 characters",
		"?created_by=you":                "created_by must be me",
		"?include_agents=1":              "include_agents must be true or false",
		"?sort=size":                     "sort must be updated, created or title",
		"?order=up":                      "order must be asc or desc",
		"?offset=-1":                     "offset must be an integer from 0 to 100000",
		"?offset=1&cursor=abc":           "use cursor or offset, not both",
		"?cursor=!!":                     "cursor is not valid",
		"?cursor=" + *first.NextCursor + "&sort=title": "a cursor needs the default order, most recently changed first; page with an offset to sort another way",
		"?limit=0": "",
	} {
		wantError(t, w.api.do(t, "ed", http.MethodGet, "/api/v1/observations"+query, ""), 400, "invalid_request", message)
	}
}

func TestUpdatingRenamesAndSetsOrClearsTheRange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Before")
	path := "/api/v1/observations/" + o.ID
	rec := w.api.do(t, "ed", http.MethodPatch, path, `{"title":"After","from":"2026-11-01T10:00:00Z","to":"2026-11-01T12:00:00Z"}`)
	wantStatus(t, rec, http.StatusOK)
	got := decode[envelopeJSON](t, rec).Observation
	if got.Title != "After" || got.From == nil || *got.From != "2026-11-01T10:00:00Z" || got.ChatRename != "" {
		t.Errorf("updated = %s", rec.Body)
	}
	if data := w.text(t, `SELECT data::text FROM activity WHERE target_id = $1 AND type = 'observation.updated'`, o.ID); !strings.Contains(data, `"from_title": "Before"`) {
		t.Errorf("renamed event = %s", data)
	}
	rec = w.api.do(t, "ed", http.MethodPatch, path, `{"from":null,"to":null}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[envelopeJSON](t, rec).Observation; got.From != nil || got.To != nil {
		t.Errorf("cleared = %s", rec.Body)
	}
	wantStatus(t, w.api.do(t, "ed", http.MethodPatch, path, `{"title":"After"}`), http.StatusOK)
	for _, c := range []struct {
		body      string
		status    int
		code, msg string
	}{
		{`{}`, 400, "invalid_request", "nothing to update"},
		{`{"from":"yesterday","to":null}`, 400, "invalid_request", "from must be an RFC 3339 time or null"},
		{`{"from":"2026-11-01T10:00:00Z","to":"soon"}`, 400, "invalid_request", "to must be an RFC 3339 time or null"},
		{`{"from":null,"to":"2026-11-01T10:00:00Z"}`, 422, "invalid_range", "from and to are cleared together"},
		{`{"title":""}`, 422, "invalid_title", ""},
		{`{"from":"2026-11-01T10:00:00Z"}`, 422, "invalid_range", "from and to are given together or not at all"},
	} {
		wantError(t, w.api.do(t, "ed", http.MethodPatch, path, c.body), c.status, c.code, c.msg)
	}
	wantError(t, w.api.do(t, "vi", http.MethodPatch, path, `{"title":"Viewer"}`), 403, "forbidden_role", "your role does not allow this")
	wantError(t, w.api.do(t, "ed", http.MethodPatch, "/api/v1/observations/x", `{"title":"t"}`), 400, "invalid_request", "")
	wantError(t, w.api.do(t, "ed", http.MethodPatch, "/api/v1/observations/"+unknownID, `{"title":"t"}`), 404, "not_found", "observation not found")
}

func TestMovingAnObservationChecksTheTargetFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	w.user(t, "root", auth.RoleAdmin)
	ops := foldertest.Open(t, w.db, "Ops")
	secret := foldertest.Restricted(t, w.db, "Secret", "sre")
	o := w.create(t, ed, w.general, "Moving")
	path := "/api/v1/observations/" + o.ID + "/move"
	rec := w.api.do(t, "ed", http.MethodPost, path, `{"folder_id":"`+ops.String()+`"}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[envelopeJSON](t, rec); got.Observation.FolderID != ops.String() || got.Folder.Title != "Ops" {
		t.Errorf("moved = %s", rec.Body)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1 AND type = 'observation.moved'`, o.ID); n != 1 {
		t.Errorf("moved events = %d", n)
	}
	w.logs.Find(t, "observation moved")
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, path, `{"folder_id":"`+ops.String()+`"}`), http.StatusOK)
	if n := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1 AND type = 'observation.moved'`, o.ID); n != 1 {
		t.Errorf("a move into the same folder is recorded: %d", n)
	}
	personalFolder, err := w.access.CreationFolder(ctxAs(t, ed), ed, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	personal := personalFolder.ID
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{"folder_id":"`+personal.String()+`"}`), 409, "personal_folder", "an observation cannot move into My Dashboards")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{"folder_id":"`+secret.String()+`"}`), 404, "not_found", "folder not found")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{"folder_id":"`+unknownID+`"}`), 404, "not_found", "folder not found")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{"folder_id":"nope"}`), 400, "invalid_request", "folder_id must be a UUID")
	wantError(t, w.api.do(t, "vi", http.MethodPost, path, `{"folder_id":"`+w.general.String()+`"}`), 403, "forbidden_role", "")
}

func TestResolvingAndReopeningFollowTheMachine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Outage")
	path := "/api/v1/observations/" + o.ID
	wantError(t, w.api.do(t, "ed", http.MethodPost, path+"/resolve", `{"summary":""}`), 422, "invalid_summary", "")
	wantError(t, w.api.do(t, "co", http.MethodPost, path+"/resolve", `{"summary":"done"}`), 403, "forbidden_role", "")
	rec := w.api.do(t, "ed", http.MethodPost, path+"/resolve", `{"summary":"  a bad deploy  "}`)
	wantStatus(t, rec, http.StatusOK)
	got := decode[envelopeJSON](t, rec).Observation
	if got.State != "resolved" || *got.Summary != "a bad deploy" || got.ResolvedAt == nil || strings.Join(got.AllowedActions, ",") != "update,move,reopen,publish,delete" {
		t.Errorf("resolved = %s", rec.Body)
	}
	rec = w.api.do(t, "ed", http.MethodPost, path+"/resolve", `{"summary":"again"}`)
	wantError(t, rec, 409, "invalid_transition", "")
	if body := decode[map[string]any](t, rec); body["state"] != "resolved" {
		t.Errorf("refusal = %s", rec.Body)
	}
	rec = w.api.do(t, "ed", http.MethodPost, path+"/reopen", "")
	wantStatus(t, rec, http.StatusOK)
	if got := decode[envelopeJSON](t, rec).Observation; got.State != "open" || got.ResolvedAt != nil {
		t.Errorf("reopened = %s", rec.Body)
	}
	wantError(t, w.api.do(t, "ed", http.MethodPost, path+"/reopen", ""), 409, "invalid_transition", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/x/reopen", ""), 400, "invalid_request", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/x/resolve", `{}`), 400, "invalid_request", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path+"/resolve", `{`), 400, "invalid_request", "")
	types := w.text(t, `SELECT string_agg(type, ',' ORDER BY seq) FROM activity WHERE target_id = $1`, o.ID)
	if types != "observation.created,observation.resolved,observation.reopened" {
		t.Errorf("events = %v", types)
	}
}

func TestOnlyTheAuthorOrAnAdminDeletesAndNotDuringARun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "other", auth.RoleEditor)
	w.user(t, "root", auth.RoleAdmin)
	mine := w.create(t, ed, w.general, "Mine")
	wantError(t, w.api.do(t, "other", http.MethodDelete, "/api/v1/observations/"+mine.ID, ""), 403, "forbidden_role", "")
	run := w.run(t, ed, nil, "why")
	w.runOn(t, run, mine.ID)
	wantError(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/observations/"+mine.ID, ""), 409, "run_in_progress", "")
	w.db.Exec(t, `UPDATE runs SET state = 'failed' WHERE id = $1`, run)
	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/observations/"+mine.ID, ""), http.StatusNoContent)
	wantError(t, w.api.do(t, "ed", http.MethodGet, "/api/v1/observations/"+mine.ID, ""), 404, "not_found", "observation not found")
	if n := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1 AND type = 'observation.deleted'`, mine.ID); n != 1 {
		t.Errorf("deleted events = %d", n)
	}
	w.logs.Find(t, "observation deleted")
	theirs := w.create(t, ed, w.general, "Theirs")
	dashboard := w.dashboard(t, ed, w.general, "Board")
	rec := w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+theirs.ID+"/pin", `{"dashboard_id":"`+dashboard.String()+`"}`)
	wantStatus(t, rec, http.StatusCreated)
	wantStatus(t, w.api.do(t, "root", http.MethodDelete, "/api/v1/observations/"+theirs.ID, ""), http.StatusNoContent)
	if n := w.count(t, `SELECT count(*) FROM annotations WHERE dashboard_id = $1`, dashboard); n != 0 {
		t.Errorf("the pin annotation outlived its observation: %d", n)
	}
	wantError(t, w.api.do(t, "root", http.MethodDelete, "/api/v1/observations/x", ""), 400, "invalid_request", "")
}

func TestAStoreFailureAnswersInternalWithoutLeakingTheCause(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Doomed")
	w.db.Exec(t, `ALTER TABLE observation_blocks RENAME TO observation_blocks_gone`)
	wantError(t, w.api.do(t, "ed", http.MethodGet, "/api/v1/observations/"+o.ID, ""), 500, "internal", "internal error")
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "get observation"), "internal", "does not exist")
	w.db.Exec(t, `ALTER TABLE observations RENAME TO observations_gone`)
	wantError(t, w.api.do(t, "ed", http.MethodGet, "/api/v1/observations", ""), 500, "internal", "internal error")
	wantError(t, w.api.do(t, "ed", http.MethodGet, "/api/v1/observations?offset=0", ""), 500, "internal", "internal error")
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations", `{"title":"t","folder_id":"`+w.general.String()+`"}`), 500, "internal", "internal error")
}

func TestCreateWithKeepsTheCallersWriteInTheSameTransaction(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	var seen pgtype.UUID
	o, err := w.svc.CreateWith(ctxAs(t, ed), ed, observations.CreateInput{Title: "Kept"}, func(q *dbsqlc.Queries, id pgtype.UUID) error {
		seen = id
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen.String() != o.ID {
		t.Errorf("the callback saw %s, want %s", seen, o.ID)
	}

	refused := errors.New("refused")
	if _, err := w.svc.CreateWith(ctxAs(t, ed), ed, observations.CreateInput{Title: "Rolled back"}, func(*dbsqlc.Queries, pgtype.UUID) error {
		return refused
	}); !errors.Is(err, refused) {
		t.Fatalf("err = %v, want the callback's error", err)
	}
	if n := w.count(t, `SELECT count(*) FROM observations WHERE title = 'Rolled back'`); n != 0 {
		t.Errorf("%d observations survived a refusing callback", n)
	}
}
