package actionrequests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/usertext"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.MainOnDemand(m))
}

type server struct {
	mu     sync.Mutex
	sent   []string
	wipes  bool
	answer inboundmcp.Called
	err    error
}

func (s *server) Tools(context.Context, inboundmcp.Target) ([]inboundmcp.Found, error) {
	return []inboundmcp.Found{{Name: "restart", Description: "Restart a service.", Destructive: &s.wipes}}, nil
}

func (s *server) Call(_ context.Context, _ inboundmcp.Target, name string, _ json.RawMessage, arguments map[string]any) (inboundmcp.Called, error) {
	raw, _ := json.Marshal(arguments)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, name+string(raw))
	return s.answer, s.err
}

type runs map[string]bool

func (r runs) MayReadRuns(_ context.Context, _ auth.Principal, ids []pgtype.UUID) (map[pgtype.UUID]bool, error) {
	readable := map[pgtype.UUID]bool{}
	for _, id := range ids {
		if id.String() == brokenRun {
			return nil, errBroken
		}
		readable[id] = r[id.String()]
	}
	return readable, nil
}

const (
	sharedRun = "0190a0b0-0000-7000-8000-000000000001"
	hiddenRun = "0190a0b0-0000-7000-8000-000000000002"
	brokenRun = "0190a0b0-0000-7000-8000-000000000003"
)

var errBroken = errors.New("broken")

type env struct {
	t       *testing.T
	d       *dbtest.Database
	server  *server
	sources *inboundmcp.Service
	svc     *Service
	logs    *logtest.Capture
	users   map[string]auth.Principal
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	e := &env{t: t, d: d, server: &server{answer: inboundmcp.Called{Text: "restarted"}}, logs: logs, users: map[string]auth.Principal{}}
	for name, role := range map[string]auth.Role{"Ada": auth.RoleAdmin, "Eve": auth.RoleEditor, "Ed": auth.RoleEditor, "Vic": auth.RoleViewer, "Val": auth.RoleViewer} {
		id := e.scalar(`INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('t', $1, lower($1) || '@example.com', $1) RETURNING id::text`, name)
		e.users[name] = auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role}
	}
	e.users["Bot"] = auth.Principal{Kind: auth.KindServiceAccount, ID: "0190a0b0-0000-7000-8000-0000000000b0", Name: "Bot", Role: auth.RoleAdmin}
	e.sources = inboundmcp.New(inboundmcp.Deps{DB: d.DB, Domains: allowlist.New(d.DB, allowlist.Lock{}, logger), Connector: e.server, Logger: logger})
	ada := e.users["Ada"]
	if _, err := e.sources.Create(e.as("Ada"), ada, inboundmcp.Input{UID: "ops", Name: "Ops", URL: "https://ops.example/mcp"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.sources.Discover(e.as("Ada"), ada, "ops"); err != nil {
		t.Fatal(err)
	}
	tools, err := e.sources.Tools(e.as("Ada"), "ops")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.sources.Approve(e.as("Ada"), ada, "ops", "restart", tools[0].Pinned.Hash); err != nil {
		t.Fatal(err)
	}
	e.svc = New(d.DB, e.sources, runs{sharedRun: true}, logger)
	return e
}

func (e *env) scalar(query string, args ...any) string {
	e.t.Helper()
	var v string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), query, args...).Scan(&v); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
	return v
}

func (e *env) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.d.SQLDB(e.t).ExecContext(e.t.Context(), query, args...); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
}

func (e *env) as(name string) context.Context {
	p := e.users[name]
	return datasource.WithAccess(auth.WithPrincipal(e.t.Context(), p), datasource.Access{By: p})
}

func (e *env) propose(name, arguments string) Request {
	e.t.Helper()
	r, err := e.svc.Propose(e.as(name), e.users[name], Proposal{Source: "ops", Tool: "restart", Arguments: json.RawMessage(arguments), Reason: "It leaks memory."})
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) approve(name string, r Request) (Request, error) {
	return e.svc.Approve(e.as(name), e.users[name], r.ID, r.Digest)
}

