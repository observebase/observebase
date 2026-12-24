package extensiontest

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/app"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/audit/trail/trailtest"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/secretkeys"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspaces"
	"github.com/observebase/observebase/pkg/extension"
)

const (
	startTimeout = 2 * time.Minute
	issuer       = "http://127.0.0.1:1"
)

type (
	Database = dbtest.Database
	Tables   = dbtest.Tables
	Logs     = logtest.Capture

	AuditEvent = trailtest.Event
)

var (
	Main           = dbtest.Main
	NewDatabase    = dbtest.New
	NewLogger      = logtest.New
	SeedEveryTable = dbtest.SeedEveryTable
	AddWorkspace   = dbtest.AddWorkspace

	IsolationProblems = dbtest.IsolationProblems
	InsertAuditEvents = trailtest.Insert
)

func NewDatabaseWith(t testing.TB, sets ...extension.MigrationSet) *Database {
	t.Helper()
	d := NewDatabase(t)
	OpenMigrated(t, d.URL(), sets...)
	return d
}

func OpenMigrated(t testing.TB, databaseURL string, sets ...extension.MigrationSet) *extension.DB {
	t.Helper()
	database, err := db.Open(t.Context(), db.Config{URL: databaseURL, MigrationSets: sets}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if _, err := database.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return database
}

func Superuser(id, name string) extension.Principal {
	return extension.Principal{Kind: auth.KindUser, ID: id, Name: name, InstallSuperuser: true, ManagesInstall: true}
}

func AuditTrail(d *Database, retention time.Duration) extension.AuditTrail {
	return trail.NewCommitted(d.DB, retention)
}

func Workspaces(t testing.TB, d *Database, logger *slog.Logger) *workspaces.Service {
	t.Helper()
	service, err := auth.New(auth.Config{PublicURL: &url.URL{Scheme: "http", Host: "observebase.test"}, IssuerURL: issuer, Multi: true}, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	service.RecordChanges(d.DB, activity.AuthChanges{})
	return workspaces.New(d.DB, service, secretkeys.New(d.DB, sealed.Key(strings.Repeat("ab", 32)), logger), workspaces.NewSets(), logger)
}

func Serve(caller extension.Principal, registrars ...extension.Registrar) http.Handler {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := router.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), caller))
	})
	for _, r := range registrars {
		r.Register(auth.NewRoutes(api))
	}
	return router
}

type Server struct {
	URL string
	DB  *Database
}

func Run(t *testing.T, set extension.Set) Server {
	t.Helper()
	d := dbtest.New(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	for name, value := range map[string]string{
		"OBSERVEBASE_DATABASE_URL":               d.URL(),
		"OBSERVEBASE_PUBLIC_URL":                 "http://" + addr,
		"OBSERVEBASE_HTTP_ADDR":                  addr,
		"OBSERVEBASE_SECRET_KEY":                 strings.Repeat("ab", 32),
		"OBSERVEBASE_BUILTIN_AGENT":              "off",
		"OBSERVEBASE_LOG_LEVEL":                  "error",
		"OBSERVEBASE_METRICS":                    "false",
		"OBSERVEBASE_API_CONTRACT_CHECK":         "true",
		"OBSERVEBASE_OIDC_ISSUER_URL":            issuer,
		"OBSERVEBASE_OIDC_CLIENT_ID":             "observebase",
		"OBSERVEBASE_OIDC_CLIENT_SECRET":         "client-secret-value",
		"OBSERVEBASE_ADMIN_EMAILS":               "first-admin@example.com",
		"OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS": "*",
	} {
		t.Setenv(name, value)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx, set) }()
	s := Server{URL: "http://" + addr, DB: d}
	deadline := time.After(startTimeout)
	for !s.ready(t) {
		select {
		case err := <-done:
			stop()
			t.Fatalf("the server stopped before it was ready: %v", err)
		case <-deadline:
			stop()
			t.Fatal("the server was not ready in time")
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Errorf("the server stopped with %v", err)
		}
	})
	return s
}

func (s Server) ready(t *testing.T) bool {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+"/readyz", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (s Server) SignIn(t *testing.T, name string, superuser bool) string {
	t.Helper()
	token, hash, err := opaquetoken.New("")
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	s.DB.Exec(t, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, name, install_admin_source) VALUES ($1, $2, $3, $3 || '@example.com', $3, CASE WHEN $4 THEN 'manual' END)`, id, issuer, name, superuser)
	s.DB.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'admin')`, workspace.Default().ID, id)
	s.DB.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, hash, id)
	return token
}

func (s Server) SignInFromCLI(t *testing.T, name string, access extension.Class) string {
	t.Helper()
	token, hash, err := opaquetoken.New(opaquetoken.CLITokenPrefix)
	if err != nil {
		t.Fatal(err)
	}
	s.DB.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at, kind, cli_access) SELECT $1, id, now() + interval '1 hour', 'cli', $3 FROM users WHERE oidc_subject = $2`, hash, name, string(access))
	return token
}

type Answer struct {
	Status int
	Body   []byte
}

func (s Server) Send(t *testing.T, session, method, path, body string) Answer {
	t.Helper()
	return s.send(t, http.Header{"Cookie": {"observebase_session=" + session}, "Sec-Fetch-Site": {"same-origin"}}, method, path, body)
}

func (s Server) SendFromCLI(t *testing.T, token, method, path, body string) Answer {
	t.Helper()
	return s.send(t, http.Header{"Authorization": {"Bearer " + token}}, method, path, body)
}

func (s Server) send(t *testing.T, header http.Header, method, path, body string) Answer {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, s.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = header
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return Answer{Status: resp.StatusCode, Body: content}
}
