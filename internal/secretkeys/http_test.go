package secretkeys

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

type httpEnv struct {
	t      *testing.T
	d      *dbtest.Database
	ring   *Keyring
	logs   *logtest.Capture
	rec    *audit.Recorder
	router *gin.Engine
	caller auth.Principal
}

func newHTTPEnv(t *testing.T) *httpEnv {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	e := &httpEnv{t: t, d: d, ring: newRing(d.DB, installKey), logs: logs}
	e.rec = audit.New(audit.Config{DB: d.DB})
	audit.Install(e.rec)
	t.Cleanup(func() { audit.Install(nil) })
	mw, err := e.rec.Middleware()
	if err != nil {
		t.Fatal(err)
	}
	e.caller = e.user("Root", auth.RoleAdmin)
	e.router = gin.New()
	e.router.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.caller))
	}, mw)
	NewHandler(e.ring, logger).Register(auth.NewRoutes(e.router.Group("/api/v1")))
	return e
}

func (e *httpEnv) user(name string, role auth.Role) auth.Principal {
	e.t.Helper()
	var id string
	err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', $1, md5($1) || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id FROM u`, name, string(role)).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role}
}

func (e *httpEnv) rotate() *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequestWithContext(e.t.Context(), http.MethodPost, "/api/v1/workspace/secret-key/rotate", strings.NewReader(""))
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func (e *httpEnv) flushAudit() {
	e.t.Helper()
	stopped, stop := context.WithCancel(context.Background())
	stop()
	e.rec.Run(stopped)
}

func (e *httpEnv) text(query string) string {
	e.t.Helper()
	var out string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), query).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestOnlyAnAdminRotatesAndANoKeyServerRefuses(t *testing.T) {
	e := newHTTPEnv(t)
	e.caller = e.user("Ed", auth.RoleEditor)
	if w := e.rotate(); w.Code != http.StatusForbidden {
		t.Errorf("an Editor got %d", w.Code)
	}
	if active, retired := keyRows(t, e.d, uuid.MustParse(workspace.DefaultID)); active+retired != 0 {
		t.Errorf("a refused call made a key")
	}
	e.caller = e.user("Root2", auth.RoleAdmin)
	e.ring = newRing(e.d.DB, nil)
	logger, _ := logtest.New()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.caller))
	})
	NewHandler(e.ring, logger).Register(auth.NewRoutes(router.Group("/api/v1")))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/workspace/secret-key/rotate", strings.NewReader(""))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"secret_key_missing"`) {
		t.Errorf("without a key: %d %s", w.Code, w.Body)
	}
}