func (e *env) state(name string, r Request) State {
	e.t.Helper()
	got, err := e.svc.Get(e.as(name), e.users[name], r.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return got.State
}

func (e *env) events(r Request) string {
	e.t.Helper()
	return e.scalar(`SELECT COALESCE(string_agg(type || ' ' || actor_name || ' ' || (data - 'source' - 'tool')::text, E'\n' ORDER BY seq), '') FROM activity WHERE target_kind = 'action_request' AND target_id = $1::uuid`, r.ID.String())
}

func TestTheMachineOfAnActionRequestIsSound(t *testing.T) {
	t.Parallel()
	if err := Machine.Check(); err != nil {
		t.Error(err)
	}
}

func TestAnActionRunsOnceAfterAUserApprovesIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.propose("Vic", `{"service":"api"}`)
	if r.State != StateWaiting || len(e.server.sent) != 0 || r.Action.Arguments != "{\n  \"service\": \"api\"\n}" || r.ExpiresAt.Sub(r.CreatedAt).Round(OpenFor/60) != OpenFor {
		t.Fatalf("proposed = %+v, sent %v", r, e.server.sent)
	}
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range cap(results) {
		wg.Go(func() {
			got, err := e.approve("Eve", r)
			if err == nil && (got.State != StateSucceeded || got.Result != "restarted" || got.DecidedBy.Name != "Eve" || got.DecidedAt == nil || got.FinishedAt == nil) {
				err = fmt.Errorf("approved = %+v", got)
			}
			results <- err
		})
	}
	wg.Wait()
	close(results)
	ran := 0
	for err := range results {
		switch {
		case err == nil:
			ran++
		case !errors.Is(err, lifecycle.ErrInvalidTransition):
			t.Error(err)
		}
	}
	if ran != 1 || strings.Join(e.server.sent, " ") != `restart{"service":"api"}` {
		t.Errorf("%d approvals ran, sent %v", ran, e.server.sent)
	}
	if got, want := e.events(r), "action_request.opened Vic {}\naction_request.approved Eve {}\naction_request.succeeded Eve {}"; got != want {
		t.Errorf("events =\n%s\nwant\n%s", got, want)
	}
	if again := e.propose("Vic", `{"service":"api"}`); again.ID == r.ID {
		t.Error("a decided request was used again for a new proposal")
	}
}

func TestAnActionThatDoesNotSucceedKeepsWhatIsKnown(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, tc := range []struct {
		answer inboundmcp.Called
		err    error
		state  State
		result string
		reason string
	}{
		{inboundmcp.Called{Text: "no such service\x00", IsError: true}, nil, StateFailed, "no such service\uFFFD", "tool_error"},
		{inboundmcp.Called{}, &inboundmcp.Failure{Code: inboundmcp.FailureUnauthorized}, StateFailed, "", "unauthorized"},
		{inboundmcp.Called{}, &inboundmcp.Failure{Code: inboundmcp.FailureTimeout, Unanswered: true}, StateUnknown, "", "timeout"},
		{inboundmcp.Called{}, errBroken, StateUnknown, "", "unreachable"},
	} {
		e.server.answer, e.server.err = tc.answer, tc.err
		r := e.propose("Vic", `{}`)
		got, err := e.approve("Eve", r)
		if err != nil || got.State != tc.state || got.Result != tc.result || got.Failure != tc.reason {
			t.Errorf("%s = %+v %v", tc.reason, got, err)
		}
		if want := fmt.Sprintf("action_request.%s Eve {\"failure\": %q}", tc.state, tc.reason); !strings.HasSuffix(e.events(r), want) {
			t.Errorf("events =\n%s\nwant %s", e.events(r), want)
		}
		if _, err := e.approve("Eve", r); !errors.Is(err, lifecycle.ErrInvalidTransition) {
			t.Errorf("approved again = %v", err)
		}
	}
}

