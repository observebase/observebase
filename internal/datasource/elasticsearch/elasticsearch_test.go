package elasticsearch_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
)

func TestNewRefusesAnUnsafeOrIncompleteConfiguration(t *testing.T) {
	t.Parallel()
	pw := datasource.NewSecret("pw-XQZ")
	for name, tc := range map[string]struct {
		opts elasticsearch.Options
		want string
	}{
		"flavor":           {elasticsearch.Options{Flavor: "solr", URL: "http://es:9200", Index: "logs"}, "search datasource: flavor must be elasticsearch or opensearch"},
		"bad url":          {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es:9200/%zz", Index: "logs"}, "elasticsearch: invalid url"},
		"scheme":           {elasticsearch.Options{Flavor: elasticsearch.OpenSearch, URL: "ftp://es", Index: "logs"}, "opensearch: url scheme must be http or https"},
		"host":             {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://", Index: "logs"}, "elasticsearch: url requires a host"},
		"user info":        {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://reader@es", Index: "logs"}, "elasticsearch: url must not contain user info"},
		"query":            {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es/?a=1", Index: "logs"}, "elasticsearch: url must not contain a query or fragment"},
		"fragment":         {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es/#", Index: "logs"}, "elasticsearch: url must not contain a query or fragment"},
		"no index":         {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es"}, "elasticsearch: index is required"},
		"spaced index":     {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "logs *"}, "elasticsearch: index must not contain whitespace"},
		"language":         {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "logs", QueryLanguage: "sql"}, "elasticsearch: query language must be kql or lucene"},
		"negative bytes":   {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "logs", MaxResponseBytes: -1}, "elasticsearch: max response bytes must not be negative"},
		"huge bytes":       {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "logs", MaxResponseBytes: 2 << 30}, "elasticsearch: max response bytes must not exceed 1073741824"},
		"limits":           {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "logs", Limits: datasource.Limits{MaxRows: -1}}, "elasticsearch: "},
		"password alone":   {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "logs", BasicAuthPassword: pw}, "elasticsearch: basic auth password requires a user"},
		"two credentials":  {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "logs", BasicAuthUser: "u", BasicAuthPassword: pw, APIKey: pw}, "elasticsearch: basic auth, bearer token and api key are mutually exclusive"},
		"bad header":       {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "logs", Headers: map[string]string{"X Bad": "XQZ"}}, "elasticsearch: invalid header"},
		"header value":     {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "logs", Headers: map[string]string{"X-Ok": "XQZ\n"}}, "elasticsearch: invalid header"},
		"authorization":    {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "logs", Headers: map[string]string{"authorization": "XQZ"}}, "elasticsearch: the Authorization header is set through basic auth, bearer token or api key"},
		"reserved header":  {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "logs", Headers: map[string]string{"content-type": "text/plain"}}, "elasticsearch: the Content-Type header is managed by the datasource"},
		"spans format":     {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "spans", Spans: "zipkin"}, "elasticsearch: "},
		"spans time field": {elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: "http://es", Index: "spans", Spans: "jaeger", TimeField: "@timestamp"}, "elasticsearch: "},
	} {
		_, err := elasticsearch.New(tc.opts)
		var cfg *datasource.ConfigError
		if !errors.As(err, &cfg) && name != "limits" {
			t.Errorf("%s: err = %v, want a config error", name, err)
			continue
		}
		if err == nil || !strings.HasPrefix(err.Error(), tc.want) || strings.Contains(err.Error(), "XQZ") {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

func TestNewFillsTheDefaults(t *testing.T) {
	t.Parallel()
	d, err := elasticsearch.New(elasticsearch.Options{Flavor: elasticsearch.OpenSearch, URL: "https://os.example:9200/base/", Index: "logs-*"})
	if err != nil {
		t.Fatal(err)
	}
	pattern, field := d.Index()
	if d.Type() != "opensearch" || pattern != "logs-*" || field != elasticsearch.DefaultTimeField {
		t.Errorf("type %s index %s field %s", d.Type(), pattern, field)
	}
	if got := d.QueryLanguage(); got != "kql" {
		t.Errorf("query language = %q", got)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCredentialsAreSentOnlyInTheirHeader(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		mutate func(*elasticsearch.Options)
		want   string
	}{
		"basic": {func(o *elasticsearch.Options) {
			o.BasicAuthUser, o.BasicAuthPassword = "reader", datasource.NewSecret("pw-XQZ")
		}, "Basic " + base64.StdEncoding.EncodeToString([]byte("reader:pw-XQZ"))},
		"bearer": {func(o *elasticsearch.Options) { o.BearerToken = datasource.NewSecret("tok-XQZ") }, "Bearer tok-XQZ"},
		"apikey": {func(o *elasticsearch.Options) { o.APIKey = datasource.NewSecret("key-XQZ") }, "ApiKey key-XQZ"},
		"none":   {func(*elasticsearch.Options) {}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			f.root = `{"error":{"type":"security_exception","reason":"bad XQZ"}}`
			d := open(t, f, tc.mutate, func(o *elasticsearch.Options) { o.Headers = map[string]string{"X-Tenant": "shop"} })
			if err := d.CheckHealth(t.Context()); !unreadable(err) {
				t.Fatalf("health = %v", err)
			}
			got := f.recorded()[0].Header
			if got.Get("Authorization") != tc.want || got.Get("X-Tenant") != "shop" || got.Get("Accept") != "application/json" {
				t.Errorf("headers = %v", got)
			}
		})
	}
}

func TestAnUpstreamRefusalNeverEchoesTheCredential(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"type": "security_exception", "reason": "unable to authenticate with " + r.Header.Get("Authorization")}})
	}))
	t.Cleanup(srv.Close)
	d, err := elasticsearch.New(elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: srv.URL, Index: "logs", BearerToken: datasource.NewSecret("tok-XQZ")})
	if err != nil {
		t.Fatal(err)
	}
	err = d.CheckHealth(t.Context())
	if !errors.Is(err, datasource.ErrAuthFailed) || err.Error() != "datasource unavailable: authentication failed (HTTP 401)" {
		t.Errorf("err = %v", err)
	}
	_, err = d.QueryRange(t.Context(), datasource.Query{Text: "*"}, r1, time.Minute)
	if err == nil || strings.Contains(err.Error(), "XQZ") {
		t.Errorf("query err = %v", err)
	}
}

