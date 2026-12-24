package actions_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actions"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/pkg/spec"
)

const dashID = "0190a5c0-0000-7000-8000-000000000001"

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	m.Run()
}

type specs struct {
	latest int
	err    error
	board  *spec.Dashboard
}

func (s *specs) LatestVersion(context.Context, pgtype.UUID) (int, error) { return s.latest, s.err }

func (s *specs) VersionSpec(context.Context, pgtype.UUID, int) (*spec.Dashboard, error) {
	return s.board, nil
}

type sender struct {
	mu     sync.Mutex
	sent   []egress.SendRequest
	status int
	err    error
	hold   chan struct{}
	held   chan struct{}
}

func (s *sender) Send(ctx context.Context, req egress.SendRequest) (egress.SendResult, error) {
	s.mu.Lock()
	s.sent = append(s.sent, req)
	s.mu.Unlock()
	if s.hold != nil {
		s.held <- struct{}{}
		<-s.hold
	}
	return egress.SendResult{Status: s.status}, s.err
}

func (s *sender) requests() []egress.SendRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]egress.SendRequest(nil), s.sent...)
}

func board() *spec.Dashboard {
	act := func(title, url string) spec.Action {
		return spec.Action{Title: title, Method: "POST", URL: url, Body: `{"who":"${__user.email}","job":"${job}","x":"${__value.raw}","in":"${reason}"}`,
			Variables: []spec.ActionVariable{{Key: "reason", Name: "Reason"}}}
	}
	return &spec.Dashboard{
		Title:     "Ops",
		Variables: []spec.Variable{{Name: "job", Type: spec.VariableType("custom")}},
		Panels: []spec.Panel{
			{ID: "ts", Type: spec.Timeseries, FieldProps: spec.FieldProps{Actions: []spec.Action{act("Restart", "https://ops.example.com/restart?job=${job}")}},
				Overrides: []spec.Override{{FieldProps: spec.FieldProps{Actions: []spec.Action{act("Page", "https://pager.example.com/page")}}}}},
			{ID: "cv", Type: spec.Canvas, Display: &spec.Display{Elements: []spec.CanvasElement{{ID: "btn", Actions: []spec.Action{act("Scale", "https://ops.example.com/scale")}}}}},
			{ID: "bad", Type: spec.Timeseries, FieldProps: spec.FieldProps{Actions: []spec.Action{{Title: "Bad", URL: "ftp://${__value.raw}"}}}},
		},
	}
}

type env struct {
	engine *gin.Engine
	specs  *specs
	sender *sender
	logs   *logtest.Capture
}

func newEnv(t *testing.T) *env {
	t.Helper()
	logger, logs := logtest.New()
	e := &env{engine: gin.New(), specs: &specs{latest: 3, board: board()}, sender: &sender{status: http.StatusOK}, logs: logs}
	e.engine.Use(func(c *gin.Context) {
		p := auth.Principal{Kind: auth.KindUser, ID: "u1", Email: "ada@example.com", Name: "Ada", Role: auth.RoleEditor}
		if c.GetHeader("X-Key") != "" {
			p.Kind = auth.KindServiceAccount
		}
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
	})
	requireEdit := func(c *gin.Context) {
		if c.GetHeader("X-Hidden") != "" {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "dashboard not found", "code": "not_found"})
		}
	}
	actions.NewHandler(e.specs, e.sender, requireEdit, logger).Register(auth.NewRoutes(e.engine.Group("/api/v1")))
	return e
}

func (e *env) post(t *testing.T, body string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	return e.postTo(t, dashID, body, headers...)
}