func TestOnlyTheActionThatWasShownRuns(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.propose("Vic", `{"service":"api"}`)
	other := r
	other.Digest = e.propose("Vic", `{"service":"db"}`).Digest
	if _, err := e.approve("Eve", other); !errors.Is(err, ErrChanged) {
		t.Errorf("another digest = %v", err)
	}
	e.exec(`UPDATE action_requests SET arguments = '{"service":"all"}' WHERE id = $1::uuid`, r.ID.String())
	if _, err := e.approve("Eve", r); !errors.Is(err, ErrChanged) {
		t.Errorf("changed arguments = %v", err)
	}
	stale := e.propose("Vic", `{"service":"web"}`)
	if _, err := e.sources.Revoke(e.as("Ada"), e.users["Ada"], "ops", "restart"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.approve("Eve", stale); !errors.Is(err, inboundmcp.ErrActionStale) || e.state("Eve", stale) != StateWaiting {
		t.Errorf("a revoked tool = %v", err)
	}
	if len(e.server.sent) != 0 {
		t.Errorf("sent %v", e.server.sent)
	}
}

func TestWhoMayDecideOnAnAction(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, tc := range []struct {
		requester, by   string
		approve, reject error
	}{
		{"Vic", "Vic", ErrForbidden, nil},
		{"Vic", "Val", ErrNotFound, ErrNotFound},
		{"Vic", "Eve", nil, nil},
		{"Vic", "Ada", nil, nil},
		{"Vic", "Bot", ErrForbidden, ErrForbidden},
		{"Eve", "Eve", nil, nil},
		{"Bot", "Bot", ErrForbidden, ErrForbidden},
		{"Bot", "Ed", nil, nil},
	} {
		r := e.propose(tc.requester, `{}`)
		if _, err := e.approve(tc.by, r); !errors.Is(err, tc.approve) {
			t.Errorf("%s approves for %s = %v, want %v", tc.by, tc.requester, err, tc.approve)
		}
		r = e.propose(tc.requester, `{}`)
		got, err := e.svc.Reject(e.as(tc.by), e.users[tc.by], r.ID, r.Digest)
		if !errors.Is(err, tc.reject) || err == nil && got.State != StateRejected {
			t.Errorf("%s rejects for %s = %+v %v, want %v", tc.by, tc.requester, got, err, tc.reject)
		}
	}
}

func TestAnActionIsSeenOnlyWithItsSourceAndItsRun(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	seenBy := func(r Request) string {
		t.Helper()
		var names []string
		for _, name := range []string{"Ada", "Eve", "Val", "Vic"} {
			_, err := e.svc.Get(e.as(name), e.users[name], r.ID)
			if err == nil {
				names = append(names, name)
			} else if !errors.Is(err, ErrNotFound) {
				t.Fatal(err)
			}
		}
		return strings.Join(names, " ")
	}
	r := e.propose("Vic", `{}`)
	for run, want := range map[string]string{sharedRun: "Ada Eve Vic", hiddenRun: "Ada Vic"} {
		e.exec(`UPDATE action_requests SET run_id = $1::uuid`, run)
		if got := seenBy(r); got != want {
			t.Errorf("a request of run %s is seen by %q, want %q", run, got, want)
		}
	}
	e.exec(`UPDATE action_requests SET run_id = $1::uuid`, brokenRun)
	if _, err := e.svc.Get(e.as("Eve"), e.users["Eve"], r.ID); !errors.Is(err, errBroken) {
		t.Errorf("a failed check = %v", err)
	}
	e.exec(`UPDATE action_requests SET run_id = NULL`)
	e.exec(`UPDATE datasources SET audience = 'admins' WHERE uid = 'ops'`)
	if got := seenBy(r); got != "Ada" {
		t.Errorf("after the source was kept to Admins, seen by %q", got)
	}
	tracked, restricted := datasource.NotingRestrictedReads(e.as("Ada"))
	if _, err := e.svc.Get(tracked, e.users["Ada"], r.ID); err != nil || !restricted() {
		t.Errorf("reading a request of a source now kept to Admins counts as a restricted read: %v %v", restricted(), err)
	}
	e.exec(`UPDATE action_requests SET source_audience = 'admins'`)
	e.exec(`UPDATE datasources SET audience = 'everyone' WHERE uid = 'ops'`)
	if got := seenBy(r); got != "Ada" {
		t.Errorf("a request from when the source was kept to Admins is seen by %q", got)
	}
	if _, err := e.svc.Get(e.as("Ada"), e.users["Ada"], pgtype.UUID{Valid: true}); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown id = %v", err)
	}
	if _, err := e.svc.Get(t.Context(), e.users["Ada"], r.ID); !errors.Is(err, datasource.ErrNoAccess) {
		t.Errorf("without access = %v", err)
	}
}

func TestARequestIsReadUnderTheStricterAudienceOfItsSource(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		then, now string
		want      bool
	}{{"everyone", "everyone", false}, {"everyone", "admins", true}, {"admins", "everyone", true}} {
		e := newEnv(t)
		r, err := e.svc.ProposeAction(e.as("Ada"), e.users["Ada"], tools.ActionProposal{Source: "ops", Tool: "restart", Arguments: json.RawMessage(`{}`), Reason: "It leaks memory."})
		if err != nil {
			t.Fatal(err)
		}
		e.exec(`UPDATE action_requests SET source_audience = $1`, tc.then)
		e.exec(`UPDATE datasources SET audience = $1 WHERE uid = 'ops'`, tc.now)
		ctx, restricted := datasource.NotingRestrictedReads(e.as("Ada"))
		if _, err := e.svc.ActionRequest(ctx, e.users["Ada"], r.ID); err != nil {
			t.Fatal(err)
		}
		if got := restricted(); got != tc.want {
			t.Errorf("proposed for %s, now for %s: restricted = %v", tc.then, tc.now, got)
		}
	}
}

func TestAProposalIsCheckedAndAskedForOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first := e.propose("Vic", `{"n":0}`)
	if again := e.propose("Vic", ` { "n": 0 } `); again.ID != first.ID {
		t.Error("the same action waits twice")
	}
	if other := e.propose("Val", `{"n":0}`); other.ID == first.ID {
		t.Error("two requesters share one request")
	}
	for n := 1; n < MaxWaiting; n++ {
		e.propose("Vic", fmt.Sprintf(`{"n":%d}`, n))
	}
	vic := e.users["Vic"]
	if _, err := e.svc.Propose(e.as("Vic"), vic, Proposal{Source: "ops", Tool: "restart", Arguments: json.RawMessage(`{"n":99}`), Reason: "x"}); !errors.Is(err, ErrTooMany) {
		t.Errorf("one too many = %v", err)
	}
	_, err := e.svc.Propose(e.as("Vic"), vic, Proposal{Source: "ops", Tool: "restart", Reason: "restart\u202e"})
	if reason, _ := usertext.ReasonOf(err); reason != usertext.ReasonBidi {
		t.Errorf("a reason that reads backwards = %v", err)
	}
	if _, err := e.svc.Propose(e.as("Vic"), vic, Proposal{Source: "ops", Tool: "stop", Reason: "x"}); err == nil {
		t.Error("an unknown tool was proposed")
	}
	if _, err := e.svc.Propose(e.as("Vic"), auth.Principal{Kind: auth.KindUser}, Proposal{Source: "ops", Tool: "restart", Reason: "x"}); err == nil {
		t.Error("a requester without an id proposed an action")
	}
}

