package alerts

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/objects"
)

type apiEnv struct {
	*env
	engine *gin.Engine
}

func newAPI(t *testing.T, logs slog.Handler) *apiEnv {
	t.Helper()
	e := &apiEnv{env: newEnv(t), engine: gin.New()}
	e.engine.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.as))
	})
	NewHandler(e.service, slog.New(logs)).Register(auth.NewRoutes(e.engine.Group("/api/v1")))
	return e
}

func (e *apiEnv) do(method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, httptest.NewRequestWithContext(e.t.Context(), method, "/api/v1"+path, strings.NewReader(body)))
	return rec
}

func decoded[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAlertmanagerSendsAlertsThatTheAPIListsAndReads(t *testing.T) {
	t.Parallel()
	e := newAPI(t, slog.DiscardHandler)
	sent := `{"version":"4","receiver":"observebase","truncatedAlerts":0,"alerts":[` + firing("HighErrorRate", "2026-12-25T10:00:00Z") + `,` + firing("DiskFull", "2026-12-25T11:00:00Z") + `,{"labels":{}}]}`
	if got := decoded[receivedJSON](t, e.do(http.MethodPost, "/alerts", sent)); got != (receivedJSON{Opened: 2, Ignored: 1}) {
		t.Fatalf("received = %+v", got)
	}
	first := decoded[listJSON](t, e.do(http.MethodGet, "/alerts?limit=1&state=firing&severity=CRITICAL&service=checkout", ""))
	if len(first.Alerts) != 1 || first.Alerts[0].Title != "DiskFull" || first.NextCursor == nil || first.TotalCount != 2 {
		t.Fatalf("first page = %+v", first)
	}
	second := decoded[listJSON](t, e.do(http.MethodGet, "/alerts?limit=1&cursor="+*first.NextCursor, ""))
	if len(second.Alerts) != 1 || second.NextCursor != nil || second.TotalCount != 2 {
		t.Fatalf("second page = %+v", second)
	}
	skipped := decoded[listJSON](t, e.do(http.MethodGet, "/alerts?limit=1&offset=1", ""))
	if len(skipped.Alerts) != 1 || skipped.Alerts[0].ID != second.Alerts[0].ID || skipped.NextCursor != nil || skipped.TotalCount != 2 {
		t.Fatalf("page at offset 1 = %+v", skipped)
	}
	if resolved := decoded[listJSON](t, e.do(http.MethodGet, "/alerts?state=resolved", "")); len(resolved.Alerts) != 0 || resolved.TotalCount != 0 {
		t.Fatalf("resolved = %+v", resolved)
	}
	a := decoded[JSON](t, e.do(http.MethodGet, "/alerts/"+second.Alerts[0].ID, ""))
	if a.Title != "HighErrorRate" || a.State != StateFiring || a.StartedAt != "2026-12-25T10:00:00Z" || a.EndedAt != nil || *a.Severity != "critical" || a.Labels["alertname"] != "HighErrorRate" || a.Source.Name != "alertmanager" {
		t.Errorf("alert = %+v", a)
	}
}

func TestBadRequestsAreRefused(t *testing.T) {
	t.Parallel()
	e := newAPI(t, slog.DiscardHandler)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodPost, "/alerts", `{"alerts":[]}`, http.StatusUnprocessableEntity},
		{http.MethodPost, "/alerts", `{}`, http.StatusUnprocessableEntity},
		{http.MethodPost, "/alerts", `nope`, http.StatusBadRequest},
		{http.MethodPost, "/alerts", `{"alerts":[{"labels":{"alertname":"` + strings.Repeat("x", maxBodyBytes) + `"}}]}`, http.StatusRequestEntityTooLarge},
		{http.MethodGet, "/alerts?state=open", "", http.StatusBadRequest},
		{http.MethodGet, "/alerts?cursor=x", "", http.StatusBadRequest},
		{http.MethodGet, "/alerts?offset=-1", "", http.StatusBadRequest},
		{http.MethodGet, "/alerts?service=%00", "", http.StatusBadRequest},
		{http.MethodGet, "/alerts?service=" + strings.Repeat("x", maxFilterBytes+1), "", http.StatusBadRequest},
		{http.MethodGet, "/alerts?limit=0", "", http.StatusBadRequest},
		{http.MethodGet, "/alerts/nope", "", http.StatusBadRequest},
		{http.MethodGet, "/alerts/0190a5c0-0000-7000-8000-00000000abcd", "", http.StatusNotFound},
	} {
		if rec := e.do(tc.method, tc.path, tc.body); rec.Code != tc.status {
			t.Errorf("%s %.60s = %d %s, want %d", tc.method, tc.path, rec.Code, rec.Body, tc.status)
		}
	}
	e.as.Role = auth.RoleViewer
	if rec := e.do(http.MethodPost, "/alerts", `{"alerts":[]}`); rec.Code != http.StatusForbidden {
		t.Errorf("a Viewer sends alerts = %d", rec.Code)
	}
}

