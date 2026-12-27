package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/testcontainers/testcontainers-go"
	tcclickhouse "github.com/testcontainers/testcontainers-go/modules/clickhouse"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/observebase/observebase/internal/accessrequests"
	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/agentsview"
	"github.com/observebase/observebase/internal/alertrules"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/clickhouse"
	"github.com/observebase/observebase/internal/datasource/loki"
	"github.com/observebase/observebase/internal/datasource/prometheus"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/drafts"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/health"
	"github.com/observebase/observebase/internal/homedash"
	"github.com/observebase/observebase/internal/imports"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/livetext"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/internal/public"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/queryproxy/proxyhttp"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/runresults"
	"github.com/observebase/observebase/internal/runsession"
	"github.com/observebase/observebase/internal/savedsearches"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/search"
	"github.com/observebase/observebase/internal/services"
	"github.com/observebase/observebase/internal/signals"
	"github.com/observebase/observebase/internal/stars"
	"github.com/observebase/observebase/internal/studio"
	"github.com/observebase/observebase/internal/tctest"
	"github.com/observebase/observebase/internal/transcript"
	"github.com/observebase/observebase/internal/viewers"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacesettings"
)

const (
	prometheusImage = "prom/prometheus:v3.15.0@sha256:efd719c99d83b060d9daefdcf00360461adf279f45ef5391f8d111892118753e"
	unknownID       = "0190a5c0-0000-7000-8000-00000000abcd"
)

var (
	publicURL = &url.URL{Scheme: "https", Host: "observebase.example.com"}
	linkBase  = links.NewBase(publicURL, nil, false)
)

var (
	promOnce sync.Once
	promAddr string
	promErr  error
)

func prometheusURL(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Docker")
	}
	promOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		c, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
			return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
				ContainerRequest: testcontainers.ContainerRequest{
					Image:        prometheusImage,
					ExposedPorts: []string{"9090/tcp"},
					Files:        []testcontainers.ContainerFile{{HostFilePath: "testdata/prometheus_ext.yml", ContainerFilePath: "/etc/prometheus/prometheus.yml", FileMode: 0o644}},
					WaitingFor:   wait.ForHTTP("/-/ready").WithPort("9090/tcp"),
				},
				Started: true,
			})
		})
		if err != nil {
			promErr = err
			return
		}
		promAddr, promErr = c.PortEndpoint(ctx, "9090/tcp", "http")
	})
	if promErr != nil {
		t.Fatal("start prometheus:", promErr)
	}
	return promAddr
}

const clickhouseImage = "clickhouse/clickhouse-server:26.8.15.10-distroless@sha256:4c918ac7ccad3c9f4b0d53e9abc939ff5f4cc101cb5a53f1832a6bcb884961b4"

var (
	chOnce sync.Once
	chAddr string
	chErr  error
)

func clickhouseSource(t *testing.T) datasource.Instance {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Docker")
	}
	chOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		c, err := tctest.Retry(ctx, func() (*tcclickhouse.ClickHouseContainer, error) {
			return tcclickhouse.Run(ctx, clickhouseImage,
				tcclickhouse.WithUsername("otel"),
				tcclickhouse.WithPassword("otel"),
				tcclickhouse.WithDatabase("otel"),
				tcclickhouse.WithInitScripts("testdata/clickhouse_ext.sql"),
				testcontainers.WithEnv(map[string]string{"CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT": "1"}),
			)
		})
		if err != nil {
			chErr = err
			return
		}
		chAddr, chErr = c.ConnectionHost(ctx)
	})
	if chErr != nil {
		t.Fatal("start clickhouse:", chErr)
	}
	ds, err := clickhouse.New(clickhouse.Options{Addr: chAddr, Database: "otel", Username: "observebase_ro", Password: datasource.NewSecret("observebase")})
	if err != nil {
		t.Fatal(err)
	}
	return datasource.Instance{UID: "ch", Name: "ClickHouse", Datasource: ds}
}

type world struct {
	t        *testing.T
	db       *dbtest.Database
	reg      *tools.Registry
	sources  *datasource.Registry
	access   *folders.Access
	dash     *dashboards.Service
	props    *proposals.Service
	entries  *knowledge.Service
	obs      *observations.Service
	answers  *answers.Service
	threads  *conversations.Service
	runs     *revisions.Service
	searches *savedsearches.Service
	general  pgtype.UUID

	admin, editor, viewer auth.Principal
}

