package provision_test

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/provision"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/egresstest"
	"github.com/observebase/observebase/internal/workspace"
)

func conn(url string) config.HTTPConnection { return config.HTTPConnection{URL: url} }

func TestBuildOpensEveryKindAndKeepsItsIdentity(t *testing.T) {
	t.Parallel()
	const url = "http://upstream.example:9090"
	search := &config.SearchDatasource{HTTPConnection: conn(url), Index: "logs-*"}
	spans := &config.SearchDatasource{HTTPConnection: conn(url), Index: "jaeger-span-*", Spans: config.SpansJaeger}
	sources := []config.Datasource{
		{UID: "prom", Name: "Metrics", GrafanaUIDs: []string{"g1"}, Audience: datasource.AudienceAdmins, Prometheus: &config.PrometheusDatasource{URL: url}},
		{UID: "ch", ClickHouse: &config.ClickHouseDatasource{Addr: "clickhouse.example:9000", Username: "reader"}},
		{UID: "loki", Loki: &config.LokiDatasource{HTTPConnection: conn(url), TenantID: "t"}},
		{UID: "tempo", Tempo: &config.TempoDatasource{HTTPConnection: conn(url)}},
		{UID: "jaeger", Jaeger: &config.JaegerDatasource{HTTPConnection: conn(url)}},
		{UID: "es", Elasticsearch: search},
		{UID: "os", OpenSearch: search},
		{UID: "spans", Elasticsearch: spans},
	}
	registry, err := provision.Build(nil, sources, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	ctx := datasource.WithAccess(t.Context(), datasource.Access{System: true})
	want := map[string]string{"prom": "prometheus", "ch": "clickhouse", "loki": "loki", "tempo": "tempo", "jaeger": "jaeger", "es": "elasticsearch", "os": "opensearch", "spans": "elasticsearch"}
	for uid, typ := range want {
		in, err := registry.For(ctx, uid)
		if err != nil {
			t.Fatalf("%s: %v", uid, err)
		}
		if in.Datasource.Type() != typ {
			t.Errorf("%s is %s, want %s", uid, in.Datasource.Type(), typ)
		}
	}
	prom, _ := registry.For(ctx, "prom")
	if prom.Name != "Metrics" || !reflect.DeepEqual(prom.GrafanaUIDs, []string{"g1"}) || prom.Audience != datasource.AudienceAdmins {
		t.Fatalf("got %+v", prom)
	}
	if _, ok := mustFor(t, registry, "spans").Datasource.(datasource.SpanIndexSource); !ok {
		t.Error("a Jaeger span index did not open as a span index")
	}
	if _, ok := mustFor(t, registry, "es").Datasource.(datasource.SpanIndexSource); ok {
		t.Error("a log index opened as a span index")
	}
}

func mustFor(t *testing.T, r *datasource.Registry, uid string) datasource.Instance {
	t.Helper()
	in, err := r.For(datasource.WithAccess(t.Context(), datasource.Access{System: true}), uid)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestABuildFailureNamesTheDatasourceAndKeepsOnlyServerText(t *testing.T) {
	t.Parallel()
	ok := config.Datasource{UID: "ok", Prometheus: &config.PrometheusDatasource{URL: "http://p.example"}}
	cases := []struct {
		name    string
		src     config.Datasource
		message string
	}{
		{"no block", config.Datasource{UID: "empty"}, ""},
		{"clickhouse", config.Datasource{UID: "ch", ClickHouse: &config.ClickHouseDatasource{Addr: "c:9000"}}, "clickhouse username is required"},
		{"prometheus", config.Datasource{UID: "p", Prometheus: &config.PrometheusDatasource{URL: "http://p.example", ScrapeInterval: -1}}, "prometheus: scrape interval must not be negative"},
		{"elasticsearch", config.Datasource{UID: "es", Elasticsearch: &config.SearchDatasource{HTTPConnection: conn("http://e.example")}}, "elasticsearch: index is required"},
		{"opensearch", config.Datasource{UID: "os", OpenSearch: &config.SearchDatasource{HTTPConnection: conn("http://e.example")}}, "opensearch: index is required"},
	}
	for _, tc := range cases {
		_, err := provision.Build(nil, []config.Datasource{ok, tc.src}, nil)
		var buildErr *provision.BuildError
		if !errors.As(err, &buildErr) || buildErr.UID != tc.src.UID || buildErr.Message != tc.message || !errors.Is(errors.Unwrap(err), buildErr.Err) {
			t.Errorf("%s: got %#v", tc.name, err)
			continue
		}
		if want := `datasource "` + tc.src.UID + `": ` + buildErr.Err.Error(); err.Error() != want {
			t.Errorf("%s: got %q, want %q", tc.name, err, want)
		}
	}
	for _, src := range []config.Datasource{
		{UID: "l", Loki: &config.LokiDatasource{HTTPConnection: conn("::")}},
		{UID: "t", Tempo: &config.TempoDatasource{HTTPConnection: conn("::")}},
		{UID: "j", Jaeger: &config.JaegerDatasource{HTTPConnection: conn("::")}},
	} {
		if _, err := provision.Open(src, nil); err == nil {
			t.Errorf("%s opened with a bad URL", src.UID)
		}
	}
}

func TestADuplicateUIDFailsTheRegistry(t *testing.T) {
	t.Parallel()
	p := &config.PrometheusDatasource{URL: "http://p.example"}
	_, err := provision.Build(nil, []config.Datasource{{UID: "a", Prometheus: p}, {UID: "a", Prometheus: p}}, nil)
	if err == nil || err.Error() != `duplicate datasource uid "a"` {
		t.Fatalf("got %v", err)
	}
}

func TestSecretHeadersAreSentAlongsidePlainOnes(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var got http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = r.Header.Clone()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"scalar","result":[0,"1"]}}`))
	}))
	t.Cleanup(upstream.Close)
	ds, err := provision.Open(config.Datasource{UID: "p", Prometheus: &config.PrometheusDatasource{
		URL:           upstream.URL,
		Headers:       map[string]string{"X-Plain": "a"},
		SecretHeaders: map[string]datasource.Secret{"X-Secret": datasource.NewSecret("s")},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ds.Close() })
	if err := ds.CheckHealth(t.Context()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got.Get("X-Plain") != "a" || got.Get("X-Secret") != "s" {
		t.Fatalf("got %v", got)
	}
}

func TestWorkspaceFilesLandInOneWorkspaceAndABadOneStopsTheRest(t *testing.T) {
	t.Parallel()
	registry, err := provision.Build(nil, []config.Datasource{{UID: "everywhere", Prometheus: &config.PrometheusDatasource{URL: "http://upstream.example:9090"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	in := func(id string) context.Context {
		return datasource.WithAccess(workspace.With(t.Context(), workspace.Workspace{ID: uuid.MustParse(id)}), datasource.Access{System: true})
	}
	acme, globex := in("00000000-0000-0000-0000-0000000000a1"), in("00000000-0000-0000-0000-0000000000b2")
	sources := []config.Datasource{
		{UID: "acme-loki", Audience: datasource.AudienceAdmins, Loki: &config.LokiDatasource{HTTPConnection: conn("http://loki.example:3100")}},
		{UID: "acme-prom", Prometheus: &config.PrometheusDatasource{URL: "http://upstream.example:9090"}},
	}
	if err := provision.AddWorkspaceFiles(acme, registry, sources, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := registry.Describe(acme, "acme-loki"); err != nil || got.Source != datasource.SourceFile || got.Audience != datasource.AudienceAdmins {
		t.Errorf("acme reads %+v, %v", got, err)
	}
	if _, err := registry.Describe(globex, "acme-loki"); !errors.Is(err, datasource.ErrNotVisible) {
		t.Errorf("globex saw acme's datasource: %v", err)
	}
	if err := provision.AddWorkspaceFiles(globex, registry, []config.Datasource{{UID: "everywhere", Prometheus: &config.PrometheusDatasource{URL: "http://upstream.example:9090"}}}, nil); err == nil {
		t.Error("a workspace file took a uid the server owns")
	}
	var built *provision.BuildError
	if err := provision.AddWorkspaceFiles(globex, registry, []config.Datasource{{UID: "empty"}}, nil); !errors.As(err, &built) || built.UID != "empty" {
		t.Errorf("a datasource that cannot open = %v", err)
	}
}

func connectionsDuringAHealthCheck(t *testing.T, host string, open func(addr string) config.Datasource) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	peers := make(chan string, 64)
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			peers <- c.RemoteAddr().String()
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	ds, err := provision.Open(open(net.JoinHostPort(host, port)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ds.CheckHealth(t.Context()); err == nil {
		t.Errorf("a listener that answers nothing is healthy at %s", host)
	}
	last, err := net.Dial("tcp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = last.Close() }()
	seen := 0
	for peer := range peers {
		if peer == last.LocalAddr().String() {
			break
		}
		seen++
	}
	return seen
}

func proxyTargetsDuringAHealthCheck(t *testing.T, src config.Datasource) []string {
	t.Helper()
	proxy := egresstest.ServeProxy(t, "", func(string) int { return http.StatusForbidden })
	ds, err := provision.Open(src, egress.NewDialer(proxy.Parse(t, "", ""), egress.PrivateTargets{}, slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ds.Close() }()
	err = ds.CheckHealth(t.Context())
	if throughProxy := len(proxy.Targets()) > 0; err == nil || errors.Is(err, datasource.ErrProxy) != throughProxy {
		t.Errorf("proxy asked for %v, health check got %v", proxy.Targets(), err)
	}
	return proxy.Targets()
}

func kindsSetIn(src config.Datasource) []string {
	var set []string
	for field, value := range reflect.ValueOf(src).Fields() {
		if value.Kind() == reflect.Pointer && !value.IsNil() {
			set = append(set, field.Name)
		}
	}
	return set
}

func everyKind() []string {
	var kinds []string
	for field := range reflect.TypeFor[config.Datasource]().Fields() {
		if field.Type.Kind() == reflect.Pointer {
			kinds = append(kinds, field.Name)
		}
	}
	return kinds
}

func TestNoDatasourceKindConnectsToAMetadataAddress(t *testing.T) {
	t.Parallel()
	search := func(addr string) *config.SearchDatasource {
		return &config.SearchDatasource{HTTPConnection: conn("http://" + addr), Index: "logs-*"}
	}
	kinds := map[string]func(addr string) config.Datasource{
		"prometheus": func(addr string) config.Datasource {
			return config.Datasource{Prometheus: &config.PrometheusDatasource{URL: "http://" + addr}}
		},
		"clickhouse": func(addr string) config.Datasource {
			return config.Datasource{ClickHouse: &config.ClickHouseDatasource{Addr: addr, Username: "reader"}}
		},
		"loki": func(addr string) config.Datasource {
			return config.Datasource{Loki: &config.LokiDatasource{HTTPConnection: conn("http://" + addr)}}
		},
		"tempo": func(addr string) config.Datasource {
			return config.Datasource{Tempo: &config.TempoDatasource{HTTPConnection: conn("http://" + addr)}}
		},
		"jaeger": func(addr string) config.Datasource {
			return config.Datasource{Jaeger: &config.JaegerDatasource{HTTPConnection: conn("http://" + addr)}}
		},
		"elasticsearch": func(addr string) config.Datasource { return config.Datasource{Elasticsearch: search(addr)} },
		"opensearch":    func(addr string) config.Datasource { return config.Datasource{OpenSearch: search(addr)} },
	}
	var covered []string
	for _, open := range kinds {
		covered = append(covered, kindsSetIn(open("127.0.0.1:1"))...)
	}
	for _, kind := range everyKind() {
		if !slices.Contains(covered, kind) {
			t.Errorf("no case here dials a %s datasource", kind)
		}
	}
	for kind, open := range kinds {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			if n := connectionsDuringAHealthCheck(t, "127.0.0.1", open); n == 0 {
				t.Error("a loopback datasource was never dialed")
			}
			if n := connectionsDuringAHealthCheck(t, "0.0.0.0", open); n != 0 {
				t.Errorf("the unspecified address, refused like a metadata address, was dialed %d times", n)
			}
			for host, want := range map[string]bool{"169.254.169.254": false, "[fd00:ec2::254]": false, "[64:ff9b::a9fe:a9fe]": false, "203.0.113.10": true} {
				if targets := proxyTargetsDuringAHealthCheck(t, open(host+":8123")); slices.Contains(targets, "CONNECT "+host+":8123") != want {
					t.Errorf("for %s the proxy was asked for %v", host, targets)
				}
			}
		})
	}
}
