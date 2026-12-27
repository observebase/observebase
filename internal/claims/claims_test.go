package claims

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type world struct {
	t    *testing.T
	d    *dbtest.Database
	runs *revisions.Service
	svc  *Service
	logs *logtest.Capture
}

func baseCatalogue() catalogue.Catalogue {
	return catalogue.New(catalogue.Input{Provider: "anthropic", Models: []string{"claude", "haiku"}, Efforts: []string{"low", "medium", "high"}, Effort: "medium", QuestionEffort: "high"})
}

func newWorld(t *testing.T, edit func(*Config)) *world {
	t.Helper()
	return newWorldWith(t, baseCatalogue(), edit)
}

func newWorldWith(t *testing.T, models catalogue.Source, edit func(*Config)) *world {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	principals, err := auth.New(auth.Config{PublicURL: &url.URL{Scheme: "https", Host: "observebase.example"}, IssuerURL: "https://idp.example"}, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	runs := revisions.NewService(d.DB, logger, revisions.WithPrincipals(principals), revisions.WithAccess(folders.NewAccess(d.DB)), revisions.WithConversations(conversations.NewRuns()), revisions.WithBuiltInAgentWhen(func(context.Context) bool { return true }), revisions.WithClaimSweepEvery(0), revisions.WithCatalogue(models))
	c := Config{DB: d.DB, Runs: runs, Listen: d.Listen, Served: workspace.NewServed(workspace.Default()), Links: links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example"}, nil, false), InstanceID: "server-1", Logger: logger}
	if edit != nil {
		edit(&c)
	}
	return &world{t: t, d: d, runs: runs, svc: New(c), logs: logs}
}

func (w *world) user(name string) auth.Principal {
	w.t.Helper()
	row, err := w.d.Queries().UpsertUser(w.t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example", OidcSubject: name, Email: strings.ToLower(name) + "@example.com", Name: name})
	if err != nil {
		w.t.Fatal(err)
	}
	w.d.Exec(w.t, `INSERT INTO workspace_members (workspace_id, user_id, role) SELECT id, $1, 'editor' FROM workspaces ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, row.ID)
	return auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Name: name, Email: row.Email, Role: auth.RoleEditor}
}

func (w *world) ask(by auth.Principal, req revisions.StartRequest) revisions.Run {
	w.t.Helper()
	started, err := w.runs.Start(workspace.With(w.t.Context(), workspace.Default()), by, req)
	if err != nil {
		w.t.Fatal(err)
	}
	return started.Run
}

func prompt(s string) revisions.StartRequest { return revisions.StartRequest{Prompt: &s} }

func (w *world) account(name string, takesRuns bool) pgtype.UUID {
	w.t.Helper()
	var id pgtype.UUID
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ($1, $2, '00000000-0000-0000-0000-000000000001') RETURNING id`, name, takesRuns).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *world) state(id pgtype.UUID) revisions.Run {
	w.t.Helper()
	row, err := w.runs.GetByID(w.t.Context(), id)
	if err != nil {
		w.t.Fatal(err)
	}
	return row
}

func (w *world) offer(c Claimer) Offer {
	w.t.Helper()
	offer, err := w.svc.Claim(w.t.Context(), c, 0)
	if err != nil || offer.Run == nil {
		w.t.Fatalf("claim = %+v, %v", offer, err)
	}
	return offer
}

func TestNewNeedsItsDependencies(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Errorf("New without a database did not panic")
		}
	}()
	New(Config{})
}

func TestOnlyThisServersBuiltInAndARunTakingAccountMayClaim(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	runner, idle := w.account("runner", true), w.account("idle", false)
	for _, c := range []struct {
		name    string
		claimer Claimer
		want    error
	}{
		{"another server", Claimer{Kind: revisions.AssignBuiltin, ID: "server-2"}, ErrNotAWorker},
		{"a built-in without an id", Claimer{Kind: revisions.AssignBuiltin}, ErrNotAWorker},
		{"an account with a bad id", Claimer{Kind: revisions.AssignServiceAccount, ID: "x"}, ErrNotAWorker},
		{"an unknown account", Claimer{Kind: revisions.AssignServiceAccount, ID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}.String()}, ErrNotAWorker},
		{"an account that takes no runs", Claimer{Kind: revisions.AssignServiceAccount, ID: idle.String()}, ErrNotAWorker},
		{"an unknown kind", Claimer{Kind: "robot", ID: "x"}, ErrNotAWorker},
		{"a grant with a bad id", Claimer{Kind: revisions.AssignMCP, ID: "x"}, revisions.ErrInvalidClaimant},
		{"this server", w.svc.BuiltIn(), nil},
		{"a run taking account", Claimer{Kind: revisions.AssignServiceAccount, ID: runner.String(), Client: " runner-cli\x00 "}, nil},
	} {
		offer, err := w.svc.Claim(t.Context(), c.claimer, 0)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if c.want == nil && (offer.Run != nil || offer.RetryAfterSeconds != 5) {
			t.Errorf("%s: an empty queue offers %+v", c.name, offer)
		}
	}
	var client string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT client FROM presence WHERE kind = 'worker' AND principal_id = $1`, runner).Scan(&client); err != nil || client != "runner-cli" {
		t.Errorf("worker presence = %q, %v", client, err)
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "record outside agent presence"), "agent_worker_touch_failed")
	if got := w.svc.BuiltIn(); got.Kind != revisions.AssignBuiltin || got.ID != "server-1" {
		t.Errorf("BuiltIn = %+v", got)
	}
}

func TestOnlyTheBuiltInOfferCarriesTheModelAndAgentSettings(t *testing.T) {
	t.Parallel()
	asked := []bool{}
	agent := &AgentSettings{SuggestCalls: 9}
	w := newWorld(t, func(c *Config) {
		c.InternalURL = &url.URL{Scheme: "http", Host: "server-1:8080"}
		c.Model = func(question bool) *ModelSettings {
			asked = append(asked, question)
			return &ModelSettings{Provider: "anthropic", Model: "claude", APIKey: "sk-secret"}
		}
		c.Agent = agent
	})
	ada := w.user("Ada")
	haiku, low := "haiku", "low"
	req := prompt("Why is checkout slow?")
	req.Model, req.Effort = &haiku, &low
	from, to := "now-1h", "now"
	req.From, req.To = &from, &to
	row := w.ask(ada, req)

	offer := w.offer(w.svc.BuiltIn())
	run := offer.Run
	if run.ID != row.ID.String() || run.Attempt != 1 || run.ClaimEpoch != 1 || run.Kind != "build" || run.Intent != "ask" || run.Prompt != "Why is checkout slow?" || run.From == nil || run.To == nil || run.DashboardID != nil || run.BaseVersion != nil || run.RequestedBy.Name != "Ada" {
		t.Errorf("offered run = %+v", run)
	}
	if offer.Model == nil || offer.Model.Model != "haiku" || offer.Model.Effort != "low" || offer.Model.APIKey != "sk-secret" || fmt.Sprint(asked) != "[false]" {
		t.Errorf("model = %+v, asked %v", offer.Model, asked)
	}
	if offer.Agent.SuggestCalls != 9 {
		t.Errorf("agent = %+v", offer.Agent)
	}
	if offer.Session.URL != "http://server-1:8080/mcp" || !strings.HasPrefix(offer.Session.Token, "obt_") || offer.LeaseSeconds != 60 || offer.SystemPrompt.Name != "observebase" || offer.SystemPrompt.Arguments["kind"] != "build" {
		t.Errorf("offer = %+v %+v", offer.Session, offer.SystemPrompt)
	}
	w.logs.AssertAbsent(t, "sk-secret")

	access, found, err := w.svc.Authenticate(t.Context(), "bearer "+offer.Session.Token)
	if err != nil || !found || access.Request.ID != row.ID.String() || access.Request.RequestedBy.Name != "Ada" || access.Request.Attempt != 1 {
		t.Errorf("authenticate = %+v, %v, %v", access.Request, found, err)
	}
	for _, header := range []string{"", offer.Session.Token, "Basic " + offer.Session.Token, "Bearer obt_unknown_token_value_that_is_long_enough_xx", "Bearer abc"} {
		if _, found, err := w.svc.Authenticate(t.Context(), header); found || err != nil {
			t.Errorf("authenticate %q = %v, %v", header, found, err)
		}
	}

	account := w.account("runner", true)
	dash := dashboard(w)
	var assigned revisions.Run
	if err := w.d.InTx(t.Context(), func(q *dbsqlc.Queries) (err error) {
		assigned, err = w.runs.Enqueue(t.Context(), q, revisions.EnqueueParams{DashboardID: dash, Prompt: "Add a panel", BaseVersion: 1, By: ada, Assignee: revisions.Assignee{Kind: revisions.AssignServiceAccount, ID: account}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	outside := w.offer(Claimer{Kind: revisions.AssignServiceAccount, ID: account.String()})
	if outside.Run.ID != assigned.ID.String() || outside.Model != nil || outside.Agent != nil || outside.Session.URL != "https://observebase.example/mcp" || *outside.Run.BaseVersion != 1 || *outside.Run.DashboardID != dash.String() {
		t.Errorf("outside offer = %+v %+v", outside, outside.Run)
	}

	w.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE id = $1`, row.RequestedByID)
	if _, found, err := w.svc.Authenticate(t.Context(), "Bearer "+offer.Session.Token); found || err != nil {
		t.Errorf("a gone requester's token = %v, %v", found, err)
	}
	if _, _, err := w.svc.ClaimedRun(t.Context(), w.svc.BuiltIn(), row.ID.String(), 1, 1); !errors.Is(err, ErrNotYourRun) {
		t.Errorf("a gone requester's run = %v", err)
	}
}

