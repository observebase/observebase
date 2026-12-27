package conversations_test

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/observebase/observebase/internal/agentsview"
	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/prometheus"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/signals"
	"github.com/observebase/observebase/internal/studio"
	"github.com/observebase/observebase/internal/tctest"
	"github.com/observebase/observebase/internal/workspacesettings"
	"github.com/observebase/observebase/pkg/spec"
)

const prometheusImage = "prom/prometheus:v3.15.0@sha256:efd719c99d83b060d9daefdcf00360461adf279f45ef5391f8d111892118753e"

var promURL string

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	flag.Parse()
	if testing.Short() {
		os.Exit(dbtest.Main(m))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	prom, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
		return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			ContainerRequest: testcontainers.ContainerRequest{
				Image:        prometheusImage,
				ExposedPorts: []string{"9090/tcp"},
				WaitingFor:   wait.ForHTTP("/-/ready").WithPort("9090/tcp"),
			},
			Started: true,
		})
	})
	if err == nil {
		promURL, err = prom.PortEndpoint(ctx, "9090/tcp", "http")
	}
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "start prometheus:", err)
		_ = testcontainers.TerminateContainer(prom)
		os.Exit(1)
	}
	code := dbtest.Main(m)
	_ = testcontainers.TerminateContainer(prom)
	os.Exit(code)
}

const unknownID = "0190a5c0-0000-7000-8000-00000000abcd"

var (
	from = time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	to   = time.Date(2026, 11, 20, 11, 0, 0, 0, time.UTC)
)

type freezer struct{}

func (freezer) Freeze(context.Context, auth.Principal, *spec.Dashboard, string, time.Time, time.Time) (observations.Frozen, error) {
	return observations.Frozen{Data: json.RawMessage(`{"frames":[]}`)}, nil
}

type threadAnswers struct {
	findings *answers.Service
}

func (a threadAnswers) RunAnswers(ctx context.Context, by auth.Principal, runs []pgtype.UUID) (map[pgtype.UUID]conversations.Answer, error) {
	found, err := a.findings.ForRequests(ctx, by, runs)
	if err != nil {
		return nil, err
	}
	read := make(map[pgtype.UUID]conversations.Answer, len(found))
	for _, f := range found {
		raw, err := json.Marshal(answers.JSONOf(f, ""))
		if err != nil {
			return nil, err
		}
		run, err := db.ParseUUID(f.AgentRequestID)
		if err != nil {
			return nil, err
		}
		read[run] = conversations.Answer{RunID: run.String(), FindingID: f.ID, Title: f.Title, Markdown: f.Markdown, CanSave: f.SavableBy(by), Finding: raw}
	}
	return read, nil
}

type world struct {
	people      people
	custom      *studio.Service
	choices     *agentsview.Handler
	db          *dbtest.Database
	access      *folders.Access
	dash        *dashboards.Service
	ann         *annotations.Service
	obs         *observations.Service
	props       *proposals.Service
	answers     *answers.Service
	svc         *conversations.Service
	queue       *revisions.Service
	asks        *conversations.Asks
	api         *client
	observebase *client
	general     pgtype.UUID
	agentOff    atomic.Bool
	noModel     atomic.Bool
	unread      atomic.Bool
}

type agentSwitch struct{ w *world }

func (a agentSwitch) For(context.Context) (config.WorkspaceSettings, error) {
	if a.w.unread.Load() {
		return config.WorkspaceSettings{}, errors.New("unread")
	}
	return config.WorkspaceSettings{BuiltinAgent: !a.w.agentOff.Load()}, nil
}

func (a agentSwitch) available(ctx context.Context) bool {
	settings, err := a.For(ctx)
	return err == nil && settings.BuiltinAgent && !a.w.noModel.Load()
}

