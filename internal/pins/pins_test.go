package pins

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type env struct {
	d       *dbtest.Database
	service *Service
	engine  *gin.Engine
	users   map[string]auth.Principal
}

func newEnv(t *testing.T) *env {
	d := dbtest.New(t)
	e := &env{d: d, service: New(d.DB, folders.NewAccess(d.DB)), engine: gin.New(), users: map[string]auth.Principal{}}
	group := e.engine.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.users[c.GetHeader("X-As")]))
	})
	NewHandler(e.service, slog.Default()).Register(auth.NewRoutes(group))
	return e
}

func scalar[T any](t *testing.T, d *dbtest.Database, query string, args ...any) T {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), d.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var v T
	if err := conn.QueryRow(t.Context(), query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

type world struct {
	pat                         auth.Principal
	chat, run, dash, obs, block string
	requested                   string
}

func (e *env) user(t *testing.T, name string, role auth.Role) auth.Principal {
	id := scalar[string](t, e.d, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', $1, lower($1) || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id::text FROM u`, name, string(role))
	p := auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role}
	e.users[name] = p
	return p
}

func (e *env) superuser(t *testing.T, name string) auth.Principal {
	p := e.user(t, name, auth.RoleAdmin)
	p.Role = auth.RoleSuperuser
	e.users[name] = p
	return p
}

func (e *env) world(t *testing.T) world {
	pat := e.user(t, "Pat", auth.RoleViewer)
	other := e.user(t, "Other", auth.RoleViewer)
	return e.build(t, "00000000-0000-0000-0000-000000000001", pat, other, "general_folder_id()")
}

func (e *env) worldIn(t *testing.T, ws string, pat auth.Principal) world {
	other := auth.Principal{ID: scalar[string](t, e.d, `SELECT id::text FROM users WHERE name = 'Other'`)}
	e.d.Exec(t, `INSERT INTO folders (workspace_id, title, general) VALUES ($1, 'General', true)`, ws)
	return e.build(t, ws, pat, other, "(SELECT id FROM folders WHERE workspace_id = '"+ws+"' AND general)")
}

func (e *env) build(t *testing.T, ws string, pat, other auth.Principal, folder string) world {
	w := world{pat: pat}
	w.chat = scalar[string](t, e.d, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ('`+ws+`', 'home', 'private', 'user', $1) RETURNING id::text`, w.pat.ID)
	w.run = scalar[string](t, e.d, `INSERT INTO runs (workspace_id, conversation_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ('`+ws+`', $2, 'ask', 'ask', 'user', $1, 'Pat', 'user') RETURNING id::text`, w.pat.ID, w.chat)
	e.d.Exec(t, `INSERT INTO messages (id, workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES ($1, '`+ws+`', $2, 'user', $3, 'Pat', 'why')`, w.run, w.chat, w.pat.ID)
	e.d.Exec(t, `UPDATE runs SET message_id = id WHERE id = $1`, w.run)
	e.d.Exec(t, `INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, evidence, time_from, time_to, created_by_kind, created_by_id, created_by_name)
VALUES ('`+ws+`', $1, $1, 'Cause', 'text', '[{"id":"e1"},{"id":"e2"}]', now() - interval '1 hour', now(), 'user', $2, 'Pat')`, w.run, w.pat.ID)
	w.dash = scalar[string](t, e.d, `INSERT INTO dashboards (workspace_id, folder_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via) VALUES ('`+ws+`', `+folder+`, 'CPU', 2, 'user', $1, 'Pat', 'direct') RETURNING id::text`, w.pat.ID)
	e.d.Exec(t, `INSERT INTO dashboard_versions (workspace_id, dashboard_id, version, parent_version, spec, summary, author_kind, author_id, author_name) VALUES
('`+ws+`', $1, 1, NULL, '{}', 'first', 'user', $2, 'Other'), ('`+ws+`', $1, 2, 1, '{}', 'second', 'user', $3, 'Pat')`, w.dash, other.ID, w.pat.ID)
	w.obs = scalar[string](t, e.d, `INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name) VALUES ('`+ws+`', `+folder+`, 'Outage', 'user', $1, 'Pat') RETURNING id::text`, w.pat.ID)
	w.block = scalar[string](t, e.d, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, body, created_by_kind, created_by_id, created_by_name) VALUES ('`+ws+`', $1, 'panel', 'requested', 0, '{}', 'user', $2, 'Pat') RETURNING id::text`, w.obs, w.pat.ID)
	w.requested = scalar[string](t, e.d, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, body, created_by_kind, created_by_id, created_by_name) VALUES ('`+ws+`', $1, 'panel', 'requested', 1, '{}', 'user', $2, 'Other') RETURNING id::text`, w.obs, other.ID)
	return w
}

func (e *env) do(as, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func wantBody(t *testing.T, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	var got, want any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != status {
		t.Fatalf("%d %s, want %d", rec.Code, rec.Body, status)
	}
	_ = json.Unmarshal([]byte(body), &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %s\nwant %s", rec.Body, body)
	}
}

func TestAPinNamesOneTargetItWasAddedAs(t *testing.T) {
	t.Parallel()
	id := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	cases := []struct {
		in   Input
		want string
	}{
		{Input{EvidenceID: "e"}, "invalid pin: request_id is required"},
		{Input{RequestID: id}, "invalid pin: evidence_id takes 1 to 200 characters"},
		{Input{RequestID: id, EvidenceID: strings.Repeat("é", 201)}, "invalid pin: evidence_id takes 1 to 200 characters"},
		{Input{RequestID: id, EvidenceID: "e", DashboardID: id, ObservationID: id}, "invalid pin: name a dashboard or an observation, not both"},
		{Input{RequestID: id, EvidenceID: "e", DashboardID: id}, "invalid pin: a dashboard pin takes the version it was added as and no block_id"},
		{Input{RequestID: id, EvidenceID: "e", DashboardID: id, Version: 1, BlockID: id}, "invalid pin: a dashboard pin takes the version it was added as and no block_id"},
		{Input{RequestID: id, EvidenceID: "e", ObservationID: id}, "invalid pin: an observation pin takes the block it was added as and no version"},
		{Input{RequestID: id, EvidenceID: "e", ObservationID: id, BlockID: id, Version: 2}, "invalid pin: an observation pin takes the block it was added as and no version"},
		{Input{RequestID: id, EvidenceID: "e"}, "invalid pin: name a dashboard or an observation"},
	}
	for _, c := range cases {
		if _, err := c.in.Target(); err == nil || err.Error() != c.want || !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", c.in, err)
		}
	}
	if got, err := (Input{RequestID: id, EvidenceID: "e", DashboardID: id, Version: 3}).Target(); err != nil || got != (Target{Kind: KindDashboard, ID: id, Version: 3}) {
		t.Errorf("dashboard target = %+v, %v", got, err)
	}
}

func TestAUserPinsTheirEvidenceAndSeesOnlyPinsTheyMayView(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.world(t)
	e.superuser(t, "Ada")
	path := "/api/v1/chats/" + w.chat + "/pins"
	rec := e.do("Pat", http.MethodPost, path, `{"request_id":"`+w.run+`","evidence_id":"e1","dashboard_id":"`+w.dash+`","version":2}`)
	var dashPin pinJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &dashPin); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("pin: %d %s", rec.Code, rec.Body)
	}
	two := int32(2)
	if dashPin.RequestID != w.run || dashPin.EvidenceID != "e1" || dashPin.PinnedBy != (userJSON{ID: w.pat.ID, Name: "Pat"}) || dashPin.PinnedAt == "" ||
		!reflect.DeepEqual(dashPin.Target, targetJSON{Kind: "dashboard", ID: w.dash, Title: "CPU", Version: &two}) {
		t.Errorf("dashboard pin = %+v", dashPin)
	}
	rec = e.do("Pat", http.MethodPost, path, `{"request_id":"`+w.run+`","evidence_id":"e2","observation_id":"`+w.obs+`","block_id":"`+w.block+`"}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"target":{"kind":"observation","id":"`+w.obs+`","title":"Outage","version":null,"block_id":"`+w.block+`"}`) {
		t.Fatalf("observation pin: %d %s", rec.Code, rec.Body)
	}
	e.d.Exec(t, `WITH n AS (UPDATE runs SET last_output_seq = last_output_seq + 1 WHERE id = $1 RETURNING last_output_seq) INSERT INTO run_outputs (workspace_id, run_id, seq, kind, ref_kind, ref_id, body, placed_by_id) SELECT '00000000-0000-0000-0000-000000000001', $1, (SELECT last_output_seq FROM n), 'placement', 'observation', $2, jsonb_build_object('pin_id', gen_random_uuid(), 'evidence_id', 'e1', 'block_id', $3::text), id FROM users WHERE name = 'Other'`, w.run, w.obs, w.requested)

	list := func(as string) []string {
		rec := e.do(as, http.MethodGet, path, "")
		var body listJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("list as %s: %d %s", as, rec.Code, rec.Body)
		}
		var out []string
		for _, p := range body.Pins {
			out = append(out, p.Target.Kind+":"+p.PinnedBy.Name)
		}
		return out
	}
	if got := list("Pat"); !reflect.DeepEqual(got, []string{"dashboard:Pat", "observation:Pat"}) {
		t.Errorf("Pat sees %v", got)
	}
	if got := list("Ada"); !reflect.DeepEqual(got, []string{"dashboard:Pat", "observation:Pat", "observation:Other"}) {
		t.Errorf("a Superuser sees %v", got)
	}
	e.user(t, "Linus", auth.RoleAdmin)
	wantBody(t, e.do("Linus", http.MethodGet, path, ""), 404, `{"error":"chat not found","code":"not_found"}`)
	wantBody(t, e.do("Other", http.MethodGet, path, ""), 404, `{"error":"chat not found","code":"not_found"}`)
	foldertest.Move(t, e.d, scalar[pgtype.UUID](t, e.d, `SELECT $1::uuid`, w.dash), foldertest.Restricted(t, e.d, "Hidden", "nobody"))
	if got := list("Pat"); !reflect.DeepEqual(got, []string{"observation:Pat"}) {
		t.Errorf("after the dashboard moved out of sight Pat sees %v", got)
	}
}

func TestAPinThatCannotBeMadeSaysWhy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.world(t)
	e.users["key"] = auth.Principal{Kind: auth.KindServiceAccount, ID: w.pat.ID, Role: auth.RoleAdmin}
	path := "/api/v1/chats/" + w.chat + "/pins"
	pin := func(evidence, target string) string {
		return `{"request_id":"` + w.run + `","evidence_id":"` + evidence + `",` + target + `}`
	}
	dash := `"dashboard_id":"` + w.dash + `","version":2`
	cases := []struct {
		as, path, body string
		status         int
		want           string
	}{
		{"Pat", path, `{"request_id":"x","evidence_id":"e1"}`, 400, `{"error":"request_id, thread_id, dashboard_id, observation_id and block_id must be UUIDs","code":"invalid_request"}`},
		{"Pat", path, pin("e1", `"version":2`), 400, `{"error":"invalid pin: name a dashboard or an observation","code":"invalid_request"}`},
		{"Pat", path, pin("missing", dash), 404, `{"error":"chat, run or evidence not found","code":"not_found"}`},
		{"Other", path, pin("e1", dash), 404, `{"error":"chat, run or evidence not found","code":"not_found"}`},
		{"Pat", path, pin("e1", `"dashboard_id":"`+w.dash+`","version":1`), 404, `{"error":"no version or block you added there was found","code":"target_not_found"}`},
		{"Pat", path, pin("e1", `"observation_id":"`+w.obs+`","block_id":"`+w.requested+`"`), 404, `{"error":"no version or block you added there was found","code":"target_not_found"}`},
		{"Pat", "/api/v1/chats/nope/pins", "{}", 400, `{"error":"id must be a UUID","code":"invalid_request"}`},
		{"Pat", path, "{", 400, `{"error":"request body is not valid JSON; send one JSON object","code":"invalid_request"}`},
		{"key", path, pin("e1", dash), 403, `{"error":"service accounts cannot use this endpoint","code":"forbidden"}`},
		{"key", path, "", 403, `{"error":"service accounts cannot use this endpoint","code":"forbidden"}`},
	}
	for _, c := range cases {
		method := http.MethodPost
		if c.body == "" {
			method = http.MethodGet
		}
		wantBody(t, e.do(c.as, method, c.path, c.body), c.status, c.want)
	}
	wantBody(t, e.do("Pat", http.MethodGet, "/api/v1/chats/nope/pins", ""), 400, `{"error":"id must be a UUID","code":"invalid_request"}`)
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: w.pat.ID}
	chat := scalar[pgtype.UUID](t, e.d, `SELECT $1::uuid`, w.chat)
	run := scalar[pgtype.UUID](t, e.d, `SELECT $1::uuid`, w.run)
	dashID := scalar[pgtype.UUID](t, e.d, `SELECT $1::uuid`, w.dash)
	if _, err := e.service.Pin(t.Context(), key, chat, Input{RequestID: run, EvidenceID: "e1", DashboardID: dashID, Version: 2}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a key pins: %v", err)
	}
	if _, err := e.service.List(t.Context(), key, chat, pgtype.UUID{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a key lists: %v", err)
	}

	internal := `{"error":"internal error","code":"internal"}`
	e.d.Exec(t, `ALTER TABLE run_outputs RENAME COLUMN placed_by_id TO gone_placed_by_id`)
	wantBody(t, e.do("Pat", http.MethodPost, path, pin("e1", dash)), 500, internal)
	wantBody(t, e.do("Pat", http.MethodGet, path, ""), 500, internal)
	e.d.Exec(t, `ALTER TABLE observation_blocks RENAME TO gone_blocks`)
	wantBody(t, e.do("Pat", http.MethodPost, path, pin("e1", `"observation_id":"`+w.obs+`","block_id":"`+w.block+`"`)), 500, internal)
	e.d.Exec(t, `ALTER TABLE answers RENAME TO gone_answers`)
	wantBody(t, e.do("Pat", http.MethodPost, path, pin("e1", dash)), 500, internal)
	e.d.Exec(t, `ALTER TABLE folders RENAME TO gone_folders`)
	wantBody(t, e.do("Pat", http.MethodPost, path, pin("e1", dash)), 500, internal)
	wantBody(t, e.do("Pat", http.MethodGet, path, ""), 500, internal)
	e.d.Exec(t, `ALTER TABLE user_bookmarks RENAME TO gone_bookmarks`)
	wantBody(t, e.do("Pat", http.MethodGet, path, ""), 500, internal)
}

func TestAPinListedForAnEditorDisappearsWhenItsBlockIsDeleted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.world(t)
	e.superuser(t, "Ada")
	path := "/api/v1/chats/" + w.chat + "/pins"
	rec := e.do("Pat", http.MethodPost, path, `{"request_id":"`+w.run+`","evidence_id":"e2","observation_id":"`+w.obs+`","block_id":"`+w.block+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("pin: %d %s", rec.Code, rec.Body)
	}
	count := func(as string) int {
		rec := e.do(as, http.MethodGet, path, "")
		var body listJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("list as %s: %d %s", as, rec.Code, rec.Body)
		}
		return len(body.Pins)
	}
	if n := count("Ada"); n != 1 {
		t.Fatalf("the editor sees %d pins before the delete, want 1", n)
	}
	e.d.Exec(t, `DELETE FROM observation_blocks WHERE id = $1`, w.block)
	if n := count("Ada"); n != 0 {
		t.Errorf("the editor sees %d pins of a deleted block, want 0", n)
	}
	if n := count("Pat"); n != 0 {
		t.Errorf("the pinner sees %d pins of a deleted block, want 0", n)
	}
}