func TestTheSweepEndsWhatNobodyDecidedOrFinished(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	late, open := e.propose("Vic", `{"n":1}`), e.propose("Vic", `{"n":2}`)
	lost, running := e.propose("Vic", `{"n":3}`), e.propose("Vic", `{"n":4}`)
	e.exec(`UPDATE action_requests SET expires_at = now() - interval '1 second' WHERE id = $1::uuid`, late.ID.String())
	for r, ago := range map[*Request]string{&lost: "6 minutes", &running: "1 minute"} {
		e.exec(`UPDATE action_requests SET state = 'running', decided_by_id = $2::uuid, decided_by_name = 'Eve', decided_at = now() - $3::interval WHERE id = $1::uuid`, r.ID.String(), e.users["Eve"].ID, ago)
	}
	if e.state("Vic", late) != StateExpired {
		t.Error("a request past its time still waits")
	}
	if _, err := e.approve("Eve", late); !errors.Is(err, lifecycle.ErrInvalidTransition) {
		t.Errorf("approved after its time = %v", err)
	}
	for range 2 {
		if err := e.svc.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for r, want := range map[*Request]State{&late: StateExpired, &open: StateWaiting, &lost: StateUnknown, &running: StateRunning} {
		if got := e.state("Vic", *r); got != want {
			t.Errorf("state = %s, want %s", got, want)
		}
	}
	if got := e.events(late); got != "action_request.opened Vic {}\naction_request.expired Vic {}" {
		t.Errorf("events of the expired request =\n%s", got)
	}
	if got := e.events(lost); got != "action_request.opened Vic {}\naction_request.unknown Vic {\"failure\": \"server_stopped\"}" {
		t.Errorf("events of the lost request =\n%s", got)
	}
}

func TestOldRequestsAreDeletedOnceTheyHaveEnded(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var old []Request
	for n := range 3 {
		old = append(old, e.propose("Vic", fmt.Sprintf(`{"n":%d}`, n)))
	}
	recent, open := e.propose("Vic", `{"n":3}`), e.propose("Vic", `{"n":4}`)
	e.exec(`UPDATE action_requests SET state = 'expired' WHERE id <> $1::uuid`, open.ID.String())
	e.exec(`UPDATE action_requests SET created_at = now() - interval '91 days' WHERE id <> $1::uuid`, recent.ID.String())
	if err := e.svc.prune(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	for _, r := range old {
		if _, err := e.svc.Get(t.Context(), e.users["Vic"], r.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("an old request = %v", err)
		}
	}
	for r, want := range map[*Request]State{&recent: StateExpired, &open: StateWaiting} {
		if got := e.state("Vic", *r); got != want {
			t.Errorf("state = %s, want %s", got, want)
		}
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if err := e.svc.Prune(gone); !errors.Is(err, context.Canceled) {
		t.Errorf("a stopped prune = %v", err)
	}
}

func TestAResultThatCannotBeStoredIsLogged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.propose("Vic", `{}`)
	e.exec(`ALTER TABLE action_requests ADD CONSTRAINT no_success CHECK (state <> 'succeeded')`)
	if _, err := e.approve("Eve", r); err == nil || e.state("Eve", r) != StateRunning {
		t.Errorf("approved = %v", err)
	}
	if !strings.Contains(e.logs.String(), "action_result_not_stored") {
		t.Errorf("logs = %s", e.logs.String())
	}
}

func TestTheAuditRecordOfAnActionHoldsItsArgumentsAndDigest(t *testing.T) {
	e := newEnv(t)
	r := e.propose("Vic", `{"service":"api"}`)
	events := e.d.AuditEvents(t, "action_request.open")
	if len(events) != 1 || events[0].Data["digest"] != r.Digest || fmt.Sprint(events[0].Data["arguments"]) != "map[service:api]" || events[0].Data["tool"] != "restart" {
		t.Errorf("events = %+v", events)
	}
}

func TestARequestKeepsThatItsToolIsDestructive(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	mild := e.propose("Vic", `{"n":1}`)
	e.server.wipes = true
	ada := e.users["Ada"]
	if _, err := e.sources.Discover(e.as("Ada"), ada, "ops"); err != nil {
		t.Fatal(err)
	}
	found, err := e.sources.Tools(e.as("Ada"), "ops")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.sources.Approve(e.as("Ada"), ada, "ops", "restart", found[0].Seen.Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Approve(e.as("Eve"), e.users["Eve"], mild.ID, mild.Digest); err == nil || len(e.server.sent) != 0 {
		t.Errorf("a request from before the tool became destructive ran: %v, sent %v", err, e.server.sent)
	}
	for _, id := range []Request{mild, e.propose("Vic", `{"n":1}`)} {
		got, err := e.svc.Get(e.as("Ada"), ada, id.ID)
		if err != nil || got.Action.Destructive != (id.ID != mild.ID) {
			t.Errorf("request %s: destructive = %v, %v", id.ID, got.Action.Destructive, err)
		}
	}
}

func TestAnActionThatSucceedsChecksTheAlertsOfItsRunAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	alert := func(title, service, state string) string {
		return e.scalar(`INSERT INTO alerts (workspace_id, source_kind, source_id, source_name, fingerprint, title, service, state, labels, annotations, started_at, ended_at)
			SELECT id, 'service_account', gen_random_uuid(), 'Alertmanager', $1, $1, $2, $3, '{}', '{}', now(), CASE $3 WHEN 'resolved' THEN now() END FROM workspaces LIMIT 1 RETURNING id::text`, title, service, state)
	}
	named := alert("Named", "", "firing")
	alert("Of the service", "Checkout", "firing")
	alert("Of the service, resolved", "checkout", "resolved")
	alert("Of another service", "search", "firing")
	ada := e.users["Ada"]
	run := e.d.RunOfAgent(t, ada.ID, pgtype.UUID{})
	e.exec(`UPDATE runs SET input = jsonb_build_object('prompt', 'why', 'context', jsonb_build_array(jsonb_build_object('kind', 'alert', 'id', $2::text), jsonb_build_object('kind', 'service', 'id', 'checkout'))) WHERE id = $1::uuid`, run.String(), named)
	planned := func() string {
		return e.scalar(`SELECT COALESCE(string_agg(title, ', ' ORDER BY title), '') FROM alerts WHERE recovery = 'pending' AND recovery_at > now() + interval '9 minutes'`)
	}
	approve := func(ofRun bool) {
		t.Helper()
		r := e.propose("Vic", `{}`)
		if ofRun {
			e.exec(`UPDATE action_requests SET run_id = $1::uuid WHERE id = $2::uuid`, run.String(), r.ID.String())
		}
		e.svc.runs = runs{run.String(): true}
		if _, err := e.approve("Ada", r); err != nil {
			t.Fatal(err)
		}
	}
	approve(false)
	e.server.answer = inboundmcp.Called{Text: "no such service", IsError: true}
	approve(true)
	if got := planned(); got != "" {
		t.Errorf("an action without a run and one that failed planned checks of %q", got)
	}
	e.server.answer = inboundmcp.Called{Text: "restarted"}
	approve(true)
	if got := planned(); got != "Named, Of the service" {
		t.Errorf("planned checks of %q", got)
	}
	e.exec(`ALTER TABLE alerts RENAME TO away`)
	approve(true)
	if !strings.Contains(e.logs.String(), "action_check_not_planned") {
		t.Errorf("logs = %s", e.logs.String())
	}
}