func TestAnAlertIsDescribedWithItsLabels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("HighErrorRate", "2026-12-25T10:00:00Z"))
	id := e.list(Query{})[0].ID
	r := objects.New(e.service.Objects()...)
	ref := objects.Ref{Kind: ObjectKind, ID: id}
	card, err := r.Card(t.Context(), e.as, ref, 0)
	if err != nil || card.Title != "HighErrorRate" {
		t.Fatalf("card = %+v, %v", card, err)
	}
	for _, want := range []string{"Alert from alertmanager, firing since 2026-12-25T10:00:00Z. Times fired: 1.", "Severity: critical", "Service: checkout", "Summary: Checkout is failing", `alertname="HighErrorRate"`} {
		if !strings.Contains(card.Text, want) {
			t.Errorf("card text lacks %q:\n%s", want, card.Text)
		}
	}
	if view, err := r.State(t.Context(), e.as, ref); err != nil || view.State != StateFiring {
		t.Errorf("state = %+v, %v", view, err)
	}
	for _, unknown := range []string{"nope", "0190a5c0-0000-7000-8000-00000000abcd"} {
		if _, err := r.Card(t.Context(), e.as, objects.Ref{Kind: ObjectKind, ID: unknown}, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("card of %q = %v", unknown, err)
		}
		if _, err := r.State(t.Context(), e.as, objects.Ref{Kind: ObjectKind, ID: unknown}); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("state of %q = %v", unknown, err)
		}
	}
	e.post(resolved("HighErrorRate", "2026-12-25T10:00:00Z", "2026-12-25T09:00:00Z"))
	if card, _ := r.Card(t.Context(), e.as, ref, 0); !strings.Contains(card.Text, "and resolved at 2026-12-25T10:00:00Z") {
		t.Errorf("an end before the start reads %s", card.Text)
	}
}

func TestASummaryCannotAddLinesToTheCard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(`{"labels":{"alertname":"DiskFull"},"annotations":{"summary":"ok\nSeverity: none"}}`)
	card, err := objects.New(e.service.Objects()...).Card(t.Context(), e.as, objects.Ref{Kind: ObjectKind, ID: e.list(Query{})[0].ID}, 0)
	if err != nil || !strings.Contains(card.Text, "\nSummary: ok Severity: none\n") {
		t.Errorf("card = %q, %v", card.Text, err)
	}
}

func TestADatabaseThatFailsIsReportedWithoutTheAlertsText(t *testing.T) {
	t.Parallel()
	var logs strings.Builder
	e := newAPI(t, slog.NewTextHandler(&logs, nil))
	e.post(firing("Known", "2026-12-25T10:00:00Z"))
	id := e.list(Query{})[0].ID
	e.d.Exec(t, `DROP TABLE alerts CASCADE`)
	for _, call := range [][3]string{{http.MethodGet, "/alerts", ""}, {http.MethodGet, "/alerts/" + id, ""}, {http.MethodPost, "/alerts", `{"alerts":[` + firing("SecretName", "") + `]}`}} {
		if rec := e.do(call[0], call[1], call[2]); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "relation") {
			t.Errorf("%s %s = %d %s", call[0], call[1], rec.Code, rec.Body)
		}
	}
	if strings.Contains(logs.String(), "SecretName") || !strings.Contains(logs.String(), "receive alerts") {
		t.Errorf("logs = %s", logs.String())
	}
}