type worldOption func(*tools.Deps, *datasource.Registry)

func newWorld(t *testing.T, extra []datasource.Instance, opts ...worldOption) *world {
	t.Helper()
	d := dbtest.New(t)
	prom := func() datasource.Datasource {
		p, err := prometheus.New(prometheus.Options{URL: prometheusURL(t)})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	instances := append([]datasource.Instance{
		{UID: "prom", Name: "Prometheus", Datasource: prom()},
		{UID: "secret", Name: "Admin metrics", Datasource: prom(), Audience: datasource.AudienceAdmins},
	}, extra...)
	logger := slog.New(slog.DiscardHandler)
	registry, err := datasource.NewRegistry(logger, instances...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })

	access := folders.NewAccess(d.DB)
	requests := accessrequests.New(d.DB, access)
	principals, err := auth.New(auth.Config{PublicURL: publicURL, IssuerURL: "https://idp.example.com"}, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	runner := queryproxy.NewRunner(registry, logger)
	dash := dashboards.New(d.DB, runner, access, logger)
	entries := knowledge.New(d.DB, access)
	props := proposals.New(d.DB, access, dash, entries, logger)
	dash.SetProposer(props.Propose)
	props.LoadPrincipalsWith(principals.Principal)
	proxy := proxyhttp.NewHandler(runner, dash, dash, access, registry, logger)
	imp := imports.New(d.DB, dash, access, registry, logger)
	notes := annotations.New(d.DB, access, annotations.WithPanels(dash))
	obs := observations.New(d.DB, access, proxy, linkBase, logger, observations.WithOutputs(dash, notes), observations.WithPlacement(dash.Placement()))
	answerSvc, err := answers.New(d.DB, access, dash, obs, logger)
	if err != nil {
		t.Fatal(err)
	}
	th := conversations.NewService(d.DB, access, dash, notes, obs, props)
	props.OnClosed(th)
	answerSvc.ReadThreadsWith(th.ReadableMessages)
	answerSvc.NameDatasourcesWith(func(ctx context.Context, by auth.Principal) map[string]string {
		names := map[string]string{}
		for _, in := range registry.Visible(datasource.WithAccess(ctx, datasource.Access{By: by})) {
			names[in.UID] = in.Name
		}
		return names
	})
	observebase := revisions.ObservebaseOptions{
		DashboardURL:       func(_ context.Context, id, title string) string { return links.Dashboard(publicURL, id, title) },
		ObservationURL:     func(_ context.Context, id string) string { return links.Observation(publicURL, id) },
		ShareTitle:         obs.RenameFromChat,
		ObservationVisible: obs.Visible,
	}
	models := catalogue.New(catalogue.Input{Provider: "anthropic", Models: []string{"claude", "haiku"}, Efforts: []string{"low", "medium", "high"}, Effort: "medium", QuestionEffort: "high"})
	runs := revisions.NewService(d.DB, logger,
		revisions.WithCatalogue(models), revisions.WithPanels(dash), revisions.WithSpecs(dash), revisions.WithPrincipals(principals), revisions.WithAccess(access),
		revisions.WithConversations(conversations.NewRuns()), revisions.WithBuiltInAgentWhen(func(context.Context) bool { return true }), revisions.WithClaimSweepEvery(0),
		revisions.WithObservations(runObservations{obs}), revisions.WithBuilds(buildStore{dash}),
		revisions.WithDatasourceCheck(func(ctx context.Context, by auth.Principal, uid string) bool {
			_, err := registry.Describe(datasource.WithAccess(ctx, datasource.Access{By: by}), uid)
			return err == nil
		}))
	answerSvc.RecordAnswerReadsWith(runs.RecordAnswerRead)
	th.ReadChatsWith(runs)
	asks := conversations.NewAsks(th, runs)
	claimService := claims.New(claims.Config{DB: d.DB, Runs: runs, Listen: d.Listen, Served: workspace.NewServed(workspace.Default()), Links: linkBase, InstanceID: "test", Logger: logger})
	sessions := runsession.New(runsession.Config{
		DB: d.DB, Runs: runs, Claims: claimService, Builds: dash, Dashboards: dash, Imports: imp, Statuses: registry, Datasources: registry, Steps: claimService, Logger: logger,
	})
	agentTools := &customAgentTools{}
	customAgents := studio.New(studio.Config{
		DB: d.DB, Access: access, Observations: obs, Tools: agentTools, Principals: principals, Runs: runs,
		DatasourceReadable: func(ctx context.Context, by auth.Principal, uid string) bool {
			_, err := registry.Describe(datasource.WithAccess(ctx, datasource.Access{By: by}), uid)
			return err == nil
		},
		Choice: func(ctx context.Context, model, effort *string) (string, error) {
			choice, err := runs.ResolveChoice(ctx, model, effort)
			return choice.Model, err
		},
		Priced:   func(context.Context, *string) (bool, error) { return true, nil },
		Activity: activity.NewStore(d.DB, access),
		Logger:   logger,
	})
	runs.CustomAgentsWith(customAgents)
	searches := savedsearches.New(d.DB, access, registry, linkBase, logger)
	objectKinds := objects.New(slices.Concat(
		dash.Objects(), obs.Objects(), props.Objects(), entries.Objects(), answerSvc.Objects(), searches.Objects(),
		registry.Objects(), signals.New(signals.Deps{Datasources: registry}).Objects(), customAgents.Objects(), alerts.New(d.DB, access).Objects(), runs.Objects(),
	)...)
	runs.ObjectsWith(objectKinds)
	deps := tools.Deps{
		CustomAgents:   customAgents,
		Results:        runresults.NewStore(d.DB),
		RecentSearches: signals.New(signals.Deps{Datasources: registry, DB: d.DB, Logger: logger}),
		AgentList:      agentsview.NewHandler(d.DB, agentsview.Observebase{}, workspacesettings.New(d.DB, logger, nil), logger),
		Datasources:    registry,
		Runner:         runner,
		Dashboards:     dash,
		Threads:        th,
		Asks:           asks,
		Proposals:      props,
		Imports:        imp,
		Folders:        access,
		Findings:       answerSvc,
		Observations:   obs,
		SavedSearches:  searches,
		Services:       services.New(d.DB, registry, runner, logger),
		Objects:        objectKinds,
		Health:         health.New(health.Deps{DB: d.DB, Runner: runner, Access: access, Links: linkBase, Logger: logger, Job: "dashboard_health"}),
		StartHealthRun: func(context.Context) {},
		Annotations:    notes,
		Alerts:         alerts.New(d.DB, access),
		AlertRules:     alertrules.New(alertrules.Deps{DB: d.DB, Alerts: alerts.New(d.DB, access), Signals: signals.New(signals.Deps{Datasources: registry}), Logger: logger}),
		Knowledge:      entries,
		Activity:       activity.NewStore(d.DB, access),
		Changes:        &transcript.Builder{Log: activity.NewStore(d.DB, access), Access: access},
		Audit:          trail.NewReader(d.DB, logger),
		Models:         models,
		Runs:           revisions.NewRunDesk(runs, observebase),
		RunControls:    runs,
		Claims:         claimService,
		RunSessions:    sessions,
		RunQuestions:   runs,
		LiveText:       livetext.New(d.DB),
		Search:         search.New(d.DB, access, linkBase),
		Stars:          stars.New(d.DB, access),
		AccessRequests: requests,
		Viewers:        viewers.New(d.DB),
		Home:           homedash.New(d.DB, access),
		MCPSources:     inboundmcp.New(inboundmcp.Deps{DB: d.DB, Key: sealed.Key(strings.Repeat("k", 32)), Logger: logger}),
		PublicLinks:    public.New(d.DB, access, dash, registry, linkBase, logger, public.WithRCAs(obs), public.WithVariableOptions(proxy)),
		Links:          linkBase,
		Logger:         logger,
	}
	for _, opt := range opts {
		opt(&deps, registry)
	}
	draftJobs := drafts.NewJobs(drafts.JobsConfig{
		DB: d.DB, Model: deps.Drafts, On: func(context.Context) bool { return true },
		Principals: principals, Pace: drafts.DefaultPace(), Logger: logger,
	})
	deps.DraftAsker = draftJobs
	registryOfTools := tools.New(deps)
	draftJobs.WriteWith(registryOfTools)
	if deps.Drafts != nil {
		workDrafts(t, draftJobs)
	}
	agentTools.registry = registryOfTools
	w := &world{t: t, db: d, reg: registryOfTools, sources: registry, access: access, dash: dash, props: props, obs: obs, answers: answerSvc, threads: th, runs: runs, searches: deps.SavedSearches, entries: entries}
	w.general = w.uuid(`SELECT general_folder_id()`)
	w.admin = w.user("ada", auth.RoleAdmin)
	w.editor = w.user("eve", auth.RoleEditor)
	w.viewer = w.user("vic", auth.RoleViewer)
	return w
}

func workDrafts(t *testing.T, jobs *drafts.Jobs) {
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		jobs.Run(ctx, workspace.NewServed(workspace.Default()))
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
}

type customAgentTools struct{ registry *tools.Registry }

func (t *customAgentTools) Check(ctx context.Context, owner auth.Principal, names []string) error {
	return t.registry.CheckAllowlist(ctx, owner, names)
}

func (t *customAgentTools) Allowable(ctx context.Context, owner auth.Principal) []studio.ToolInfo {
	var out []studio.ToolInfo
	for _, f := range t.registry.AllowableTools(ctx, owner) {
		out = append(out, studio.ToolInfo{Name: f.Name, Description: f.Description})
	}
	return out
}

type runObservations struct{ service *observations.Service }

func (r runObservations) OpenForRun(ctx context.Context, q *dbsqlc.Queries, in revisions.RunObservationOpen) (pgtype.UUID, error) {
	id, err := r.service.OpenForRun(ctx, q, observations.RunOpen{Run: in.Run, By: in.By, ObservationID: in.ObservationID, Strict: in.Strict})
	if errors.Is(err, observations.ErrNotFound) {
		return id, revisions.ErrObservationNotFound
	}
	return id, err
}

type buildStore struct{ service *dashboards.Service }

func (b buildStore) ViewBuild(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (revisions.BuildView, error) {
	build, err := b.service.ViewBuild(ctx, by, requestID)
	switch {
	case errors.Is(err, dashboards.ErrNoBuild):
		return revisions.BuildView{}, revisions.ErrNoBuild
	case errors.Is(err, dashboards.ErrBuildNotFound):
		return revisions.BuildView{}, revisions.ErrBuildNotFound
	case err != nil:
		return revisions.BuildView{}, err
	}
	raw, err := json.Marshal(build.Spec)
	progress := build.Progress()
	return revisions.BuildView{RequestID: build.RequestID.String(), Saves: build.Saves, PlannedPanels: progress.PlannedPanels, Panels: progress.Panels, Spec: raw, UpdatedAt: build.UpdatedAt.UTC().Format(time.RFC3339)}, err
}

func (b buildStore) SaveStoppedBuild(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (revisions.SavedBuild, error) {
	dash, ver, replayed, err := b.service.SaveStoppedBuild(ctx, by, requestID)
	return revisions.SavedBuild{DashboardID: dash.ID, Version: ver.Number, Replayed: replayed}, err
}

func (b buildStore) SaveDraft(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (revisions.SavedBuild, error) {
	saved, err := b.service.SaveDraft(ctx, by, requestID)
	out := revisions.SavedBuild{DashboardID: saved.Dashboard.ID, Version: saved.Version.Number, Replayed: saved.Replayed}
	if saved.Proposal != nil {
		out.ProposalID, out.Version = saved.Proposal.ID, 0
	}
	return out, err
}

func (b buildStore) DiscardDraft(ctx context.Context, by auth.Principal, requestID pgtype.UUID) error {
	return b.service.DiscardDraft(ctx, by, requestID)
}

func (w *world) user(name string, role auth.Role) auth.Principal {
	w.t.Helper()
	row, err := w.db.Queries().UpsertUser(w.t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example.com", OidcSubject: name, Email: name + "@example.com", Name: name})
	if err != nil {
		w.t.Fatal(err)
	}
	w.exec(`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2) ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, row.ID, string(role))
	return auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Email: row.Email, Name: name, Role: role}
}

func (w *world) uuid(query string, args ...any) pgtype.UUID {
	w.t.Helper()
	return mustID(w.t, w.text(query, args...))
}

func (w *world) text(query string, args ...any) string {
	w.t.Helper()
	var s string
	if err := w.db.SQLDB(w.t).QueryRowContext(w.t.Context(), query, args...).Scan(&s); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
	return s
}

func (w *world) count(query string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.db.SQLDB(w.t).QueryRowContext(w.t.Context(), query, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
	return n
}

func (w *world) exec(query string, args ...any) {
	w.t.Helper()
	if _, err := w.db.SQLDB(w.t).ExecContext(w.t.Context(), query, args...); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
}

func mustID(t *testing.T, raw string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatalf("uuid %q: %v", raw, err)
	}
	return id
}

func as(ctx context.Context, p auth.Principal) context.Context {
	return datasource.WithAccess(auth.WithPrincipal(ctx, p), datasource.Access{By: p})
}

type out struct {
	tools.Result
	body map[string]any
	raw  string
}

func (o out) code() string {
	c, _ := o.body["code"].(string)
	return c
}

func (o out) str(key string) string {
	s, _ := o.body[key].(string)
	return s
}

func (o out) list(key string) []any {
	l, _ := o.body[key].([]any)
	return l
}

func wantTotalCount(t *testing.T, o out, want int) {
	t.Helper()
	if got, ok := o.body["total_count"].(float64); !ok || int(got) != want {
		t.Errorf("total_count = %v, want %d in %.300s", o.body["total_count"], want, o.raw)
	}
}

func (w *world) callCtx(ctx context.Context, name string, input any) out {
	w.t.Helper()
	var raw json.RawMessage
	switch in := input.(type) {
	case nil:
		raw = json.RawMessage(`{}`)
	case string:
		raw = json.RawMessage(in)
	default:
		b, err := json.Marshal(in)
		if err != nil {
			w.t.Fatal(err)
		}
		raw = b
	}
	res, err := w.reg.Call(ctx, name, raw)
	if err != nil {
		w.t.Fatalf("%s(%s): %v", name, raw, err)
	}
	b, err := json.Marshal(res.Content)
	if err != nil {
		w.t.Fatal(err)
	}
	o := out{Result: res, raw: string(b)}
	_ = json.Unmarshal(b, &o.body)
	return o
}

func (w *world) call(p auth.Principal, name string, input any) out {
	w.t.Helper()
	return w.callCtx(as(w.t.Context(), p), name, input)
}

func (w *world) callIn(p auth.Principal, run tools.Run, name string, input any) out {
	w.t.Helper()
	return w.callCtx(inRun(w.t.Context(), p, run), name, input)
}

func inRun(ctx context.Context, p auth.Principal, run tools.Run) context.Context {
	run.Access = datasource.Access{By: p}
	return tools.WithRun(auth.WithPrincipal(ctx, p), run)
}

func (w *world) ok(p auth.Principal, name string, input any) out {
	w.t.Helper()
	o := w.call(p, name, input)
	if o.IsError {
		w.t.Fatalf("%s: %s", name, o.raw)
	}
	return o
}

func (w *world) okIn(p auth.Principal, run tools.Run, name string, input any) out {
	w.t.Helper()
	o := w.callIn(p, run, name, input)
	if o.IsError {
		w.t.Fatalf("%s in run: %s", name, o.raw)
	}
	return o
}

func wantCode(t *testing.T, o out, code string) {
	t.Helper()
	if !o.IsError || o.code() != code {
		t.Fatalf("got %v %s, want error %s", o.IsError, o.raw, code)
	}
}

func wantIn(t *testing.T, o out, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(o.raw, part) {
			t.Errorf("%s does not contain %q", o.raw, part)
		}
	}
}

const textSpec = `{"specVersion":"0","title":%q,"time":{"from":"now-1h","to":"now"},"panels":[{"id":"note","type":"text","gridPos":{"x":0,"y":0,"w":12,"h":4},"content":"hello"}]}`

func promSpec(title string) string {
	return fmt.Sprintf(`{"specVersion":"0","title":%q,"time":{"from":"now-1h","to":"now"},"panels":[{"id":"up","type":"timeseries","title":"Up","gridPos":{"x":0,"y":0,"w":12,"h":8},"datasource":"prom","queries":[{"query":"vector(1)"}]}]}`, title)
}

func (w *world) dashboard(by auth.Principal, folder pgtype.UUID, title string) string {
	w.t.Helper()
	d, _, err := w.dash.Create(as(w.t.Context(), by), by, folder, fmt.Appendf(nil, textSpec, title), "")
	if err != nil {
		w.t.Fatal(err)
	}
	return d.ID
}

func (w *world) folder(by auth.Principal, title string) pgtype.UUID {
	w.t.Helper()
	o := w.ok(by, "create_folder", map[string]any{"title": title})
	return mustID(w.t, o.str("id"))
}

func (w *world) privateFolder(owner auth.Principal) pgtype.UUID {
	w.t.Helper()
	return w.uuid(`SELECT id::text FROM folders WHERE personal AND owner_id = $1`, owner.ID)
}

func (w *world) request(by auth.Principal, intent string, dashboard any) string {
	w.t.Helper()
	return w.text(`INSERT INTO runs (workspace_id, dashboard_id, kind, intent, input, base_version, requested_by_kind, requested_by_id, requested_by_name, origin, state)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, CASE WHEN $1::uuid IS NULL OR $5 = 'ask' THEN 'ask' ELSE 'revise' END, $5,
			'{"prompt": "why"}', CASE WHEN $1::uuid IS NOT NULL AND $5 <> 'ask' THEN 1 END, $2, $3, $4, 'user', 'running') RETURNING id::text`,
		dashboard, string(by.Kind), by.ID, by.Name, intent)
}

func rawJSON(s string) json.RawMessage { return json.RawMessage(s) }

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(15 * time.Second)
	for !done() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("%s never happened", what)
		}
	}
}

const lokiImage = "grafana/loki:3.7.9@sha256:0db216b630ae1f348a1584c67f3cead8b4c1fc839169a39501db664744158e28"

var (
	lokiOnce sync.Once
	lokiAddr string
	lokiErr  error
)

func lokiSource(t *testing.T) datasource.Instance {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Docker")
	}
	lokiOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		c, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
			return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
				ContainerRequest: testcontainers.ContainerRequest{
					Image:        lokiImage,
					Cmd:          []string{"-config.file=/etc/loki/loki.yaml"},
					ExposedPorts: []string{"3100/tcp"},
					Files:        []testcontainers.ContainerFile{{HostFilePath: "testdata/loki_ext.yaml", ContainerFilePath: "/etc/loki/loki.yaml", FileMode: 0o644}},
					WaitingFor:   wait.ForHTTP("/ready").WithPort("3100/tcp").WithStartupTimeout(3 * time.Minute),
				},
				Started: true,
			})
		})
		if err != nil {
			lokiErr = err
			return
		}
		if lokiAddr, lokiErr = c.PortEndpoint(ctx, "3100/tcp", "http"); lokiErr == nil {
			lokiErr = seedLoki(ctx, lokiAddr, time.Now().Add(-5*time.Minute))
		}
	})
	if lokiErr != nil {
		t.Fatal("start loki:", lokiErr)
	}
	ds, err := loki.New(loki.Options{URL: lokiAddr, TenantID: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	return datasource.Instance{UID: "loki", Name: "Loki", Datasource: ds}
}

func seedLoki(ctx context.Context, base string, start time.Time) error {
	stream := func(labels string, lines ...string) string {
		values := make([]string, len(lines))
		for i, line := range lines {
			values[i] = fmt.Sprintf(`["%d",%q]`, start.Add(time.Duration(i)*time.Minute).UnixNano(), line)
		}
		return `{"stream":` + labels + `,"values":[` + strings.Join(values, ",") + `]}`
	}
	body := `{"streams":[` +
		stream(`{"service_name":"checkout","level":"error"}`,
			`{"msg":"payment declined for order 1","duration_ms":120,"trace_id":"5b8efff798038103d269b633813fc60c"}`,
			`{"msg":"payment declined for order 2","duration_ms":340,"trace_id":"5b8efff798038103d269b633813fc60c"}`) + `,` +
		stream(`{"service_name":"cart","level":"info"}`,
			`{"msg":"item added","duration_ms":10}`, `{"msg":"item added","duration_ms":12}`, `{"msg":"item removed","duration_ms":8}`) +
		`]}`
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/loki/api/v1/push", strings.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Scope-OrgID", "shop")
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusNoContent {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("seed loki: %w", ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
}