func TestHealthChecksTheServerTheIndexAndTheTimeField(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		flavor    elasticsearch.Flavor
		root      string
		resolve   string
		timeField string
		want      error
		text      string
	}{
		"elasticsearch 8":   {elasticsearch.Elasticsearch, esRoot, "", "", nil, ""},
		"elasticsearch 9":   {elasticsearch.Elasticsearch, `{"version":{"number":"9.1.0"}}`, "", "", nil, ""},
		"opensearch 3":      {elasticsearch.OpenSearch, `{"version":{"number":"3.2.0","distribution":"opensearch"}}`, "", "", nil, ""},
		"opensearch 2":      {elasticsearch.OpenSearch, `{"version":{"number":"2.19.1","distribution":"opensearch"}}`, "", "", nil, ""},
		"is opensearch":     {elasticsearch.Elasticsearch, `{"version":{"number":"2.19.1","distribution":"opensearch"}}`, "", "", datasource.ErrIsOpenSearch, "invalid query: the server is OpenSearch"},
		"is elasticsearch":  {elasticsearch.OpenSearch, esRoot, "", "", datasource.ErrIsElasticsearch, "invalid query: the server is Elasticsearch"},
		"elasticsearch 7":   {elasticsearch.Elasticsearch, `{"version":{"number":"7.17.0"}}`, "", "", datasource.ErrUnsupportedVersion, "invalid query: elasticsearch 7.17.0 is not supported"},
		"opensearch 1":      {elasticsearch.OpenSearch, `{"version":{"number":"1.3.0","distribution":"opensearch"}}`, "", "", datasource.ErrUnsupportedVersion, "invalid query: opensearch 1.3.0 is not supported"},
		"odd version":       {elasticsearch.Elasticsearch, `{"version":{"number":"x"}}`, "", "", datasource.ErrUnsupportedVersion, ""},
		"no version":        {elasticsearch.Elasticsearch, `{"tagline":"You Know, for Search"}`, "", "", errUnreadable, ""},
		"no index":          {elasticsearch.Elasticsearch, esRoot, `{"indices":[]}`, "", datasource.ErrNoIndex, "invalid query: the index pattern matches no index"},
		"unreadable index":  {elasticsearch.Elasticsearch, esRoot, `[`, "", errUnreadable, ""},
		"missing timefield": {elasticsearch.Elasticsearch, esRoot, "", "ts", datasource.ErrNoTimeField, "invalid query: time field ts is missing or is not a date"},
		"text timefield":    {elasticsearch.Elasticsearch, esRoot, "", "message", datasource.ErrNoTimeField, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			f.root = tc.root
			if tc.resolve != "" {
				f.resolve = tc.resolve
			}
			d := open(t, f, func(o *elasticsearch.Options) { o.Flavor, o.TimeField = tc.flavor, tc.timeField })
			err := d.CheckHealth(t.Context())
			if tc.want == nil {
				if err != nil {
					t.Fatalf("health = %v", err)
				}
				return
			}
			if !isKind(err, tc.want) || (tc.text != "" && err.Error() != tc.text) {
				t.Errorf("health = %v, want %v %q", err, tc.want, tc.text)
			}
		})
	}
}