func TestARunWithNoChoiceIsOfferedTheCatalogueDefaultsOverTheProcessSettings(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *Config) {
		c.Model = func(bool) *ModelSettings {
			return &ModelSettings{Provider: "anthropic", Model: "from-process", Effort: "max"}
		}
	})
	w.ask(w.user("Ada"), prompt("Why is checkout slow?"))
	offer := w.offer(w.svc.BuiltIn())
	if offer.Model == nil || offer.Model.Model != "claude" || offer.Model.Effort != "medium" {
		t.Errorf("model = %+v", offer.Model)
	}
}

func dashboard(w *world) pgtype.UUID {
	w.t.Helper()
	q := w.d.Queries()
	row, err := q.CreateDashboard(w.t.Context(), dbsqlc.CreateDashboardParams{Title: "Checkout", Tags: []string{}, CreatedByKind: "user", CreatedByID: pgtype.UUID{Bytes: [16]byte{5}, Valid: true}, CreatedByName: "seed", CreatedVia: "direct"})
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := q.InsertDashboardVersion(w.t.Context(), dbsqlc.InsertDashboardVersionParams{DashboardID: row.ID, Version: 1, Spec: []byte(`{"title":"Checkout","panels":[]}`), Summary: "Created", AuthorKind: "user", AuthorID: pgtype.UUID{Bytes: [16]byte{5}, Valid: true}, AuthorName: "seed"}); err != nil {
		w.t.Fatal(err)
	}
	return row.ID
}

