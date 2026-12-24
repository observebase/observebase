package dashboards

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/queryproxy"
)

const (
	benchFolders = 30
	benchPanels  = 40
)

func BenchmarkGetDashboard(b *testing.B) {
	d := dbtest.New(b)
	logger := slog.New(slog.DiscardHandler)
	up := &upstream{failing: map[string]bool{}}
	reg, err := datasource.NewRegistry(logger, datasource.Instance{UID: "prom", Datasource: fakeDS{"prometheus", up}})
	if err != nil {
		b.Fatal(err)
	}
	svc := New(d.DB, queryproxy.NewRunner(reg, logger), folders.NewAccess(d.DB), logger)
	editor := benchEditor(b, d)
	folder := benchFolderAmong(b, d, benchFolders)
	queries := make([]string, benchPanels)
	for i := range queries {
		queries[i] = fmt.Sprintf(`rate(http_requests_total{panel="%d"}[5m])`, i)
	}
	ctx := datasource.WithAccess(auth.WithPrincipal(b.Context(), editor), datasource.Access{By: editor})
	dash, _, err := svc.Create(ctx, editor, folder.ID, []byte(board("Checkout", queries...)), "")
	if err != nil {
		b.Fatal(err)
	}
	engine := gin.New()
	svc.Register(auth.NewRoutes(engine.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(ctx)
	})))
	target := "/api/v1/dashboards/" + dash.ID

	before := d.Statements()
	b.ReportAllocs()
	var size int
	for b.Loop() {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusOK {
			b.Fatalf("GET %s = %d %s", target, rec.Code, rec.Body)
		}
		size = rec.Body.Len()
	}
	d.ReportStatements(b, before)
	b.ReportMetric(float64(size), "resp-bytes/op")
}

func benchEditor(b *testing.B, d *dbtest.Database) auth.Principal {
	b.Helper()
	id := uuid.NewString()
	d.Exec(b, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1, 't', 'bench', 'bench@example.com', 'Bench')`, id)
	d.Exec(b, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'editor')`, id)
	return auth.Principal{Kind: auth.KindUser, ID: id, Name: "Bench", Role: auth.RoleEditor}
}

func benchFolderAmong(b *testing.B, d *dbtest.Database, n int) (last dbsqlc.Folder) {
	b.Helper()
	for i := range n {
		f, err := d.Queries().CreateFolder(b.Context(), dbsqlc.CreateFolderParams{Title: "Team " + strings.Repeat("x", i%5) + fmt.Sprint(i)})
		if err != nil {
			b.Fatal(err)
		}
		last = f
	}
	return last
}