func TestRolesAreFoundInTheMappingOrNamed(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	roles, err := d.Roles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := elasticsearch.FieldRoles{Time: "@timestamp", Message: "message", Level: "log.level", Service: "service.name", TraceID: "trace.id", SpanID: "span.id"}
	if roles != want {
		t.Errorf("roles = %+v", roles)
	}
	m, err := d.Mapping(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if m.Window != 500 || !m.IsDate("@timestamp") || !m.IsDate("event.ingested") || m.IsDate("message") || m.Fields["message"].Keyword != "message.keyword" || !m.Fields["event.sequence"].Conflict || m.Fields["event.sequence"].Kind != elasticsearch.KindKeyword {
		t.Errorf("mapping = %+v", m)
	}
	for _, name := range m.Names() {
		if strings.HasPrefix(name, "_") {
			t.Errorf("metadata field %s is in the mapping", name)
		}
	}
	if again, _ := d.Mapping(t.Context()); again != m {
		t.Error("the mapping was fetched twice within its lifetime")
	}

	named := open(t, newFake(t), func(o *elasticsearch.Options) {
		o.Fields = elasticsearch.FieldRoles{Message: "error.stack_trace", Level: "tags", Service: "host.ip", TraceID: "labels", SpanID: "http.response.status_code"}
	})
	roles, err = named.Roles(t.Context())
	if err != nil || roles.Message != "error.stack_trace" || roles.Level != "tags" || roles.SpanID != "http.response.status_code" {
		t.Errorf("named roles = %+v %v", roles, err)
	}
	missing := open(t, newFake(t), func(o *elasticsearch.Options) { o.Fields.Level = "severity" })
	if _, err := missing.Roles(t.Context()); !errors.Is(err, datasource.ErrNoRoleField) || err.Error() != "invalid query: field severity is not in the mapping" {
		t.Errorf("missing role = %v", err)
	}
}

func TestTheMappingFallsBackToEveryIndexAndToTheDefaultWindow(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.fieldCaps = []string{`{"fields":{}}`, `{"fields":{"@timestamp":{"date":{"type":"date","searchable":true,"aggregatable":true}},"weird":{"geo_point":{"type":"geo_point"}},"blank":{}}}`}
	f.settings = reply{403, `{"error":"no"}`}
	d := open(t, f)
	m, err := d.Mapping(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if m.Window != 10000 || len(m.Fields) != 2 || m.Fields["weird"].Kind != elasticsearch.KindOther {
		t.Errorf("mapping = %+v", m)
	}
	var caps []call
	for _, c := range f.recorded() {
		if strings.HasSuffix(c.Path, "/_field_caps") {
			caps = append(caps, c)
		}
	}
	if len(caps) != 2 || caps[0].Path != "/logs-*/_field_caps" || jsonOf(t, caps[0].Body) != `{"index_filter":{"range":{"@timestamp":{"gte":"now-7d"}}}}` || caps[1].Body != nil {
		t.Errorf("field caps calls = %+v", caps)
	}
	if !strings.Contains(caps[0].Query, "fields=%2A") || !strings.Contains(caps[0].Query, "ignore_unavailable=true") {
		t.Errorf("query = %s", caps[0].Query)
	}

	for name, settings := range map[string]string{"not json": `[`, "no number": `{"a":{"settings":{"index":{"max_result_window":"lots"}}}}`} {
		g := newFake(t)
		g.settings = reply{200, settings}
		m, err := open(t, g).Mapping(t.Context())
		if err != nil || m.Window != 10000 {
			t.Errorf("%s: window = %v %v", name, m, err)
		}
	}
	for name, caps := range map[string]string{"not json": `[`, "no fields": `{}`, "not an object": `{"fields":{"a":[]}}`, "bad capability": `{"fields":{"a":{"keyword":[]}}}`} {
		g := newFake(t)
		g.fieldCaps = []string{caps}
		if _, err := open(t, g).Mapping(t.Context()); !unreadable(err) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestAWideMappingIsTruncated(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString(`{"fields":{"@timestamp":{"date":{"type":"date"}}`)
	for i := range 5001 {
		b.WriteString(`,"f` + itoa(10000+i) + `":{"keyword":{"type":"keyword","aggregatable":true}}`)
	}
	b.WriteString(`}}`)
	f := newFake(t)
	f.fieldCaps = []string{b.String()}
	m, err := open(t, f).Mapping(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !m.Truncated || len(m.Fields) != 5000 {
		t.Errorf("truncated %v with %d fields", m.Truncated, len(m.Fields))
	}
}

func TestUpstreamErrorsMapToKindsWithoutAddresses(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
		text   string
	}{
		"forbidden":     {403, `{}`, datasource.ErrAuthFailed, "datasource unavailable: authentication failed (HTTP 403)"},
		"no index":      {404, `{"error":{"type":"index_not_found_exception","reason":"no such index [logs-2026.11.06]"}}`, datasource.ErrNoIndex, "invalid query: no such index"},
		"buckets":       {503, `{"error":{"type":"search_phase_execution_exception","reason":"x","root_cause":[{"type":"too_many_buckets_exception","reason":""}]}}`, datasource.ErrLimitExceeded, "query limit exceeded: x"},
		"breaker":       {429, `{"error":{"type":"circuit_breaking_exception","reason":"[parent] Data too large"}}`, datasource.ErrLimitExceeded, "query limit exceeded: [parent] Data too large"},
		"parse":         {400, `{"error":{"type":"x_content_parse_exception","reason":"[1:9] org.elasticsearch.common.ParsingException: unknown query [mtch]"}}`, datasource.ErrInvalidQuery, "invalid query: [1:9] unknown query [mtch]"},
		"shard":         {500, `{"error":{"type":"search_phase_execution_exception","reason":"all shards failed","root_cause":[{"type":"query_shard_exception","reason":"[.ds-logs-2026.11.06-000001][0] failed to create query"}]}}`, datasource.ErrInvalidQuery, "invalid query: failed to create query"},
		"rate":          {429, `{"error":"slow down"}`, datasource.ErrUnavailable, "datasource unavailable: rate limited by upstream"},
		"timeout":       {504, `gateway timeout`, datasource.ErrTimeout, "query timed out: gateway timeout"},
		"request time":  {408, ``, datasource.ErrTimeout, "query timed out"},
		"bad request":   {400, `{"error":"bad thing"}`, datasource.ErrInvalidQuery, "invalid query: bad thing"},
		"names address": {502, `{"error":"connect to 10.1.2.3:9200 refused"}`, datasource.ErrUnavailable, "datasource unavailable: upstream returned HTTP 502"},
		"odd error":     {500, `{"error":[1]}`, datasource.ErrUnavailable, "datasource unavailable: upstream returned HTTP 500"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			f.answer(tc.status, tc.body)
			_, err := open(t, f).QueryInstant(t.Context(), datasource.Query{Text: "*"}, r1)
			if !errors.Is(err, tc.want) || err.Error() != tc.text {
				t.Errorf("err = %v, want %v %q", err, tc.want, tc.text)
			}
		})
	}
}

func TestAResponseLargerThanTheLimitIsRefused(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, hitsJSON(1, "eq", `{"_id":"a","_source":{"message":"`+strings.Repeat("x", 600)+`"}}`))
	d := open(t, f, func(o *elasticsearch.Options) { o.MaxResponseBytes = 4096 })
	_, err := d.QueryInstant(t.Context(), datasource.Query{Text: "*"}, r1)
	if !errors.Is(err, datasource.ErrLimitExceeded) {
		t.Fatalf("small = %v", err)
	}
	d = open(t, f, func(o *elasticsearch.Options) { o.MaxResponseBytes = 2000 })
	_, err = d.QueryInstant(t.Context(), datasource.Query{Text: "*"}, r1)
	if !errors.Is(err, datasource.ErrLimitExceeded) || err.Error() != "query limit exceeded: response larger than 2000 bytes" {
		t.Errorf("err = %v", err)
	}
}

func TestAnUnreachableOrSlowStoreIsUnavailableOrTimedOut(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	d, err := elasticsearch.New(elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: closed.URL, Index: "logs"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrUnavailable) || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("closed = %v", err)
	}

	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); slow.Close() })
	d, err = elasticsearch.New(elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: slow.URL, Index: "logs", Limits: datasource.Limits{Timeout: 50 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrTimeout) {
		t.Errorf("slow = %v", err)
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	target := newFake(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	d, err := elasticsearch.New(elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: srv.URL, Index: "logs", HTTPClient: &http.Client{}, BearerToken: datasource.NewSecret("tok-XQZ")})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("health = %v", err)
	}
	if n := len(target.recorded()); n != 0 {
		t.Errorf("the redirect was followed with %d calls", n)
	}
}