func TestAWorkspaceCannotPinOrListAnotherWorkspacesChatDashboardOrBlock(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.world(t)
	other := dbtest.SeedWorkspace(t, e.d).String()
	e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'viewer')`, other, w.pat.ID)
	b := e.worldIn(t, other, w.pat)
	inOther := workspace.With(t.Context(), workspace.Workspace{ID: uuid.MustParse(other)})
	id := func(s string) pgtype.UUID { return scalar[pgtype.UUID](t, e.d, `SELECT $1::uuid`, s) }

	if _, err := e.service.Pin(inOther, w.pat, id(b.chat), Input{RequestID: id(b.run), EvidenceID: "e1", DashboardID: id(b.dash), Version: 2}); err != nil {
		t.Fatalf("a pin inside the other workspace: %v", err)
	}
	cases := []struct {
		name  string
		chat  string
		input Input
		want  error
	}{
		{"the other workspace's chat and run", b.chat, Input{RequestID: id(b.run), EvidenceID: "e1", DashboardID: id(w.dash), Version: 2}, ErrNotFound},
		{"the other workspace's chat with this one's run", b.chat, Input{RequestID: id(w.run), EvidenceID: "e1", DashboardID: id(w.dash), Version: 2}, ErrNotFound},
		{"the other workspace's dashboard", w.chat, Input{RequestID: id(w.run), EvidenceID: "e1", DashboardID: id(b.dash), Version: 2}, ErrTargetNotFound},
		{"the other workspace's observation and block", w.chat, Input{RequestID: id(w.run), EvidenceID: "e1", ObservationID: id(b.obs), BlockID: id(b.block)}, ErrTargetNotFound},
		{"the other workspace's block under this one's observation", w.chat, Input{RequestID: id(w.run), EvidenceID: "e1", ObservationID: id(w.obs), BlockID: id(b.block)}, ErrTargetNotFound},
	}
	for _, c := range cases {
		if _, err := e.service.Pin(t.Context(), w.pat, id(c.chat), c.input); !errors.Is(err, c.want) {
			t.Errorf("pinning %s = %v, want %v", c.name, err, c.want)
		}
	}
	if _, err := e.service.List(t.Context(), w.pat, id(b.chat), pgtype.UUID{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("listing the other workspace's chat = %v, want not found", err)
	}
	if pins, err := e.service.List(inOther, w.pat, id(b.chat), pgtype.UUID{}); err != nil || len(pins) != 1 {
		t.Errorf("listing inside the other workspace = %v, %v, want its one pin", pins, err)
	}
}

func TestAPinOnARunDeletedWhileItWasBeingMadeIsNotFound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.world(t)
	id := func(s string) pgtype.UUID { return scalar[pgtype.UUID](t, e.d, `SELECT $1::uuid`, s) }
	conn, err := pgx.Connect(t.Context(), e.d.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	deleting, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deleting.Exec(t.Context(), `DELETE FROM runs WHERE id = $1`, w.run); err != nil {
		t.Fatal(err)
	}

	pinned := make(chan error, 1)
	go func() {
		_, err := e.service.Pin(t.Context(), w.pat, id(w.chat), Input{RequestID: id(w.run), EvidenceID: "e1", DashboardID: id(w.dash), Version: 2})
		pinned <- err
	}()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(15 * time.Second)
	for waiting := 0; waiting == 0; {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("timed out waiting for the pin to wait on the deleted run")
		}
		if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query LIKE '%InsertPlacementPin%'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := deleting.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-pinned; !errors.Is(err, ErrNotFound) {
		t.Errorf("pinning a run deleted under it = %v, want not found", err)
	}
}

func TestAPinAndTheListTakeAnOptionalThreadOfTheChat(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.world(t)
	const ws = "00000000-0000-0000-0000-000000000001"
	reply := scalar[string](t, e.d, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body) VALUES ('`+ws+`', $1, $2, 'user', $3, 'Pat', 'and then') RETURNING id::text`, w.chat, w.run, w.pat.ID)
	e.d.Exec(t, `INSERT INTO runs (id, workspace_id, conversation_id, message_id, thread_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ($1, '`+ws+`', $2, $1, $3, 'ask', 'ask', 'user', $4, 'Pat', 'user')`, reply, w.chat, w.run, w.pat.ID)
	e.d.Exec(t, `INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, evidence, time_from, time_to, created_by_kind, created_by_id, created_by_name)
VALUES ('`+ws+`', $1, $1, 'Follow-up', 'text', '[{"id":"e1"}]', now() - interval '1 hour', now(), 'user', $2, 'Pat')`, reply, w.pat.ID)
	path := "/api/v1/chats/" + w.chat + "/pins"
	pin := func(request, thread string) *httptest.ResponseRecorder {
		body := `{"request_id":"` + request + `","evidence_id":"e1","dashboard_id":"` + w.dash + `","version":2`
		if thread != "" {
			body += `,"thread_id":"` + thread + `"`
		}
		return e.do("Pat", http.MethodPost, path, body+`}`)
	}
	stranger := uuid.NewString()

	if rec := pin(reply, stranger); rec.Code != http.StatusNotFound {
		t.Errorf("a pin of a run outside the thread = %d %s", rec.Code, rec.Body)
	}
	if rec := pin(reply, w.run); rec.Code != http.StatusCreated {
		t.Errorf("a pin of a run in the thread = %d %s", rec.Code, rec.Body)
	}
	if rec := pin(w.run, w.run); rec.Code != http.StatusCreated {
		t.Errorf("a pin of the thread's own first run = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("Pat", http.MethodPost, path, `{"request_id":"`+w.run+`","evidence_id":"e1","dashboard_id":"`+w.dash+`","version":2,"thread_id":"nope"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a pin with a thread that is no id = %d %s", rec.Code, rec.Body)
	}

	requests := func(query string) []string {
		rec := e.do("Pat", http.MethodGet, path+query, "")
		var body listJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("list %q: %d %s", query, rec.Code, rec.Body)
		}
		var out []string
		for _, p := range body.Pins {
			out = append(out, p.RequestID)
		}
		return out
	}
	if got := requests(""); len(got) != 2 {
		t.Errorf("every pin of the chat = %v", got)
	}
	if got := requests("?thread_id=" + w.run); len(got) != 2 {
		t.Errorf("the pins of the thread = %v", got)
	}
	if got := requests("?thread_id=" + reply); !reflect.DeepEqual(got, []string{reply}) {
		t.Errorf("the pins of the run that is its own thread = %v", got)
	}
	if got := requests("?thread_id=" + stranger); len(got) != 0 {
		t.Errorf("the pins of another thread = %v", got)
	}
	wantBody(t, e.do("Pat", http.MethodGet, path+"?thread_id=nope", ""), 400, `{"error":"thread_id must be a UUID","code":"invalid_request"}`)
}