func TestAReportRenewsTheLeaseUntilTheRunIsCanceledOrEnded(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	row := w.ask(ada, prompt("Why is checkout slow?"))
	offer := w.offer(w.svc.BuiltIn())
	me := w.svc.BuiltIn()
	in := ReportInput{RunID: row.ID.String(), Attempt: 1, ClaimEpoch: 1, Note: "  reading the latency panel\x00 "}

	for _, bad := range []ReportInput{{RunID: "x", Attempt: 1}, {RunID: in.RunID, Attempt: 0}, {RunID: in.RunID, Attempt: 2}, {RunID: in.RunID, Attempt: 1, ClaimEpoch: 2}, {RunID: in.RunID, Attempt: 1, ClaimEpoch: -1}} {
		if _, err := w.svc.Report(t.Context(), me, bad); !errors.Is(err, ErrNotYourRun) {
			t.Errorf("report %+v = %v", bad, err)
		}
	}
	if _, err := w.svc.Report(t.Context(), Claimer{Kind: revisions.AssignBuiltin, ID: "server-2"}, in); !errors.Is(err, ErrNotYourRun) {
		t.Errorf("another claimer's report = %v", err)
	}
	answer, err := w.svc.Report(t.Context(), me, in)
	if err != nil || answer.State != "running" || answer.Stop || answer.LeaseUntil == nil || answer.ServerTime == nil {
		t.Fatalf("report = %+v, %v", answer, err)
	}
	recorded, err := w.state(row.ID).Steps(t.Context(), w.d.Queries())
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(recorded)
	if err != nil {
		t.Fatal(err)
	}
	if steps := string(encoded); !strings.Contains(steps, `"reading the latency panel"`) || !strings.Contains(steps, `"report_run"`) {
		t.Errorf("steps = %s", steps)
	}
	in.Note = ""
	if _, req, err := w.svc.ClaimedRun(t.Context(), me, in.RunID, 1, 0); err != nil || req.RequestedBy.Name != "Ada" {
		t.Errorf("claimed run = %+v, %v", req, err)
	}

	if _, err := w.runs.Cancel(t.Context(), row.ID, ada); err != nil {
		t.Fatal(err)
	}
	if answer, err := w.svc.Report(t.Context(), me, in); err != nil || answer.State != "canceling" || !answer.Stop {
		t.Errorf("report after cancel = %+v, %v", answer, err)
	}
	if _, err := w.runs.End(t.Context(), w.state(row.ID), revisions.Ending{}); err != nil {
		t.Fatal(err)
	}
	if answer, err := w.svc.Report(t.Context(), me, in); err != nil || answer.State != "canceled" || !answer.Stop {
		t.Errorf("report after the end = %+v, %v", answer, err)
	}
	if got, err := w.svc.Release(t.Context(), me, in.RunID, 1, 1); err != nil || got.State != "canceled" {
		t.Errorf("releasing an ended run = %+v, %v", got, err)
	}
	if _, found, _ := w.svc.Authenticate(t.Context(), "Bearer "+offer.Session.Token); found {
		t.Errorf("an ended run's token still authenticates")
	}

	kind := "investigate"
	inv := w.ask(ada, revisions.StartRequest{Prompt: &kind, Kind: &kind})
	w.offer(me)
	if _, err := w.runs.Conclude(t.Context(), inv.ID, ada); err != nil {
		t.Fatal(err)
	}
	if answer, err := w.svc.Report(t.Context(), me, ReportInput{RunID: inv.ID.String(), Attempt: 1, ClaimEpoch: 1}); err != nil || !answer.Conclude || answer.Stop {
		t.Errorf("report after conclude = %+v, %v", answer, err)
	}
}

func TestAReleaseHandsTheRunBackAndDropsItsToken(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	first, second := w.ask(ada, prompt("First")), w.ask(ada, prompt("Second"))
	me := w.svc.BuiltIn()
	offer := w.offer(me)
	w.offer(me)
	got, err := w.svc.Release(t.Context(), me, first.ID.String(), 1, 1)
	if err != nil || got.State != "queued" {
		t.Fatalf("release = %+v, %v", got, err)
	}
	if _, found, _ := w.svc.Authenticate(t.Context(), "Bearer "+offer.Session.Token); found {
		t.Errorf("a released run's token still authenticates")
	}
	if _, err := w.svc.Release(t.Context(), me, first.ID.String(), 1, 1); !errors.Is(err, ErrNotYourRun) {
		t.Errorf("releasing twice = %v", err)
	}
	again := w.offer(me)
	if again.Run.ID != first.ID.String() || again.Run.Attempt != 1 || again.Run.ClaimEpoch != 2 {
		t.Errorf("the released run came back as %+v", again.Run)
	}
	if err := w.svc.ReleaseHeld(t.Context(), me); err != nil {
		t.Fatal(err)
	}
	for _, id := range []pgtype.UUID{first.ID, second.ID} {
		if row := w.state(id); row.State != "queued" || row.Attempts != 0 {
			t.Errorf("after ReleaseHeld %s is %s at attempt %d", id, row.State, row.Attempts)
		}
	}
}

type fixedSettings config.WorkspaceSettings

func (f fixedSettings) For(context.Context) (config.WorkspaceSettings, error) {
	return config.WorkspaceSettings(f), nil
}

type switchableSettings struct{ current atomic.Pointer[Settings] }

func (s *switchableSettings) For(ctx context.Context) (config.WorkspaceSettings, error) {
	return (*s.current.Load()).For(ctx)
}

type unreadSettings struct{}

func (unreadSettings) For(context.Context) (config.WorkspaceSettings, error) {
	return config.WorkspaceSettings{}, errors.New("unread")
}

func TestTheOfferTakesTheModelCallCapFromTheWorkspace(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *Config) {
		c.Agent = &AgentSettings{SuggestCalls: 9, MaxModelCalls: 7}
		c.Settings = fixedSettings{AgentRunMaxModelCalls: 300}
	})
	w.ask(w.user("Ada"), prompt("Why is checkout slow?"))
	if offer := w.offer(w.svc.BuiltIn()); offer.Agent == nil || offer.Agent.MaxModelCalls != 300 || offer.Agent.SuggestCalls != 9 {
		t.Errorf("agent = %+v", offer.Agent)
	}
}

func TestARunIsNotOfferedWhenTheWorkspaceSettingsCannotBeRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *Config) { c.Settings = unreadSettings{} })
	row := w.ask(w.user("Ada"), prompt("Why is checkout slow?"))
	if _, err := w.svc.Claim(t.Context(), w.svc.BuiltIn(), 0); err == nil {
		t.Fatal("a run was offered without its settings")
	}
	if got := w.state(row.ID); got.State != "queued" {
		t.Errorf("the run is %s, want it released", got.State)
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "read the workspace settings; releasing the run"), "workspace_settings_failed")
}