func newWorld(t testing.TB, builtin bool) *world {
	t.Helper()
	d := dbtest.New(t)
	prom, err := prometheus.New(prometheus.Options{URL: promURL})
	if err != nil {
		t.Fatal(err)
	}
	audit, err := prometheus.New(prometheus.Options{URL: promURL})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := datasource.NewRegistry(slog.New(slog.DiscardHandler),
		datasource.Instance{UID: "prom", Name: "Prometheus", Datasource: prom},
		datasource.Instance{UID: "audit", Name: "Audit", Datasource: audit, Audience: datasource.AudienceAdmins})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	quiet := slog.New(slog.DiscardHandler)
	access := folders.NewAccess(d.DB)
	w := &world{db: d, access: access, people: people{}}
	w.dash = dashboards.New(d.DB, queryproxy.NewRunner(registry, quiet), access, quiet)
	w.ann = annotations.New(d.DB, access, annotations.WithPanels(w.dash))
	w.obs = observations.New(d.DB, access, freezer{}, links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false), quiet,
		observations.WithOutputs(w.dash, w.ann), observations.WithPlacement(w.dash.Placement()))
	w.props = proposals.New(d.DB, access, w.dash, knowledge.New(d.DB, access), quiet)
	w.dash.SetProposer(w.props.Propose)
	if w.answers, err = answers.New(d.DB, access, w.dash, w.obs, quiet); err != nil {
		t.Fatal(err)
	}
	w.svc = conversations.NewService(d.DB, access, w.dash, w.ann, w.obs, w.props)
	w.readAgentChatsAsTheirOwnersAdminsAndObservationReaders(t)
	w.props.OnClosed(w.svc)
	w.answers.ReadThreadsWith(w.svc.ReadableMessages)
	opts := []revisions.Option{revisions.WithPrincipals(w.people), revisions.WithAccess(access), revisions.WithConversations(conversations.NewRuns()), revisions.WithMentionables(contextMentionables{w.svc})}
	if builtin {
		opts = append(opts, revisions.WithSettings(agentSwitch{w}), revisions.WithBuiltInAgentWhen(agentSwitch{w}.available), revisions.WithCatalogue(catalogue.New(catalogue.Input{Provider: "anthropic", Models: []string{"model-a", "model-b"}, Efforts: []string{"low", "high"}, Effort: "low", QuestionEffort: "high"})))
	}
	w.queue = revisions.NewService(d.DB, quiet, opts...)
	w.queue.ObjectsWith(objects.New(slices.Concat(w.dash.Objects(), w.obs.Objects(), registry.Objects(), signals.New(signals.Deps{Datasources: registry}).Objects(), w.queue.Objects())...))
	w.queue.ReadThreadsWith(w.svc.ReadableMessages)
	w.queue.ReadSharedChatsWith(w.svc.SharedChatAgent)
	w.svc.ReadAnswersWith(w.queue, threadAnswers{findings: w.answers})
	w.svc.ReadChatsWith(w.queue)
	w.choices = agentsview.NewHandler(d.DB, agentsview.Observebase{Enabled: w.queue.BuiltIn, Default: func(context.Context) (string, string) { return "anthropic", "claude" }}, workspacesettings.New(d.DB, quiet, nil), quiet)
	w.svc.AgentChoicesWith(w.choices)
	w.asks = conversations.NewAsks(w.svc, w.queue)
	w.general = w.uuid(t, `SELECT general_folder_id()`)
	w.api = newClient(conversations.NewThreads(w.svc, w.asks).Register)
	w.queue.RespondersWith(w.svc)
	w.custom = studio.New(studio.Config{
		DB: d.DB, Access: access, Observations: w.obs, Runs: w.queue, Logger: quiet,
		DatasourceReadable: func(ctx context.Context, by auth.Principal, uid string) bool {
			_, err := registry.Describe(datasource.WithAccess(ctx, datasource.Access{By: by}), uid)
			return err == nil
		},
		Priced: func(context.Context, *string) (bool, error) { return true, nil },
	})
	w.svc.CustomAgentsWith(w.custom)
	w.queue.CustomAgentsWith(w.custom)
	w.observebase = newClient(revisions.NewObservebaseHandler(w.queue, revisions.ObservebaseOptions{}).Register)
	return w
}

type people map[string]auth.Principal

func (p people) Principal(_ context.Context, _ auth.PrincipalKind, id string) (auth.Principal, error) {
	if who, found := p[id]; found {
		return who, nil
	}
	return auth.Principal{}, auth.ErrPrincipalGone
}