func TestOnlyTheOwnerPinsInAnArchivedChatAndOnlyWhenItIsWithAnAgent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.world(t)
	e.superuser(t, "Ada")
	const ws = "00000000-0000-0000-0000-000000000001"
	path := "/api/v1/chats/" + w.chat + "/pins"
	want := func(when, as, method, body string, status int) {
		t.Helper()
		if rec := e.do(as, method, path, body); rec.Code != status {
			t.Errorf("%s, %s as %s = %d, want %d: %s", when, method, as, rec.Code, status, rec.Body)
		}
	}
	pin := `{"request_id":"` + w.run + `","evidence_id":"e1","dashboard_id":"` + w.dash + `","version":2}`
	e.d.Exec(t, `INSERT INTO user_bookmarks (workspace_id, user_id, kind, conversation_id) VALUES ('`+ws+`', $1, 'archive', $2)`, w.pat.ID, w.chat)
	want("in an archived Home chat", "Pat", http.MethodGet, "", http.StatusNotFound)
	want("in an archived Home chat", "Pat", http.MethodPost, pin, http.StatusNotFound)

	agent := scalar[string](t, e.d, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES ('`+ws+`', 'Watcher', 'user', $1, 'x', 1, 'custom') RETURNING id::text`, w.pat.ID)
	e.d.Exec(t, `UPDATE conversations SET subject_kind = 'agent', agent_id = $2 WHERE id = $1`, w.chat, agent)
	want("in an archived chat with an agent", "Pat", http.MethodGet, "", http.StatusOK)
	want("in an archived chat with an agent", "Pat", http.MethodPost, pin, http.StatusCreated)
	want("in an archived chat with an agent", "Ada", http.MethodGet, "", http.StatusNotFound)
}