func TestAReportUsesTheTimeLimitTheAttemptWasOfferedWith(t *testing.T) {
	t.Parallel()
	settings := &switchableSettings{}
	var offered Settings = fixedSettings{AgentRunTimeout: time.Hour}
	settings.current.Store(&offered)
	w := newWorld(t, func(c *Config) { c.Settings = settings })
	row := w.ask(w.user("Ada"), prompt("Why is checkout slow?"))
	me := w.svc.BuiltIn()
	w.offer(me)
	var changed Settings = unreadSettings{}
	settings.current.Store(&changed)
	in := ReportInput{RunID: row.ID.String(), Attempt: 1, ClaimEpoch: 1}
	if answer, err := w.svc.Report(t.Context(), me, in); err != nil || answer.State != "running" {
		t.Fatalf("report with unreadable settings = %+v, %v", answer, err)
	}
	w.d.Exec(t, `UPDATE run_tokens SET expires_at = now() - interval '1 second' WHERE run_id = $1`, row.ID)
	changed = fixedSettings{}
	settings.current.Store(&changed)
	if answer, err := w.svc.Report(t.Context(), me, in); err != nil || answer.State != "failed" || !answer.Stop {
		t.Errorf("report past the offered limit = %+v, %v", answer, err)
	}
}

func TestAReportRenewsTheTokensOfAnAttemptOfferedWithoutATimeLimit(t *testing.T) {
	t.Parallel()
	settings := &switchableSettings{}
	var offered Settings = fixedSettings{}
	settings.current.Store(&offered)
	w := newWorld(t, func(c *Config) { c.Settings = settings })
	row := w.ask(w.user("Ada"), prompt("Why is checkout slow?"))
	me := w.svc.BuiltIn()
	w.offer(me)
	var later Settings = fixedSettings{AgentRunTimeout: time.Hour}
	settings.current.Store(&later)
	w.d.Exec(t, `UPDATE run_tokens SET expires_at = now() - interval '1 second' WHERE run_id = $1`, row.ID)
	in := ReportInput{RunID: row.ID.String(), Attempt: 1, ClaimEpoch: 1}
	if answer, err := w.svc.Report(t.Context(), me, in); err != nil || answer.State != "running" {
		t.Fatalf("report = %+v, %v", answer, err)
	}
	var live int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM run_tokens WHERE run_id = $1 AND expires_at > now()`, row.ID).Scan(&live); err != nil || live != 1 {
		t.Errorf("live tokens = %d, %v", live, err)
	}
}

func TestARunPastItsTimeLimitFailsAtItsNextReport(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *Config) { c.Settings = fixedSettings{AgentRunTimeout: time.Hour} })
	ada := w.user("Ada")
	row := w.ask(ada, prompt("Why is checkout slow?"))
	me := w.svc.BuiltIn()
	offer := w.offer(me)
	expires, err := time.Parse(time.RFC3339, offer.Session.ExpiresAt)
	if err != nil || expires.Before(time.Now().Add(59*time.Minute)) {
		t.Errorf("expires_at = %s, %v", offer.Session.ExpiresAt, err)
	}
	in := ReportInput{RunID: row.ID.String(), Attempt: 1, ClaimEpoch: 1}
	if answer, err := w.svc.Report(t.Context(), me, in); err != nil || answer.State != "running" {
		t.Fatalf("report = %+v, %v", answer, err)
	}
	w.d.Exec(t, `UPDATE run_tokens SET expires_at = now() - interval '1 second' WHERE run_id = $1`, row.ID)
	answer, err := w.svc.Report(t.Context(), me, in)
	if err != nil || answer.State != "failed" || !answer.Stop {
		t.Fatalf("report past the limit = %+v, %v", answer, err)
	}
	if ended := w.state(row.ID); ended.FailureCode.String != string(revisions.FailureRunTimeout) || ended.Error.String != timeLimitMessage {
		t.Errorf("ended = %s %q", ended.FailureCode.String, ended.Error.String)
	}
	var tokens int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM run_tokens WHERE run_id = $1`, row.ID).Scan(&tokens); err != nil || tokens != 0 {
		t.Errorf("tokens left = %d, %v", tokens, err)
	}

	other := w.ask(ada, prompt("Why is search slow?"))
	w.offer(me)
	w.d.Exec(t, `DELETE FROM run_tokens WHERE run_id = $1`, other.ID)
	if answer, err := w.svc.Report(t.Context(), me, ReportInput{RunID: other.ID.String(), Attempt: 1, ClaimEpoch: 1}); err != nil || answer.State != "failed" {
		t.Errorf("a run with no token = %+v, %v", answer, err)
	}
}