type contextMentionables struct{ service *conversations.Service }

func (m contextMentionables) User(ctx context.Context, by auth.Principal, user pgtype.UUID, on revisions.ContextSubject) (string, bool, error) {
	return m.service.ReadableUser(ctx, by, user, on)
}

func (m contextMentionables) Agent(ctx context.Context, by auth.Principal, agent string) (string, bool, error) {
	return m.service.ReadableAgent(ctx, by, agent)
}

func (w *world) uuid(t testing.TB, query string, args ...any) pgtype.UUID {
	t.Helper()
	var raw string
	if err := w.db.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(&raw); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return id(t, raw)
}

func (w *world) count(t testing.TB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := w.db.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func (w *world) text(t testing.TB, query string, args ...any) string {
	t.Helper()
	var s string
	if err := w.db.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return s
}

func (w *world) exec(t testing.TB, query string, args ...any) {
	t.Helper()
	if _, err := w.db.SQLDB(t).ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func (w *world) superuser(t *testing.T, name string) auth.Principal {
	t.Helper()
	p := w.user(t, name, auth.RoleAdmin)
	w.exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE id = $1`, p.ID)
	p.Role, p.InstallSuperuser, p.ManagesInstall = auth.RoleSuperuser, true, true
	w.api.as(name, p)
	w.observebase.as(name, p)
	return p
}

func (w *world) user(t testing.TB, name string, role auth.Role, groups ...string) auth.Principal {
	t.Helper()
	row, err := w.db.Queries().UpsertUser(t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example.com", OidcSubject: name, Email: name + "@example.com", Name: name, Groups: groups})
	if err != nil {
		t.Fatal(err)
	}
	w.exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2) ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, row.ID, string(role))
	p := auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Email: row.Email, Name: name, Role: role, Groups: groups}
	w.api.as(name, p)
	w.observebase.as(name, p)
	w.people[p.ID] = p
	return p
}

func (w *world) key(t *testing.T, name string, role auth.Role) auth.Principal {
	t.Helper()
	row, err := w.db.Queries().CreateServiceAccount(t.Context(), dbsqlc.CreateServiceAccountParams{Name: name, Role: string(role)})
	if err != nil {
		t.Fatal(err)
	}
	p := auth.Principal{Kind: auth.KindServiceAccount, ID: row.ID.String(), Name: name, Role: role}
	w.api.as(name, p)
	w.observebase.as(name, p)
	return p
}

func (w *world) restricted(t *testing.T, title, group string) pgtype.UUID {
	t.Helper()
	folder, err := w.db.Queries().CreateFolder(t.Context(), dbsqlc.CreateFolderParams{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.db.Queries().InsertFolderPermission(t.Context(), dbsqlc.InsertFolderPermissionParams{FolderID: folder.ID, GroupName: pgtype.Text{String: group, Valid: true}, Level: "admin"}); err != nil {
		t.Fatal(err)
	}
	return folder.ID
}

func boardSpec(title string, panels ...string) []byte {
	parts := make([]string, len(panels))
	for i, p := range panels {
		parts[i] = fmt.Sprintf(`{"id":%q,"type":"text","gridPos":{"x":0,"y":%d,"w":12,"h":4},"content":"hello"}`, p, i*4)
	}
	return []byte(`{"specVersion":"0","title":"` + title + `","time":{"from":"now-1h","to":"now"},"panels":[` + strings.Join(parts, ",") + `]}`)
}

func (w *world) dashboard(t testing.TB, by auth.Principal, folder pgtype.UUID, title string) pgtype.UUID {
	t.Helper()
	d, _, err := w.dash.Create(ctxAs(t, by), by, folder, boardSpec(title, "note", "other"), "")
	if err != nil {
		t.Fatal(err)
	}
	return id(t, d.ID)
}

func (w *world) saveVersion(t *testing.T, by auth.Principal, dashboard pgtype.UUID, parent int, panels ...string) {
	t.Helper()
	if _, err := w.dash.Save(ctxAs(t, by), by, dashboards.SaveInput{DashboardID: dashboard, Parent: parent, Spec: boardSpec("Checkout", panels...), Summary: "change"}); err != nil {
		t.Fatal(err)
	}
}

func (w *world) observation(t *testing.T, by auth.Principal, folder pgtype.UUID, title string) pgtype.UUID {
	t.Helper()
	o, err := w.obs.Create(ctxAs(t, by), by, observations.CreateInput{FolderID: folder, Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return id(t, o.ID)
}

func (w *world) annotation(t *testing.T, by auth.Principal, dashboard pgtype.UUID) pgtype.UUID {
	t.Helper()
	a, err := w.ann.Create(ctxAs(t, by), by, annotations.CreateInput{DashboardID: dashboard, From: from, Text: "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	return id(t, a.ID)
}

func (w *world) proposal(t *testing.T, by auth.Principal, dashboard pgtype.UUID) pgtype.UUID {
	t.Helper()
	next, err := spec.Parse(boardSpec("Checkout", "note"))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := w.props.Propose(ctxAs(t, by), by, dashboards.ProposeInput{DashboardID: dashboard, BaseVersion: 1, Spec: next, Summary: "Drop other", Awaits: dashboards.AwaitsEditors})
	if err != nil {
		t.Fatal(err)
	}
	return id(t, ref.ID)
}

func (w *world) grant(t *testing.T, owner auth.Principal, client string) pgtype.UUID {
	t.Helper()
	w.exec(t, `INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ($1, $1, ARRAY['https://client.example.com/cb'])`, client)
	return w.uuid(t, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'https://observebase.example.com/mcp', now() + interval '1 day') RETURNING id`, client, owner.ID)
}

func (w *world) runner(t *testing.T, name string) pgtype.UUID {
	t.Helper()
	return w.uuid(t, `INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ($1, true, '00000000-0000-0000-0000-000000000001') RETURNING id`, name)
}

type opened struct {
	Thread struct {
		ID             string   `json:"id"`
		Status         string   `json:"status"`
		Version        *int     `json:"version"`
		PanelID        *string  `json:"panel_id"`
		BlockID        *string  `json:"block_id"`
		PanelPresent   bool     `json:"panel_present"`
		AllowedActions []string `json:"allowed_actions"`
		Unread         bool     `json:"unread"`
		Agent          *struct {
			Kind  string  `json:"kind"`
			ID    *string `json:"id"`
			State string  `json:"state"`
		} `json:"agent"`
		AgentOff          bool `json:"agent_off"`
		ResolvedByVersion *int `json:"resolved_by_version"`
		ResolvedActor     *struct {
			Name string `json:"name"`
		} `json:"resolved_actor"`
	} `json:"thread"`
	Message  message `json:"message"`
	To       string  `json:"to"`
	Replayed bool    `json:"replayed"`
}

type message struct {
	ID        string  `json:"id"`
	ThreadID  string  `json:"thread_id"`
	IsRoot    bool    `json:"is_root"`
	Body      string  `json:"body"`
	CanEdit   bool    `json:"can_edit"`
	CanDelete bool    `json:"can_delete"`
	EditedAt  *string `json:"edited_at"`
	Mentions  []struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"mentions"`
	ReplyTo *struct {
		ID      string   `json:"id"`
		Excerpt string   `json:"excerpt"`
		Actor   actorOut `json:"actor"`
	} `json:"reply_to"`
	BlockID *string `json:"block_id"`
	Run     *struct {
		ID           string `json:"id"`
		Status       string `json:"status"`
		AssignedKind string `json:"assigned_kind"`
	} `json:"run"`
	RunRefusal *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"run_refusal"`
	Answer *struct {
		CanSave bool            `json:"can_save"`
		Finding json.RawMessage `json:"finding"`
	} `json:"answer"`
	Actor     actorOut      `json:"actor"`
	Reactions []reactionOut `json:"reactions"`
}

type actorOut struct {
	Kind  string  `json:"kind"`
	Name  string  `json:"name"`
	Label string  `json:"label"`
	RunID *string `json:"run_id"`
	Agent *struct {
		Kind    string  `json:"kind"`
		Name    string  `json:"name"`
		Client  *string `json:"client"`
		Deleted bool    `json:"deleted"`
	} `json:"agent"`
}

type reactionOut struct {
	Emoji  string `json:"emoji"`
	Count  int    `json:"count"`
	Mine   bool   `json:"mine"`
	Actors []struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"actors"`
}

type page struct {
	Threads    []json.RawMessage `json:"threads"`
	Messages   []message         `json:"messages"`
	NextCursor *string           `json:"next_cursor"`
	CanComment bool              `json:"can_comment"`
}

func (w *world) open(t testing.TB, as, body string) opened {
	t.Helper()
	rec := w.api.do(t, as, "POST", "/api/v1/threads", body)
	if rec.Code != 201 {
		t.Fatalf("open = %d %s", rec.Code, rec.Body)
	}
	return decode[opened](t, rec)
}

func (w *world) reply(t testing.TB, as, thread, body string) opened {
	t.Helper()
	rec := w.api.do(t, as, "POST", "/api/v1/threads/"+thread+"/messages", body)
	if rec.Code != 201 {
		t.Fatalf("reply = %d %s", rec.Code, rec.Body)
	}
	return decode[opened](t, rec)
}

func (w *world) list(t *testing.T, as, query string) page {
	t.Helper()
	rec := w.api.do(t, as, "GET", "/api/v1/threads?"+query, "")
	if rec.Code != 200 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	return decode[page](t, rec)
}

func ctxAs(t testing.TB, p auth.Principal) context.Context {
	return datasource.WithAccess(auth.WithPrincipal(t.Context(), p), datasource.Access{By: p})
}

func id(t testing.TB, raw string) pgtype.UUID {
	t.Helper()
	parsed, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

type client struct {
	engine *gin.Engine
	mu     sync.Mutex
	users  map[string]auth.Principal
}

func newClient(register func(auth.Routes)) *client {
	c := &client{engine: gin.New(), users: map[string]auth.Principal{}}
	c.engine.Use(func(g *gin.Context) {
		c.mu.Lock()
		p, ok := c.users[g.GetHeader("X-As")]
		c.mu.Unlock()
		if ok {
			g.Request = g.Request.WithContext(datasource.WithAccess(auth.WithPrincipal(g.Request.Context(), p), datasource.Access{By: p}))
		}
	})
	register(auth.NewRoutes(c.engine.Group("/api/v1")))
	return c
}

func (c *client) as(name string, p auth.Principal) {
	c.mu.Lock()
	c.users[name] = p
	c.mu.Unlock()
}

func (c *client) do(t testing.TB, as, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(t.Context(), method, target, r)
	req.Header.Set("X-As", as)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	c.engine.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t testing.TB, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return v
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	got := decode[map[string]any](t, rec)
	if rec.Code != status || got["code"] != code || (message != "" && got["error"] != message) {
		t.Errorf("got %d %s, want %d %s %q", rec.Code, rec.Body, status, code, message)
	}
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("got %d %s, want %d", rec.Code, rec.Body, status)
	}
}

func (w *world) chatAsk(t *testing.T, by auth.Principal, dashboard, subject any) pgtype.UUID {
	t.Helper()
	chat := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ('00000000-0000-0000-0000-000000000001', 'home', 'private', 'user', $1) RETURNING id`, by.ID)
	run := w.uuid(t, `INSERT INTO runs (workspace_id, dashboard_id, conversation_id, kind, intent, input, subject_observation_id, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $3, 'ask', 'ask', '{}', $2::uuid, $4, $5, $6, 'user') RETURNING id`, dashboard, subject, chat, string(by.Kind), by.ID, by.Name)
	w.exec(t, `INSERT INTO messages (id, workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES ($1, '00000000-0000-0000-0000-000000000001', $2, $3, $4, $5, 'Why did checkout fail?')`, run, chat, string(by.Kind), by.ID, by.Name)
	w.exec(t, `UPDATE runs SET message_id = id WHERE id = $1`, run)
	return run
}
