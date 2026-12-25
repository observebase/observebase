package alertrules

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
)

func TestAlertRulesAreManagedOverTheAPI(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	e, engine := newEnv(t), gin.New()
	engine.Use(func(c *gin.Context) { c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.as)) })
	NewHandler(e.rules, slog.New(slog.DiscardHandler)).Register(auth.NewRoutes(engine.Group("")))
	do := func(method, path, body string, want int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, "/alert-rules"+path, strings.NewReader(body)))
		if rec.Code != want {
			t.Errorf("%s %s = %d %s, want %d", method, path, rec.Code, rec.Body, want)
		}
		return rec.Body.String()
	}

	const source = `"source":{"datasource_uid":"prom","signal":"error_rate"}`
	var made ruleJSON
	raw := do(http.MethodPost, "", `{"name":"Errors","kind":"service_signal",`+source+`,"comparison":"above","threshold":5}`, http.StatusCreated)
	if err := json.Unmarshal([]byte(raw), &made); err != nil {
		t.Fatal(err)
	}
	if made.IntervalSeconds != 60 || made.Severity != nil || made.Series == nil || made.CreatedBy.Name != "deployer" {
		t.Errorf("new rule = %s", raw)
	}
	e.check(0, map[string]float64{"checkout": 7})
	for _, body := range []string{do(http.MethodGet, "", "", http.StatusOK), do(http.MethodGet, "/"+made.ID, "", http.StatusOK)} {
		if !strings.Contains(body, `"status":"firing"`) || !strings.Contains(body, `"labels":{"service":"checkout"},"state":"firing"`) {
			t.Errorf("rule = %s", body)
		}
	}
	if raw := do(http.MethodPatch, "/"+made.ID, `{"threshold":9,"state":"paused"}`, http.StatusOK); !strings.Contains(raw, `"threshold":9`) || !strings.Contains(raw, `"status":"ok"`) {
		t.Errorf("changed rule = %s", raw)
	}
	do(http.MethodPatch, "/"+made.ID, `{}`, http.StatusBadRequest)
	do(http.MethodPatch, "/"+made.ID, `{"kind":"service_signal"}`, http.StatusBadRequest)
	do(http.MethodPatch, "/"+made.ID, `{"comparison":"equal"}`, http.StatusUnprocessableEntity)
	do(http.MethodPost, "", `{"name":"Errors","kind":"service_signal","source":{"datasource_uid":"gone","signal":"error_rate"},"comparison":"above","threshold":5}`, http.StatusInternalServerError)
	for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		do(method, "/nope", `{"threshold":1}`, http.StatusBadRequest)
	}
	do(http.MethodDelete, "/"+made.ID, "", http.StatusNoContent)
	for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		do(method, "/"+made.ID, `{"threshold":1}`, http.StatusNotFound)
	}
}