func TestPruneDropsExpiredTokensAndGoneWorkers(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	row := w.ask(ada, prompt("Why is checkout slow?"))
	w.offer(w.svc.BuiltIn())
	gone, kept := w.account("gone", true), w.account("kept", true)
	for _, id := range []pgtype.UUID{gone, kept} {
		w.svc.touch(t.Context(), Claimer{Kind: revisions.AssignServiceAccount, ID: id.String()})
	}
	w.d.Exec(t, `DELETE FROM service_accounts WHERE id = $1`, gone)
	w.d.Exec(t, `UPDATE run_tokens SET expires_at = now() - interval '1 second' WHERE run_id = $1`, row.ID)
	if err := PruneJob(w.d.DB)(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := PruneWorkersJob(w.d.DB)(t.Context()); err != nil {
		t.Fatal(err)
	}
	var tokens, workers int
	db := w.d.SQLDB(t)
	if err := db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM run_tokens), (SELECT count(*) FROM presence WHERE kind = 'worker')`).Scan(&tokens, &workers); err != nil {
		t.Fatal(err)
	}
	if tokens != 0 || workers != 1 {
		t.Errorf("after prune: %d tokens, %d workers", tokens, workers)
	}
	w.d.Exec(t, `ALTER TABLE presence RENAME TO presence_gone`)
	if err := PruneWorkersJob(w.d.DB)(t.Context()); err == nil {
		t.Errorf("prune without its table succeeded")
	}
}

func TestPruneWorkersKeepsTheWorkersOfAnotherWorkspacesGrantsAndAccounts(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	b := uuid.New()
	w.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'B')`, b, "b-"+b.String()[:8])
	user := w.user("Ada")
	scalar := func(sql string, args ...any) string {
		t.Helper()
		var v string
		if err := w.d.SQLDB(t).QueryRowContext(t.Context(), sql, args...).Scan(&v); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return v
	}
	client := scalar(`INSERT INTO oauth_clients (name, redirect_uris) VALUES ('c', ARRAY['https://a.example/cb']) RETURNING id`)
	grant := scalar(`INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ($1, $2, $3, 'r', now() + interval '1 day') RETURNING id::text`, b, client, user.ID)
	account := scalar(`INSERT INTO service_accounts (name, workspace_id) VALUES ('bot', $1) RETURNING id::text`, b)
	w.d.Exec(t, `INSERT INTO presence (id, kind, principal_kind, principal_id) VALUES ('mcp:' || $1::text, 'worker', 'mcp', $1::uuid), ('service_account:' || $2::text, 'worker', 'service_account', $2::uuid), ('server-1', 'server', NULL, NULL)`, grant, account)

	if err := PruneWorkersJob(w.d.DB)(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := scalar(`SELECT count(*)::text FROM presence WHERE kind = 'worker'`); got != "2" {
		t.Errorf("%s workers left after a prune that saw them held by another workspace, want 2", got)
	}
	w.d.Exec(t, `DELETE FROM oauth_grants WHERE id = $1`, grant)
	w.d.Exec(t, `DELETE FROM service_accounts WHERE id = $1`, account)
	if err := PruneWorkersJob(w.d.DB)(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := scalar(`SELECT count(*)::text FROM presence WHERE kind = 'worker'`); got != "0" {
		t.Errorf("%s workers left after their grant and account were gone, want 0", got)
	}
	if got := scalar(`SELECT count(*)::text FROM presence WHERE kind = 'server'`); got != "1" {
		t.Errorf("%s servers left after a worker prune, want 1", got)
	}
}

func TestARunCannotBeAssignedToAGrantItsWorkspaceCannotSee(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	b := uuid.New()
	w.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'B')`, b, "b-"+b.String()[:8])
	user := w.user("Ada")
	row := w.ask(user, prompt("Why is checkout slow?"))
	offer := w.offer(w.svc.BuiltIn())
	if _, found, err := w.svc.Authenticate(t.Context(), "Bearer "+offer.Session.Token); err != nil || !found {
		t.Fatalf("the run's own token = %v, %v", found, err)
	}
	var client, grant string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO oauth_clients (name, redirect_uris) VALUES ('c', ARRAY['https://a.example/cb']) RETURNING id::text`).Scan(&client); err != nil {
		t.Fatal(err)
	}
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ($1, $2, $3, 'r', now() + interval '1 day') RETURNING id::text`, b, client, user.ID).Scan(&grant); err != nil {
		t.Fatal(err)
	}
	_, err := w.d.SQLDB(t).ExecContext(t.Context(), `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) SELECT workspace_id, 'Elsewhere', 'user', 1, $2::uuid, 'mcp' FROM runs WHERE id = $1`, row.ID, grant)
	if !db.IsForeignKeyViolation(err) {
		t.Errorf("an agent of a grant in another workspace = %v, want a foreign key violation", err)
	}
	if _, found, err := w.svc.Authenticate(t.Context(), "Bearer "+offer.Session.Token); err != nil || !found {
		t.Errorf("the run's own token after the refused assignment = %v, %v", found, err)
	}
}

var inDefault = workspace.With(context.Background(), workspace.Default())

func TestALongPollWaitsForARunAndGivesUpAtItsDeadline(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	w.svc.poll = time.Hour
	ada := w.user("Ada")
	me := w.svc.BuiltIn()

	if offer, err := w.svc.Claim(inDefault, me, 20*time.Millisecond); err != nil || offer.Run != nil || offer.RetryAfterSeconds != 0 {
		t.Errorf("a poll that times out = %+v, %v", offer, err)
	}
	ctx, cancel := context.WithCancel(inDefault)
	cancel()
	if _, err := w.svc.Claim(ctx, me, time.Second); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled poll = %v", err)
	}

	for range maxWaitersPerClaimer {
		if !w.svc.hubFor(inDefault, me).acquire(me.claimant().Key()) {
			t.Fatal("no waiter slot")
		}
	}
	if offer, err := w.svc.Claim(inDefault, me, time.Second); err != nil || offer.RetryAfterSeconds != 5 {
		t.Errorf("a claimer over its waiters = %+v, %v", offer, err)
	}
	for range maxWaitersPerClaimer + 1 {
		w.svc.hubFor(inDefault, me).release(me.claimant().Key())
	}

	listening := make(chan struct{})
	heldWakes := make(chan func(), 16)
	var once sync.Once
	w.svc.listen = func(ctx context.Context, channel string, onListening func(), handle func(string)) error {
		return w.d.Listen(ctx, channel, func() { onListening(); once.Do(func() { close(listening) }) }, func(payload string) {
			heldWakes <- func() { handle(payload) }
		})
	}
	runCtx, stop := context.WithCancel(inDefault)
	done := make(chan struct{})
	go func() { w.svc.Run(runCtx); close(done) }()
	<-listening

	row := w.ask(ada, prompt("Why is checkout slow?"))
	var deliverWake func()
	select {
	case deliverWake = <-heldWakes:
	case <-time.After(10 * time.Second):
		t.Fatal("a new run sent no wake")
	}
	taken := w.offer(me).Run

	got := make(chan Offer, 1)
	go func() {
		offer, err := w.svc.Claim(inDefault, me, 10*time.Second)
		if err != nil {
			t.Error(err)
		}
		got <- offer
	}()
	waiting := time.NewTicker(5 * time.Millisecond)
	defer waiting.Stop()
	for w.waiters() == 0 {
		<-waiting.C
	}
	if _, err := w.svc.Release(inDefault, me, taken.ID, taken.Attempt, taken.ClaimEpoch); err != nil {
		t.Fatal(err)
	}
	deliverWake()
	select {
	case offer := <-got:
		if offer.Run == nil || offer.Run.ID != row.ID.String() {
			t.Errorf("woken offer = %+v", offer)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the waiting claimer was not woken")
	}
	stop()
	<-done
}

func (w *world) waiters() int {
	return int(w.svc.waiting.Load())
}

func TestTheClaimListenerRetriesWithBackoff(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	calls := make(chan int, 4)
	n := 0
	w.svc.listen = func(ctx context.Context, _ string, onListening func(), handle func(string)) error {
		n++
		calls <- n
		if n == 1 {
			onListening()
			handle("x")
			return errors.New("connection to 10.0.0.9 reset")
		}
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { w.svc.Run(ctx); close(done) }()
	for want := 1; want <= 2; want++ {
		select {
		case got := <-calls:
			if got != want {
				t.Errorf("call %d, want %d", got, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no listen call %d", want)
		}
	}
	stop()
	<-done
	record := w.logs.Find(t, "agent claim listener failed")
	w.logs.AssertSafeFailure(t, record, "claims_listener_failed", "10.0.0.9")
	if record["retry_in"] == nil {
		t.Errorf("record = %v", record)
	}

	failing := newWorld(t, nil)
	failing.svc.listen = func(context.Context, string, func(), func(string)) error { return errors.New("down") }
	ctx, stop = context.WithCancel(t.Context())
	done = make(chan struct{})
	go func() { failing.svc.Run(ctx); close(done) }()
	stop()
	<-done
}

func TestCleanTextTrimsDropsNULAndCaps(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   string
		max  int
		want string
	}{
		{"  plain  ", 10, "plain"},
		{"a\x00b", 10, "ab"},
		{"bad \xff utf8", 20, "bad  utf8"},
		{"ééééé", 3, "ééé"},
	} {
		if got := CleanText(c.in, c.max); got != c.want {
			t.Errorf("CleanText(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
		}
	}
	ctx := WithClaimer(t.Context(), Claimer{Kind: revisions.AssignMCP, ID: "g"})
	if c, ok := ClaimerFrom(ctx); !ok || c.ID != "g" {
		t.Errorf("ClaimerFrom = %+v, %v", c, ok)
	}
	if _, ok := ClaimerFrom(t.Context()); ok {
		t.Errorf("a bare context has a claimer")
	}
}

func woken(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestAWakeReachesOnlyThePollersOfItsWorkspace(t *testing.T) {
	t.Parallel()
	other := workspace.Workspace{ID: uuid.New()}
	w := newWorld(t, func(c *Config) { c.Served = workspace.NewServed(workspace.Default(), other) })
	inOther := workspace.With(t.Context(), other)
	handle := make(chan func(string), 1)
	ready := make(chan func(), 1)
	w.svc.listen = func(ctx context.Context, _ string, onListening func(), h func(string)) error {
		handle <- h
		ready <- onListening
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { w.svc.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	send, onListening := <-handle, <-ready

	mine, theirs := w.svc.hubs.For(inDefault).wait(), w.svc.hubs.For(inOther).wait()
	send(revisions.WakePayload(inOther, "run"))
	if woken(mine) || !woken(theirs) {
		t.Fatalf("a wake in the other workspace: default woken %v, other woken %v", woken(mine), woken(theirs))
	}

	theirs = w.svc.hubs.For(inOther).wait()
	send("5b0d3a38-6f7b-4a8c-9a3e-0d5f5b1f9a11")
	if woken(mine) || woken(theirs) {
		t.Fatalf("a bare run id: default woken %v, other woken %v", woken(mine), woken(theirs))
	}

	send(revisions.WakePayload(workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()}), "run"))
	if woken(mine) || woken(theirs) {
		t.Errorf("a wake for a workspace this server does not serve woke a poller")
	}

	onListening()
	if !woken(mine) || !woken(theirs) {
		t.Errorf("connecting woke default %v, other %v; every poller must re-check", woken(mine), woken(theirs))
	}
}

func TestTheCapOnWaitingPollsCountsEveryWorkspaceTogether(t *testing.T) {
	t.Parallel()
	all := &atomic.Int64{}
	mine, theirs := newHub(all), newHub(all)
	for i := range maxWaiters / maxWaitersPerClaimer {
		for range maxWaitersPerClaimer {
			if !mine.acquire(fmt.Sprint("claimer-", i)) {
				t.Fatalf("no waiter slot for claimer %d under the cap", i)
			}
		}
	}
	if theirs.acquire("other") {
		t.Fatal("another workspace's poll went past the process-wide cap")
	}
	mine.release("claimer-0")
	if !theirs.acquire("other") {
		t.Fatal("a freed slot was not available to the other workspace")
	}
}

type fakeProviders struct {
	asked  []string
	reply  func(base ModelSettings, stored string) (ModelSettings, bool, error)
	called int
}

func (f *fakeProviders) ProviderSettings(_ context.Context, base ModelSettings, stored string) (ModelSettings, bool, error) {
	f.called++
	f.asked = append(f.asked, stored)
	return f.reply(base, stored)
}

func withRecord() catalogue.Catalogue {
	return catalogue.Merge(baseCatalogue(), catalogue.New(catalogue.Input{Provider: "prov-aaaaaaaa", ProviderLabel: "vLLM", Record: true, Models: []string{"llama"}, Efforts: []string{"low", "high"}, Effort: "low", QuestionEffort: "high"}))
}

func TestARunOnAProviderRecordIsOfferedThatProvidersSettings(t *testing.T) {
	t.Parallel()
	fake := &fakeProviders{reply: func(base ModelSettings, stored string) (ModelSettings, bool, error) {
		base.Provider, base.Model, base.BaseURL, base.APIKey, base.Effort = "openai", "llama", "http://vllm:8000/v1", "sk-record", "low"
		return base, true, nil
	}}
	w := newWorldWith(t, withRecord(), func(c *Config) {
		c.Providers = fake
		c.Model = func(bool) *ModelSettings {
			return &ModelSettings{Provider: "anthropic", Model: "claude", APIKey: "sk-env"}
		}
	})
	record, high := "prov-aaaaaaaa/llama", "high"
	req := prompt("Why is checkout slow?")
	req.Model, req.Effort = &record, &high
	w.ask(w.user("Ada"), req)

	offer := w.offer(w.svc.BuiltIn())
	want := ModelSettings{Provider: "openai", Model: "llama", BaseURL: "http://vllm:8000/v1", APIKey: "sk-record", Effort: "high"}
	if offer.Model == nil || !reflect.DeepEqual(*offer.Model, want) || fmt.Sprint(fake.asked) != "[prov-aaaaaaaa/llama]" {
		t.Errorf("model = %+v, asked %v", offer.Model, fake.asked)
	}
	w.logs.AssertAbsent(t, "sk-record")
}

func TestARunOnAnEnvironmentModelKeepsTheProcessSettings(t *testing.T) {
	t.Parallel()
	fake := &fakeProviders{reply: func(base ModelSettings, _ string) (ModelSettings, bool, error) { return base, false, nil }}
	w := newWorldWith(t, withRecord(), func(c *Config) {
		c.Providers = fake
		c.Model = func(bool) *ModelSettings {
			return &ModelSettings{Provider: "anthropic", Model: "claude", APIKey: "sk-env"}
		}
	})
	haiku := "haiku"
	req := prompt("Why is checkout slow?")
	req.Model = &haiku
	w.ask(w.user("Ada"), req)
	offer := w.offer(w.svc.BuiltIn())
	if offer.Model == nil || offer.Model.Model != "haiku" || offer.Model.APIKey != "sk-env" || offer.Model.Provider != "anthropic" {
		t.Errorf("model = %+v", offer.Model)
	}
}

func TestARunWhoseProviderIsUnavailableFailsWithThePlainReason(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, withRecord(), func(c *Config) {
		c.Providers = &fakeProviders{reply: func(base ModelSettings, _ string) (ModelSettings, bool, error) {
			return base, true, &UnavailableError{Reason: "vllm.example.com is not on the outbound allowlist"}
		}}
		c.Model = func(bool) *ModelSettings { return &ModelSettings{Provider: "anthropic", Model: "claude"} }
	})
	record := "prov-aaaaaaaa/llama"
	req := prompt("Why is checkout slow?")
	req.Model = &record
	row := w.ask(w.user("Ada"), req)

	offer, err := w.svc.Claim(t.Context(), w.svc.BuiltIn(), 0)
	if err != nil || offer.Run != nil {
		t.Fatalf("claim = %+v %v, want an empty offer", offer, err)
	}
	var state, failure, message string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT state, coalesce(failure_code, ''), coalesce(error, '') FROM runs WHERE id = $1`, row.ID).Scan(&state, &failure, &message); err != nil {
		t.Fatal(err)
	}
	if state != "failed" || failure != string(revisions.FailureProviderError) || message != "vllm.example.com is not on the outbound allowlist" {
		t.Errorf("run = %s %s %q", state, failure, message)
	}
}