func (e *env) postTo(t *testing.T, id, body string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/dashboards/"+id+"/actions", strings.NewReader(body))
	for _, h := range headers {
		req.Header.Set(h, "1")
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func run(extra string) string {
	base := `"version":3,"panel":"ts","action":0,"from":"2024-03-01T00:00:00Z","to":"2024-03-01T01:00:00Z"`
	if extra != "" {
		base += "," + extra
	}
	return "{" + base + "}"
}

func wantBody(t *testing.T, rec *httptest.ResponseRecorder, status int, want string) {
	t.Helper()
	var got, exp any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	if err := json.Unmarshal([]byte(want), &exp); err != nil {
		t.Fatal(err)
	}
	if rec.Code != status || fmt.Sprint(got) != fmt.Sprint(exp) {
		t.Errorf("got %d %s, want %d %s", rec.Code, rec.Body, status, want)
	}
}

func TestAnActionRunsTheSavedRequestWithTheCallersValues(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rec := e.post(t, run(`"variables":{"job":["api"]},"value":{"raw":"42","text":"42 ms"},"inputs":{"reason":"deploy"},"fields":{"host":"a"}`))
	wantBody(t, rec, http.StatusOK, `{"status":200,"ok":true}`)
	sent := e.sender.requests()
	if len(sent) != 1 {
		t.Fatalf("sent %d requests", len(sent))
	}
	got := sent[0]
	if got.Method != "POST" || got.URL != "https://ops.example.com/restart?job=api" || string(got.Body) != `{"who":"ada@example.com","job":"api","x":"42","in":"deploy"}` {
		t.Errorf("sent %s %s %s", got.Method, got.URL, got.Body)
	}
	record := e.logs.Find(t, "action run")
	if record["outcome"] != "ok" || record["host"] != "ops.example.com" || record["panel"] != "ts" || record["dashboard_id"] != dashID || record["status"] != float64(200) {
		t.Errorf("log = %v", record)
	}
	e.logs.AssertAbsent(t, "restart?job", "deploy", "ada@example.com", "42 ms")
}

func TestOverrideAndCanvasActionsAreFoundByIndexAndElement(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wantBody(t, e.post(t, run(`"override":0,"variables":{"job":["api"]},"inputs":{"reason":"r"}`)), http.StatusOK, `{"status":200,"ok":true}`)
	wantBody(t, e.post(t, strings.Replace(run(`"element":"btn","variables":{"job":["api"]},"inputs":{"reason":"r"}`), `"ts"`, `"cv"`, 1)), http.StatusOK, `{"status":200,"ok":true}`)
	sent := e.sender.requests()
	if len(sent) != 2 || sent[0].URL != "https://pager.example.com/page" || sent[1].URL != "https://ops.example.com/scale" {
		t.Errorf("sent = %+v", sent)
	}
	record := e.logs.Records(t)
	if record[0]["override"] != float64(0) || record[2]["element"] != "btn" {
		t.Errorf("logs = %v", record)
	}
}

func TestAMissingActionAnswersNotFound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	want := `{"error":"The action no longer exists in this dashboard.","code":"action_not_found"}`
	for _, body := range []string{
		run(`"element":"nope"`),
		strings.Replace(run(`"element":"nope"`), `"ts"`, `"cv"`, 1),
		run(`"override":4`),
		strings.Replace(run(""), `"action":0`, `"action":7`, 1),
		strings.Replace(run(""), `"ts"`, `"gone"`, 1),
	} {
		wantBody(t, e.post(t, body), http.StatusNotFound, want)
	}
	if len(e.sender.requests()) != 0 {
		t.Error("a missing action sent a request")
	}
}

func TestARequestOfTheWrongShapeIsRefusedBeforeAnythingIsRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	long := strings.Repeat("x", 1001)
	many := func(n int, f func(i int) string) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = f(i)
		}
		return strings.Join(parts, ",")
	}
	cases := []struct{ body, message string }{
		{strings.Replace(run(""), `"version":3`, `"version":0`, 1), "version must be a saved version number"},
		{strings.Replace(run(""), `"panel":"ts"`, `"panel":""`, 1), "panel and element must be ids of at most 64 bytes"},
		{run(`"element":"` + strings.Repeat("e", 65) + `"`), "panel and element must be ids of at most 64 bytes"},
		{run(`"element":"btn","override":0`), "element and override cannot be used together"},
		{run(`"override":-1`), "override must be the index of an override, starting at 0"},
		{strings.Replace(run(""), `"action":0,`, "", 1), "action must be the index of an action, starting at 0"},
		{strings.Replace(run(""), `,"to":"2024-03-01T01:00:00Z"`, "", 1), "from and to are required"},
		{run(`"fields":{` + many(51, func(i int) string { return fmt.Sprintf(`"f%d":"v"`, i) }) + `}`), "fields holds at most 50 entries"},
		{run(`"variables":{"job":["` + long + `"]}`), "each variable takes at most 100 values of at most 1000 bytes"},
		{run(`"variables":{"job":[` + many(101, func(int) string { return `"v"` }) + `]}`), "each variable takes at most 100 values of at most 1000 bytes"},
		{run(`"fields":{"f":"` + long + `"}`), "field names and values are at most 1000 bytes"},
		{run(`"inputs":{` + many(11, func(i int) string { return fmt.Sprintf(`"i%d":"v"`, i) }) + `}`), "inputs holds at most 10 entries"},
		{run(`"inputs":{"reason":"` + long + `"}`), "input keys are at most 64 bytes and values at most 1000 bytes"},
		{run(`"value":{"raw":"` + long + `"}`), "value.raw and value.text are at most 1000 bytes"},
		{run(`"inputs":{"other":"x"}`), "inputs may only name the action's variables"},
		{run(`"variables":{"region":["eu"]}`), "variables may only name variables the dashboard declares"},
		{run(`"surprise":1`), ""},
	}
	for _, c := range cases {
		rec := e.post(t, c.body)
		var got struct{ Error, Code string }
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		if rec.Code != http.StatusBadRequest || got.Code != "invalid_request" || (c.message != "" && got.Error != c.message) {
			t.Errorf("%s: %d %s, want %q", c.body, rec.Code, rec.Body, c.message)
		}
	}
	wantBody(t, e.postTo(t, "nope", run("")), http.StatusBadRequest, `{"error":"id must be a UUID","code":"invalid_request"}`)
	if len(e.sender.requests()) != 0 {
		t.Error("a refused request sent one")
	}
}

