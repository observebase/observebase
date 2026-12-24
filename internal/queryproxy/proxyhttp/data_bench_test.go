package proxyhttp

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	guuid "github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/queryproxy"
)

const (
	benchFolders = 30
	benchPanels  = 40
	benchPoints  = 120
)

var benchSeries = []int{10, 50, 200}

func benchFrames(count int) func(datasource.Query, datasource.TimeRange) ([]datasource.Frame, error) {
	return func(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
		frames := make([]datasource.Frame, count)
		values := make([]any, benchPoints)
		for i := range values {
			values[i] = float64(i) * 1.25
		}
		for i := range frames {
			frames[i] = series(map[string]string{"pod": fmt.Sprintf("checkout-%d", i), "q": q.Text}, r.From, values...)
		}
		return frames, nil
	}
}

func benchBoard() []byte {
	panels := make([]string, benchPanels)
	for i := range panels {
		panels[i] = fmt.Sprintf(`{"id":"p%d","type":"timeseries","title":"Panel %d","gridPos":{"x":%d,"y":%d,"w":6,"h":4},"datasource":"prom","queries":[{"ref":"A","query":"rate(http_requests_total{panel=\"%d\"}[5m])"}]}`, i, i, i%4*6, i/4*4, i)
	}
	return []byte(`{"specVersion":"0","title":"Checkout","time":{"from":"now-1h","to":"now"},"panels":[` + strings.Join(panels, ",") + `]}`)
}

func BenchmarkCachedPanelData(b *testing.B) {
	d := dbtest.New(b)
	logger := slog.New(slog.DiscardHandler)
	prom := &fakeDS{typ: "prometheus", frames: benchFrames(queryproxy.MaxPanelSeries)}
	reg, err := datasource.NewRegistry(logger, datasource.Instance{UID: "prom", Datasource: prom})
	if err != nil {
		b.Fatal(err)
	}
	runner := queryproxy.NewRunner(reg, logger, queryproxy.WithSlots(queryproxy.NewSlots(nil, nil)))
	access := folders.NewAccess(d.DB)
	dash := dashboards.New(d.DB, runner, access, logger)
	editor := benchEditor(b, d)
	folder := benchFolderAmong(b, d, benchFolders)
	ctx := datasource.WithAccess(auth.WithPrincipal(b.Context(), editor), datasource.Access{By: editor})
	created, _, err := dash.Create(ctx, editor, folder.ID, benchBoard(), "")
	if err != nil {
		b.Fatal(err)
	}
	engine := gin.New()
	NewHandler(runner, dash, dash, access, reg, logger).Register(auth.NewRoutes(engine.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(ctx)
	})))
	target := "/api/v1/dashboards/" + created.ID + "/versions/1/panels/p7/data?from=2024-03-01T00:00:00Z&to=2024-03-01T01:00:00Z&max_data_points=120"
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusOK {
			b.Fatalf("GET %s = %d %s", target, rec.Code, rec.Body)
		}
		return rec
	}
	get()

	before := d.Statements()
	b.ReportAllocs()
	var last *httptest.ResponseRecorder
	for b.Loop() {
		last = get()
	}
	d.ReportStatements(b, before)
	b.ReportMetric(float64(last.Body.Len()), "resp-bytes/op")
	var body struct {
		Meta struct {
			Cached bool `json:"cached"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(last.Body.Bytes(), &body); err != nil || !body.Meta.Cached {
		b.Fatalf("the last read was not served from the cache: %v", err)
	}
}

type countingWriter struct {
	gin.ResponseWriter
	header  http.Header
	written int
}

func (w *countingWriter) Header() http.Header               { return w.header }
func (w *countingWriter) WriteHeader(int)                   {}
func (w *countingWriter) WriteHeaderNow()                   {}
func (w *countingWriter) Status() int                       { return http.StatusOK }
func (w *countingWriter) Written() bool                     { return w.written > 0 }
func (w *countingWriter) Size() int                         { return w.written }
func (w *countingWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *countingWriter) Write(p []byte) (int, error) {
	w.written += len(p)
	return len(p), nil
}

func BenchmarkWriteCachedPanelData(b *testing.B) {
	for _, n := range benchSeries {
		b.Run(fmt.Sprintf("series=%d", n), func(b *testing.B) {
			from := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
			rng := datasource.TimeRange{From: from, To: from.Add(time.Hour)}
			frames, err := benchFrames(n)(datasource.Query{Text: "rate(http_requests_total[5m])"}, rng)
			if err != nil {
				b.Fatal(err)
			}
			raw, err := queryproxy.MarshalFrames([]queryproxy.QueryResult{{Ref: "A", Kind: queryproxy.KindRange, Step: 30 * time.Second, Frames: frames}})
			if err != nil {
				b.Fatal(err)
			}
			entry := dataEntry{frames: raw, queries: []queryMeta{{Ref: "A", Kind: queryproxy.KindRange, StepMS: 30000}}, kind: queryproxy.KindRange, from: rng.From, to: rng.To, step: 30 * time.Second}
			w := &countingWriter{header: http.Header{}}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Writer = w

			b.ReportAllocs()
			for b.Loop() {
				w.written = 0
				writeData(c, entry, true, from, "")
			}
			b.ReportMetric(float64(w.written), "resp-bytes/op")
			b.SetBytes(int64(w.written))
		})
	}
}

func benchEditor(b *testing.B, d *dbtest.Database) auth.Principal {
	b.Helper()
	id := guuid.NewString()
	d.Exec(b, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1, 't', 'bench', 'bench@example.com', 'Bench')`, id)
	d.Exec(b, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'editor')`, id)
	return auth.Principal{Kind: auth.KindUser, ID: id, Name: "Bench", Role: auth.RoleEditor}
}

func benchFolderAmong(b *testing.B, d *dbtest.Database, n int) (last dbsqlc.Folder) {
	b.Helper()
	for i := range n {
		f, err := d.Queries().CreateFolder(b.Context(), dbsqlc.CreateFolderParams{Title: fmt.Sprintf("Team %d", i)})
		if err != nil {
			b.Fatal(err)
		}
		last = f
	}
	return last
}