func TestARunIsReleasedWhenTheProviderLookupFailsForAnotherReason(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, withRecord(), func(c *Config) {
		c.Providers = &fakeProviders{reply: func(base ModelSettings, _ string) (ModelSettings, bool, error) {
			return base, true, errors.New("pool timeout")
		}}
		c.Model = func(bool) *ModelSettings { return &ModelSettings{Provider: "anthropic", Model: "claude"} }
	})
	record := "prov-aaaaaaaa/llama"
	req := prompt("Why is checkout slow?")
	req.Model = &record
	row := w.ask(w.user("Ada"), req)
	if _, err := w.svc.Claim(t.Context(), w.svc.BuiltIn(), 0); err == nil {
		t.Fatal("claim succeeded")
	}
	var state string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT state FROM runs WHERE id = $1`, row.ID).Scan(&state); err != nil || state != "queued" {
		t.Errorf("run = %s %v, want queued again", state, err)
	}
}

func TestAnUnavailableErrorReadsAsItsReason(t *testing.T) {
	t.Parallel()
	if got := (&UnavailableError{Reason: "gone"}).Error(); got != "gone" {
		t.Errorf("Error = %q", got)
	}
}

func (w *world) a2aAgent(owner auth.Principal, state string) pgtype.UUID {
	w.t.Helper()
	var id pgtype.UUID
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, protocol, card_url, endpoint_url, state, kind)
		VALUES ('00000000-0000-0000-0000-000000000001', 'Pager bot '||$2, 'user', $1, '', 1, 'a2a', 'https://bot.example/card', 'https://bot.example/a2a', $2, 'a2a') RETURNING id`, owner.ID, state).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func TestOnlyTheDispatcherTakesARunOfAnA2AAgentThatTakesRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *Config) { c.InternalURL = &url.URL{Scheme: "http", Host: "server-1:8080"} })
	ada := w.user("Ada")
	pager, down := w.a2aAgent(ada, "active"), w.a2aAgent(ada, "unreachable")
	row := w.ask(ada, prompt("Why is checkout slow?"))
	w.d.Exec(t, `UPDATE runs SET agent_id = $1 WHERE id = $2`, pager, row.ID)

	c := Claimer{Kind: revisions.AssignA2A, ID: pager.String()}
	if _, err := w.svc.Claim(t.Context(), c, 0); !errors.Is(err, ErrNotAWorker) {
		t.Errorf("polling as an A2A agent = %v, want refused", err)
	}
	for name, refused := range map[string]Claimer{
		"a service account":        {Kind: revisions.AssignServiceAccount, ID: w.account("runner", true).String()},
		"an unreachable A2A agent": {Kind: revisions.AssignA2A, ID: down.String()},
		"an A2A agent bad id":      {Kind: revisions.AssignA2A, ID: "x"},
		"an unknown A2A agent":     {Kind: revisions.AssignA2A, ID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}.String()},
	} {
		if _, found, err := w.svc.Take(t.Context(), refused); found || !errors.Is(err, ErrNotAWorker) {
			t.Errorf("%s took a run: %v, %v", name, found, err)
		}
	}

	taken, found, err := w.svc.Take(t.Context(), c)
	if err != nil || !found || taken.Claimed.Row.ID != row.ID {
		t.Fatalf("take = %+v, %v, %v", taken, found, err)
	}
	if taken.Session.URL != "https://observebase.example/mcp" || !strings.HasPrefix(taken.Session.Token, "obt_") {
		t.Errorf("session = %+v", taken.Session)
	}
	access, found, err := w.svc.Authenticate(t.Context(), "bearer "+taken.Session.Token)
	if err != nil || !found || access.Request.ID != row.ID.String() || access.Request.RequestedBy.Name != "Ada" {
		t.Errorf("the run token authenticates as %+v, %v, %v", access.Request, found, err)
	}
	if _, found, err := w.svc.Take(t.Context(), c); found || err != nil {
		t.Errorf("a second take = %v, %v", found, err)
	}

	answer, err := w.svc.Report(t.Context(), c, ReportInput{RunID: row.ID.String(), Attempt: int(taken.Claimed.Row.Attempts), ClaimEpoch: int(taken.Claimed.Row.ClaimEpoch)})
	if err != nil || answer.Stop || answer.LeaseUntil == nil {
		t.Errorf("renewing the lease = %+v, %v", answer, err)
	}
	if strings.Contains(w.logs.String(), "agent_worker_touch_failed") {
		t.Errorf("renewing an A2A run's lease recorded a worker: %s", w.logs.String())
	}
	var workers int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM presence WHERE kind = 'worker'`).Scan(&workers); err != nil || workers != 0 {
		t.Errorf("%d agent workers after an A2A run's report, %v", workers, err)
	}
}

func TestARunTokenOfAnA2AAgentActsWithTheLowerOfItsRoleAndTheRequesters(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	for _, c := range []struct {
		name      string
		requester auth.Role
		agent     any
		want      auth.Role
	}{
		{"a viewer agent run by an Admin", auth.RoleAdmin, "viewer", auth.RoleViewer},
		{"an agent with no role run by an Admin", auth.RoleAdmin, nil, auth.RoleViewer},
		{"an editor agent run by an Admin", auth.RoleAdmin, "editor", auth.RoleEditor},
		{"an editor agent run by a viewer", auth.RoleViewer, "editor", auth.RoleViewer},
		{"an admin agent run by an editor", auth.RoleEditor, "admin", auth.RoleEditor},
	} {
		user := w.user(c.name)
		w.d.Exec(t, `UPDATE workspace_members SET role = $1 WHERE user_id = $2`, string(c.requester), user.ID)
		agent := w.a2aAgent(user, "active")
		w.d.Exec(t, `UPDATE agents SET role = $1, name = $2 WHERE id = $3`, c.agent, c.name, agent)
		row := w.ask(user, prompt("Why is checkout slow?"))
		w.d.Exec(t, `UPDATE runs SET agent_id = $1 WHERE id = $2`, agent, row.ID)
		taken, found, err := w.svc.Take(t.Context(), Claimer{Kind: revisions.AssignA2A, ID: agent.String()})
		if err != nil || !found {
			t.Fatalf("%s: take = %v, %v", c.name, found, err)
		}
		access, found, err := w.svc.Authenticate(t.Context(), "Bearer "+taken.Session.Token)
		if err != nil || !found {
			t.Fatalf("%s: authenticate = %v, %v", c.name, found, err)
		}
		if got := access.Request.RequestedBy; got.Role != c.want || got.ID != user.ID {
			t.Errorf("%s acts as %s %s, want %s", c.name, got.ID, got.Role, c.want)
		}
	}
}

func TestTheTimeARunWaitsForAnAnswerDoesNotCountTowardsItsTimeLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *Config) { c.Settings = fixedSettings{AgentRunTimeout: time.Hour} })
	ada := w.user("Ada")
	row := w.ask(ada, prompt("Why is checkout slow?"))
	me := w.svc.BuiltIn()
	w.offer(me)
	questions := []revisions.Question{{Label: "Region", Question: "Which region?", Options: []revisions.QuestionOption{
		{Label: "eu-west", Description: "Ireland", Recommended: true}, {Label: "us-east", Description: "Virginia"},
	}}}
	if err := w.runs.AskPerson(t.Context(), row.ID, 1, questions, nil); err != nil {
		t.Fatal(err)
	}
	w.d.Exec(t, `UPDATE runs SET created_at = now() - interval '3 days', started_at = now() - interval '3 days' WHERE id = $1`, row.ID)
	if _, err := w.runs.AnswerQuestions(t.Context(), row.ID, ada, []revisions.QuestionAnswer{{Choices: []string{"eu-west"}}}); err != nil {
		t.Fatal(err)
	}

	offer := w.offer(me)
	expires, err := time.Parse(time.RFC3339, offer.Session.ExpiresAt)
	if err != nil || offer.Run.ID != row.ID.String() || expires.Before(time.Now().Add(59*time.Minute)) {
		t.Errorf("run %s may go on until %s, %v; want the whole hour after the answer", offer.Run.ID, offer.Session.ExpiresAt, err)
	}
	in := ReportInput{RunID: row.ID.String(), Attempt: offer.Run.Attempt, ClaimEpoch: offer.Run.ClaimEpoch}
	if answer, err := w.svc.Report(t.Context(), me, in); err != nil || answer.State != "running" {
		t.Errorf("report after the wait = %+v, %v", answer, err)
	}
}