func TestAStaleVersionAnswersConflict(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.specs.latest = 4
	wantBody(t, e.post(t, run("")), http.StatusConflict, `{"error":"The dashboard changed; reload it before running this action.","code":"stale_version"}`)
}

func TestAnUnknownDashboardAndAReadFailureAnswerByCode(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.specs.err = fmt.Errorf("load: %w", dashboards.ErrNotFound)
	wantBody(t, e.post(t, run("")), http.StatusNotFound, `{"error":"dashboard not found","code":"not_found"}`)
	e.specs.err = errors.New("secret database failure")
	wantBody(t, e.post(t, run("")), http.StatusInternalServerError, `{"error":"internal error","code":"internal"}`)
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "load action"), "internal", "secret database failure")
}

func TestOnlyAUserWhoCanEditTheDashboardRunsAnAction(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wantBody(t, e.post(t, run(""), "X-Key"), http.StatusForbidden, `{"error":"service accounts cannot use this endpoint","code":"forbidden"}`)
	wantBody(t, e.post(t, run(""), "X-Hidden"), http.StatusNotFound, `{"error":"dashboard not found","code":"not_found"}`)
	if len(e.sender.requests()) != 0 {
		t.Error("a refused caller sent a request")
	}
}

func TestAnActionThatCannotBeBuiltIsInvalid(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	body := strings.Replace(run(`"value":{"raw":"x"}`), `"ts"`, `"bad"`, 1)
	wantBody(t, e.post(t, body), http.StatusBadRequest, `{"error":"The action could not be built from the current values.","code":"action_invalid"}`)
}

func TestSendFailuresAnswerByKindAndAreLoggedWithoutTheURL(t *testing.T) {
	t.Parallel()
	hostErr := func(err error) error { return &egress.HostError{Host: "inner.example.com", Err: err} }
	cases := []struct {
		err     error
		status  int
		want    string
		outcome string
	}{
		{hostErr(egress.ErrNotAllowed), 403, `{"error":"inner.example.com is not on the outbound allowlist.","code":"outbound_domain_not_allowed","host":"inner.example.com"}`, "refused"},
		{egress.ErrInvalidURL, 400, `{"error":"The action could not be built from the current values.","code":"action_invalid"}`, "refused"},
		{egress.ErrTooLarge, 400, `{"error":"The action's body is larger than 64 KiB.","code":"action_invalid"}`, "refused"},
		{hostErr(egress.ErrBlockedAddress), 502, `{"error":"inner.example.com points to a private or reserved address.","code":"action_failed","host":"inner.example.com"}`, "refused"},
		{egress.ErrUnavailable, 502, `{"error":"The request to ops.example.com failed.","code":"action_failed","host":"ops.example.com"}`, "failed"},
		{context.DeadlineExceeded, 502, `{"error":"The request to ops.example.com failed.","code":"action_failed","host":"ops.example.com"}`, "failed"},
		{errors.New("secret transport failure"), 500, `{"error":"internal error","code":"internal"}`, "failed"},
	}
	for _, c := range cases {
		e := newEnv(t)
		e.sender.err = c.err
		wantBody(t, e.post(t, run(`"variables":{"job":["api"]},"inputs":{"reason":"r"}`)), c.status, c.want)
		if got := e.logs.Find(t, "action run")["outcome"]; got != c.outcome {
			t.Errorf("%v: outcome %v, want %s", c.err, got, c.outcome)
		}
		e.logs.AssertAbsent(t, "restart?job", "secret transport failure")
	}
}

func TestARemoteErrorIsAnsweredAsItsStatus(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.sender.status = http.StatusServiceUnavailable
	wantBody(t, e.post(t, run(`"variables":{"job":["api"]},"inputs":{"reason":"r"}`)), http.StatusOK, `{"status":503,"ok":false}`)
	if got := e.logs.Find(t, "action run")["outcome"]; got != "remote_error" {
		t.Errorf("outcome = %v", got)
	}
	record := e.logs.Find(t, "record action run audit event")
	if record["error_code"] != "audit_record_failed" {
		t.Errorf("audit failure = %v", record)
	}
}

func TestAUserRunsAtMostTwoActionsAtOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.sender.hold, e.sender.held = make(chan struct{}), make(chan struct{}, 2)
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for range 2 {
		wg.Go(func() { results <- e.post(t, run(`"variables":{"job":["api"]},"inputs":{"reason":"r"}`)).Code })
	}
	<-e.sender.held
	<-e.sender.held
	wantBody(t, e.post(t, run(`"variables":{"job":["api"]},"inputs":{"reason":"r"}`)), http.StatusTooManyRequests, `{"error":"Too many actions are running; wait for one to finish.","code":"too_many_actions"}`)
	close(e.sender.hold)
	wg.Wait()
	close(results)
	for code := range results {
		if code != http.StatusOK {
			t.Errorf("held run answered %d", code)
		}
	}
	e.sender.hold = nil
	wantBody(t, e.post(t, run(`"variables":{"job":["api"]},"inputs":{"reason":"r"}`)), http.StatusOK, `{"status":200,"ok":true}`)
}

func TestARunWhoseClientLeftAnswersNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.sender.err = context.Canceled
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/dashboards/"+dashID+"/actions", bytes.NewReader([]byte(run(`"variables":{"job":["api"]},"inputs":{"reason":"r"}`))))
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	if body, _ := io.ReadAll(rec.Body); rec.Code != 499 || len(body) != 0 {
		t.Errorf("got %d %q", rec.Code, body)
	}
}
