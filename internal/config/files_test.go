package config_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
)

const datasourcesEnv = "OBSERVEBASE_DATASOURCES_FILE"

func loadDatasources(t *testing.T, yaml string, vars ...string) ([]config.Datasource, error) {
	t.Helper()
	cfg, err := load(t, with(nil, append([]string{datasourcesEnv, writeFile(t, "datasources.yaml", yaml)}, vars...)...))
	return cfg.Datasources, err
}

func TestDatasourcesFileReadsEveryType(t *testing.T) {
	t.Parallel()
	password := writeFile(t, "password", "ch-pass\r\n")
	header := writeFile(t, "header", "file-header\n")
	yaml := fmt.Sprintf(`datasources:
  - uid: prom
    type: prometheus
    name: Prometheus
    grafanaUids: [" PBFA97CFB590B2093 ", prom]
    audience: admins
    limits: {timeout: 30s, maxSeries: 10, maxPoints: 20, maxRows: 30, maxConcurrentQueries: 1024}
    prometheus:
      url: http://prometheus:9090
      scrapeInterval: 15s
      headers: {X-Plain: one}
      headersFromEnv: {X-Env: OBSERVEBASE_DS_HEADER}
      headersFromFile: {X-File: %s}
      basicAuth: {username: reader, passwordEnv: OBSERVEBASE_DS_PASSWORD}
  - uid: ch
    type: clickhouse
    name: |
      ClickHouse
    clickhouse: {addr: "clickhouse:9440", database: otel, username: ro, passwordFile: %s, tls: true}
  - uid: logs
    type: loki
    loki: {url: http://loki:3100, tenantId: team-a, bearerTokenEnv: OBSERVEBASE_DS_TOKEN}
  - uid: traces
    type: tempo
    tempo: {url: http://tempo:3200}
  - uid: jaeger
    type: jaeger
    jaeger: {url: http://jaeger:16686}
  - uid: es
    type: elasticsearch
    elasticsearch:
      url: http://es:9200
      index: logs-*
      timeField: "@timestamp"
      queryLanguage: kql
      fields: {message: msg, level: lvl, service: svc, traceId: trace, spanId: span}
      apiKeyEnv: OBSERVEBASE_DS_APIKEY
  - uid: os
    type: opensearch
    opensearch: {url: http://os:9200, index: jaeger-span-*, spans: jaeger, timeField: startTimeMillis}
`, header, password)
	got, err := loadDatasources(t, yaml,
		"OBSERVEBASE_DS_HEADER", "env-header", "OBSERVEBASE_DS_PASSWORD", "prom-pass", "OBSERVEBASE_DS_TOKEN", "loki-token", "OBSERVEBASE_DS_APIKEY", "es-key")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 7 {
		t.Fatalf("got %d datasources", len(got))
	}
	prom := got[0]
	if prom.UID != "prom" || prom.Name != "Prometheus" || !reflect.DeepEqual(prom.GrafanaUIDs, []string{"PBFA97CFB590B2093", "prom"}) || prom.Audience != datasource.AudienceAdmins ||
		prom.Limits != (datasource.Limits{Timeout: 30 * time.Second, MaxSeries: 10, MaxPoints: 20, MaxRows: 30}) || prom.MaxConcurrentQueries != 1024 {
		t.Errorf("prometheus entry = %+v", prom)
	}
	p := prom.Prometheus
	secrets := map[string]string{}
	for k, v := range p.SecretHeaders {
		secrets[k] = v.Reveal()
	}
	if p.URL != "http://prometheus:9090" || p.ScrapeInterval != 15*time.Second || !reflect.DeepEqual(p.Headers, map[string]string{"X-Plain": "one"}) ||
		!reflect.DeepEqual(secrets, map[string]string{"X-Env": "env-header", "X-File": "file-header"}) || p.BasicAuthUser != "reader" || p.BasicAuthPassword.Reveal() != "prom-pass" || !p.BearerToken.IsZero() {
		t.Errorf("prometheus block = %+v secrets %v", p, secrets)
	}
	if ch := got[1].ClickHouse; got[1].Name != "ClickHouse\n" || *ch != (config.ClickHouseDatasource{Addr: "clickhouse:9440", Database: "otel", Username: "ro", Password: ch.Password, TLS: true}) || ch.Password.Reveal() != "ch-pass" {
		t.Errorf("clickhouse = %q %+v", got[1].Name, ch)
	}
	if l := got[2].Loki; l.URL != "http://loki:3100" || l.TenantID != "team-a" || l.BearerToken.Reveal() != "loki-token" || l.SecretHeaders != nil {
		t.Errorf("loki = %+v", l)
	}
	if got[3].Tempo.URL != "http://tempo:3200" || got[4].Jaeger.URL != "http://jaeger:16686" {
		t.Errorf("tempo %+v jaeger %+v", got[3].Tempo, got[4].Jaeger)
	}
	es := got[5].Elasticsearch
	if es.Index != "logs-*" || es.TimeField != "@timestamp" || es.QueryLanguage != "kql" || es.Fields != (config.FieldRoles{Message: "msg", Level: "lvl", Service: "svc", TraceID: "trace", SpanID: "span"}) || es.APIKey.Reveal() != "es-key" {
		t.Errorf("elasticsearch = %+v", es)
	}
	if os := got[6].OpenSearch; os.Spans != config.SpansJaeger || os.Index != "jaeger-span-*" {
		t.Errorf("opensearch = %+v", os)
	}
	for _, ds := range got {
		if errs := ds.Validate(); len(errs) != 0 {
			t.Errorf("%s: Validate = %v", ds.UID, errs)
		}
	}
}

func TestDatasourcesFileRefusals(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	empty := writeFile(t, "empty", "\n")
	prom := func(extra string) string {
		return "datasources:\n  - uid: p\n    type: prometheus\n    prometheus:\n      url: http://p\n" + extra
	}
	search := func(block string) string {
		return "datasources:\n  - uid: s\n    type: elasticsearch\n    elasticsearch: {url: http://es, " + block + "}\n"
	}
	manyAliases := make([]string, 21)
	for i := range manyAliases {
		manyAliases[i] = fmt.Sprintf("a%d", i)
	}
	cases := []struct {
		name, yaml string
		want       []string
	}{
		{"empty file", "", []string{"invalid datasources file: datasources: required"}},
		{"unknown field", "datasources: []\nextra: 1\n", []string{`invalid datasources file: line 2 column 1: unknown field "extra"`}},
		{"merge of a missing alias", "<<: *a\n", []string{"invalid datasources file: cannot parse"}},
		{"a list tagged as binary", "datasources: !!binary x\n", []string{"invalid datasources file: cannot parse"}},
		{"two documents", "datasources: []\n---\ndatasources: []\n", []string{"invalid datasources file: multiple YAML documents are not supported"}},
		{"not integer", "datasources:\n  - uid: p\n    limits: {maxRows: 1.5}\n", []string{"invalid datasources file: a limits value must be an integer"}},
		{"overflow", "datasources:\n  - uid: p\n    limits: {maxRows: 99999999999999999999}\n", []string{"invalid datasources file: line 3 column 23: number out of range"}},
		{"uid tag", "datasources:\n  - uid: !!str p\n    type: tempo\n    tempo: {url: http://t}\n", []string{"datasources[0].uid: must not use a YAML tag; quote the value instead"}},
		{"uid mapping", "datasources:\n  - uid: {a: b}\n    type: tempo\n    tempo: {url: http://t}\n", []string{"datasources[0].uid: must be a string"}},
		{"uid number", "datasources:\n  - uid: 12\n    type: tempo\n    tempo: {url: http://t}\n", []string{"datasources[0].uid: must be a string (quote it)"}},
		{"uid pattern", "datasources:\n  - uid: -p\n    name: [x]\n    type: tempo\n    tempo: {url: http://t}\n", []string{"datasources[0].uid: must match " + datasource.UIDPattern, "datasources[0].name: must be a string"}},
		{"audience", "datasources:\n  - uid: p\n    audience: team\n    type: tempo\n    tempo: {url: http://t}\n", []string{`datasources[0].audience: must be everyone or admins, got "team"`}},
		{"audience tag", "datasources:\n  - uid: p\n    audience: !x admins\n    type: tempo\n    tempo: {url: http://t}\n", []string{"datasources[0].audience: must not use a YAML tag; quote the value instead"}},
		{"type", "datasources:\n  - uid: p\n    type: graphite\n", []string{`datasources[0].type: must be prometheus, clickhouse, loki, tempo, jaeger, elasticsearch or opensearch, got "graphite"`}},
		{"block missing and extra", "datasources:\n  - uid: p\n    type: loki\n    tempo: {url: http://t}\n", []string{"datasources[0].tempo: not allowed for type loki", "datasources[0].loki: required for type loki"}},
		{"limits", prom("    limits: {timeout: soon, maxSeries: -1, maxPoints: -2, maxRows: -3, maxConcurrentQueries: -4}\n"), []string{
			"datasources[0].limits.maxSeries: must not be negative", "datasources[0].limits.maxPoints: must not be negative", "datasources[0].limits.maxRows: must not be negative",
			"datasources[0].limits.timeout: invalid duration", "datasources[0].limits.maxConcurrentQueries: must not be negative",
		}},
		{"limits high", prom("    limits: {timeout: -1s, maxConcurrentQueries: 1025}\n"), []string{"datasources[0].limits.timeout: must not be negative", "datasources[0].limits.maxConcurrentQueries: must be at most 1024"}},
		{"scrape interval", prom("      scrapeInterval: 1x\n"), []string{"datasources[0].prometheus.scrapeInterval: invalid duration"}},
		{"url", "datasources:\n  - uid: p\n    type: jaeger\n    jaeger: {headers: {a: '1'}}\n", []string{"datasources[0].jaeger.url: required"}},
		{"headers twice", prom("      headers: {X-A: '1', x-a: '2'}\n      headersFromEnv: {X-A: OBSERVEBASE_X}\n"), []string{
			`datasources[0].prometheus.headers[x-a]: header "X-A" is set more than once`, `datasources[0].prometheus.headersFromEnv[X-A]: header "X-A" is set more than once`,
		}},
		{"header env", prom("      headersFromEnv: {A: HOME, B: OBSERVEBASE_LLM_API_KEY, C: OBSERVEBASE_UNSET}\n"), []string{
			"datasources[0].prometheus.headersFromEnv[A]: must start with OBSERVEBASE_",
			"datasources[0].prometheus.headersFromEnv[B]: OBSERVEBASE_LLM_API_KEY is reserved for the server's own configuration",
			"datasources[0].prometheus.headersFromEnv[C]: OBSERVEBASE_UNSET is not set or empty",
		}},
		{"header file", prom(fmt.Sprintf("      headersFromFile: {A: %s, B: %s}\n", missing, empty)), []string{
			"datasources[0].prometheus.headersFromFile[A]: open " + missing + ": no such file or directory",
			"datasources[0].prometheus.headersFromFile[B]: " + empty + " is empty",
		}},
		{"basic and bearer", prom("      basicAuth: {passwordEnv: OBSERVEBASE_P, passwordFile: /p}\n      bearerTokenEnv: OBSERVEBASE_T\n      bearerTokenFile: /t\n"), []string{
			"datasources[0].prometheus: basicAuth and bearerToken are mutually exclusive",
			"datasources[0].prometheus.basicAuth.username: required",
			"datasources[0].prometheus.basicAuth: passwordEnv and passwordFile are mutually exclusive",
			"datasources[0].prometheus: bearerTokenEnv and bearerTokenFile are mutually exclusive",
		}},
		{"basic without password", prom("      basicAuth: {username: u}\n"), []string{"datasources[0].prometheus.basicAuth: one of passwordEnv or passwordFile is required"}},
		{"clickhouse", "datasources:\n  - uid: c\n    type: clickhouse\n    clickhouse: {tls: true}\n", []string{
			"datasources[0].clickhouse.addr: required", "datasources[0].clickhouse.username: required", "datasources[0].clickhouse: one of passwordEnv or passwordFile is required",
		}},
		{"search index", search("index: _all, queryLanguage: sql, spans: zipkin"), []string{
			"datasources[0].elasticsearch.spans: must be jaeger", "datasources[0].elasticsearch.index: index must name a pattern narrower than _all", "datasources[0].elasticsearch.queryLanguage: must be kql or lucene",
		}},
		{"search required index", search("spans: jaeger, timeField: ts"), []string{"datasources[0].elasticsearch.timeField: an index of Jaeger spans uses startTimeMillis", "datasources[0].elasticsearch.index: required"}},
		{"search index shape", search("index: 'a b', fields: {message: 'm m', traceId: " + strings.Repeat("f", 257) + "}"), []string{
			"datasources[0].elasticsearch.index: must not contain whitespace", "datasources[0].elasticsearch.fields.message: must not contain whitespace", "datasources[0].elasticsearch.fields.traceId: must be at most 256 bytes",
		}},
		{"search index start", search("index: -logs"), []string{"datasources[0].elasticsearch.index: must not start with - or _"}},
		{"search index long", search("index: " + strings.Repeat("i", 1025)), []string{"datasources[0].elasticsearch.index: must be at most 1024 bytes"}},
		{"search api key", search("index: l, apiKeyFile: " + missing + ", basicAuth: {username: u, passwordEnv: OBSERVEBASE_P}, bearerTokenEnv: OBSERVEBASE_T"), []string{
			"datasources[0].elasticsearch: basicAuth and bearerToken are mutually exclusive",
			"datasources[0].elasticsearch.basicAuth.passwordEnv: OBSERVEBASE_P is not set or empty",
			"datasources[0].elasticsearch.bearerTokenEnv: OBSERVEBASE_T is not set or empty",
			"datasources[0].elasticsearch: apiKey and basicAuth are mutually exclusive",
			"datasources[0].elasticsearch: apiKey and bearerToken are mutually exclusive",
			"datasources[0].elasticsearch.apiKeyFile: open " + missing + ": no such file or directory",
		}},
		{"grafana uids", prom("    grafanaUids: [' ', " + strings.Repeat("u", 101) + ", \"a\\x01\", \"a\\u200bb\", x, x, !t y, p]\n"), []string{
			"datasources[0].grafanaUids[0]: must not be empty",
			"datasources[0].grafanaUids[1]: must be at most 100 bytes",
			"datasources[0].grafanaUids[2]: must not contain control characters",
			"datasources[0].grafanaUids[3]: must not contain invisible characters",
			`datasources[0].grafanaUids[5]: duplicate "x"`,
			"datasources[0].grafanaUids[6]: must not use a YAML tag; quote the value instead",
		}},
		{"grafana uids too many", prom("    grafanaUids: [" + strings.Join(manyAliases, ", ") + "]\n"), []string{"datasources[0].grafanaUids: at most 20 entries"}},
		{"uids shared", `datasources:
  - {uid: a, type: tempo, tempo: {url: http://t}, grafanaUids: [g, b]}
  - {uid: b, type: tempo, tempo: {url: http://t}, grafanaUids: [g]}
  - {uid: b, type: tempo, tempo: {url: http://t}}
  - {uid: c, type: tempo, tempo: {url: http://t}, grafanaUids: [h]}
  - {uid: c, type: tempo, tempo: {url: http://t}, grafanaUids: [h]}
`, []string{
			`datasources[0].grafanaUids[1]: "b" is the uid of datasources[1]`,
			`datasources[1].grafanaUids[0]: "g" is already listed by datasource "a"`,
			`datasources[2].uid: duplicate "b"`,
			`datasources[4].uid: duplicate "c"`,
			`datasources[4].grafanaUids[0]: "h" is already listed by datasource datasources[3]`,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := loadDatasources(t, tc.yaml)
			want := datasourcesEnv + ": " + strings.Join(tc.want, "\n")
			if err == nil || err.Error() != want {
				t.Errorf("err = %v\nwant  %s", err, want)
			}
		})
	}
	_, err := load(t, map[string]string{datasourcesEnv: missing})
	if want := datasourcesEnv + ": open " + missing + ": no such file or directory"; err == nil || err.Error() != want {
		t.Errorf("missing file: %v", err)
	}
}

func TestValidateChecksAnAppDatasource(t *testing.T) {
	t.Parallel()
	secret := datasource.NewSecret("s")
	conn := config.HTTPConnection{URL: "http://x"}
	long := strings.Repeat("n", 101)
	cases := []struct {
		name string
		ds   config.Datasource
		want []config.FieldError
	}{
		{"common", config.Datasource{UID: "-", Name: long, Type: "tempo", Tempo: &config.TempoDatasource{HTTPConnection: conn}, GrafanaUIDs: []string{"a", "a", ""},
			Limits: datasource.Limits{Timeout: -1, MaxSeries: -1, MaxPoints: -1, MaxRows: -1}, MaxConcurrentQueries: -1}, []config.FieldError{
			{"uid", "must match " + datasource.UIDPattern}, {"name", "must be at most 100 characters"}, {"limits.timeout", "must not be negative"},
			{"limits.maxSeries", "must not be negative"}, {"limits.maxPoints", "must not be negative"}, {"limits.maxRows", "must not be negative"}, {"limits.maxConcurrentQueries", "must not be negative"},
			{"grafana_uids[1]", `duplicate "a"`}, {"grafana_uids[2]", "must not be empty"},
		}},
		{"too many", config.Datasource{UID: "j", Type: "jaeger", Jaeger: &config.JaegerDatasource{HTTPConnection: conn}, MaxConcurrentQueries: 1025}, []config.FieldError{
			{"limits.maxConcurrentQueries", "must be at most 1024"},
		}},
		{"type", config.Datasource{UID: "a", Type: "x"}, []config.FieldError{{"type", "must be prometheus, clickhouse, loki, tempo, jaeger, elasticsearch or opensearch"}}},
		{"block missing", config.Datasource{UID: "a", Type: "loki"}, []config.FieldError{{"loki", "required for type loki"}}},
		{"block extra", config.Datasource{UID: "a", Type: "loki", Loki: &config.LokiDatasource{HTTPConnection: conn}, Tempo: &config.TempoDatasource{}}, []config.FieldError{{"tempo", "not allowed for type loki"}}},
		{"prometheus", config.Datasource{UID: "a", Type: "prometheus", Prometheus: &config.PrometheusDatasource{ScrapeInterval: -1, BasicAuthPassword: secret, BearerToken: secret}}, []config.FieldError{
			{"url", "required"}, {"basicAuth", "basicAuth and bearerToken are mutually exclusive"}, {"basicAuth.username", "required"}, {"scrapeInterval", "must not be negative"},
		}},
		{"basic without password", config.Datasource{UID: "a", Type: "tempo", Tempo: &config.TempoDatasource{HTTPConnection: config.HTTPConnection{URL: "u", BasicAuthUser: "u"}}}, []config.FieldError{{"basicAuth.password", "required"}}},
		{"clickhouse", config.Datasource{UID: "a", Type: "clickhouse", ClickHouse: &config.ClickHouseDatasource{}}, []config.FieldError{{"addr", "required"}, {"username", "required"}, {"password", "required"}}},
		{"elasticsearch", config.Datasource{UID: "a", Type: "elasticsearch", Elasticsearch: &config.SearchDatasource{
			HTTPConnection: config.HTTPConnection{URL: "u", BasicAuthUser: "u", BasicAuthPassword: secret, BearerToken: secret}, APIKey: secret, Index: "_x", TimeField: "t s",
			Fields: config.FieldRoles{Level: "a b", Service: "a b", SpanID: "a b"}, QueryLanguage: "sql", Spans: "jaeger",
		}}, []config.FieldError{
			{"basicAuth", "basicAuth and bearerToken are mutually exclusive"}, {"apiKey", "apiKey and basicAuth are mutually exclusive"}, {"apiKey", "apiKey and bearerToken are mutually exclusive"},
			{"index", "must not start with - or _"}, {"timeField", "must not contain whitespace"}, {"fields.level", "must not contain whitespace"}, {"fields.service", "must not contain whitespace"},
			{"fields.spanId", "must not contain whitespace"}, {"queryLanguage", "must be kql or lucene"}, {"timeField", "an index of Jaeger spans uses startTimeMillis"},
		}},
		{"opensearch", config.Datasource{UID: "a", Type: "opensearch", OpenSearch: &config.SearchDatasource{HTTPConnection: conn, Index: "logs", Spans: "zipkin"}}, []config.FieldError{{"spans", "must be jaeger"}}},
	}
	for _, tc := range cases {
		if got := tc.ds.Validate(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: Validate = %v\nwant %v", tc.name, got, tc.want)
		}
	}
	tooMany := config.Datasource{UID: "a", Type: "tempo", Tempo: &config.TempoDatasource{HTTPConnection: conn}}
	for i := range 21 {
		tooMany.GrafanaUIDs = append(tooMany.GrafanaUIDs, fmt.Sprintf("g%d", i))
	}
	if got := tooMany.Validate(); !reflect.DeepEqual(got, []config.FieldError{{"grafana_uids", "at most 20 entries"}}) || got[0].Error() != "grafana_uids: at most 20 entries" {
		t.Errorf("21 aliases: %v", got)
	}
}

const serviceAccountsEnv = "OBSERVEBASE_SERVICE_ACCOUNTS_FILE"

func TestServiceAccountsFile(t *testing.T) {
	t.Parallel()
	key := func(c string) string { return "obk_" + strings.Repeat(c, 43) }
	keyA := writeFile(t, "a.key", key("A")+"\n")
	keyB := writeFile(t, "b.key", key("b"))
	keyA2 := writeFile(t, "a2.key", key("A"))
	bad := writeFile(t, "bad.key", "obk_short")
	missing := filepath.Join(t.TempDir(), "missing")
	ok := fmt.Sprintf("serviceAccounts:\n  - {name: ci, role: editor, description: Deploys, takesRuns: true, takesA2ATasks: true, keyFile: %s}\n  - {name: reader, role: viewer, keyFile: %s}\n", keyA, keyB)
	cfg := mustLoad(t, map[string]string{serviceAccountsEnv: writeFile(t, "sa.yaml", ok)})
	if len(cfg.ServiceAccounts) != 2 {
		t.Fatalf("accounts = %v", cfg.ServiceAccounts)
	}
	ci := cfg.ServiceAccounts[0]
	if ci.Name != "ci" || ci.Role != "editor" || ci.Description != "Deploys" || !ci.TakesRuns || !ci.TakesA2A || cfg.ServiceAccounts[1].TakesA2A || ci.Key.Reveal() != key("A") || cfg.ServiceAccounts[1].Key.Reveal() != key("b") {
		t.Errorf("accounts = %+v", cfg.ServiceAccounts)
	}
	cases := []struct {
		name, yaml string
		want       []string
	}{
		{"empty", "", []string{"invalid service accounts file: serviceAccounts: required"}},
		{"unknown", "serviceAccounts: []\nkeys: []\n", []string{`invalid service accounts file: line 2 column 1: unknown field "keys"`}},
		{"two documents", "serviceAccounts: []\n---\nserviceAccounts: []\n", []string{"invalid service accounts file: multiple YAML documents are not supported"}},
		{"a list tagged as binary", "serviceAccounts: !!binary x\n", []string{"invalid service accounts file: cannot parse"}},
		{"fields", "serviceAccounts:\n  - {name: CI, role: owner, description: \"a\\x01\"}\n", []string{
			"serviceAccounts[0].name: must be lowercase letters, digits and hyphens, start with a letter or digit, and be at most 63 characters",
			`serviceAccounts[0].role: must be viewer, editor, admin or superuser, got "owner"`,
			"serviceAccounts[0].description: must be at most 256 characters without control characters",
			"serviceAccounts[0].keyFile: required",
		}},
		{"long description", fmt.Sprintf("serviceAccounts:\n  - {name: a, role: admin, description: %s, keyFile: %s}\n", strings.Repeat("d", 257), keyA), []string{
			"serviceAccounts[0].description: must be at most 256 characters without control characters",
		}},
		{"keys", fmt.Sprintf("serviceAccounts:\n  - {name: a, role: admin, keyFile: %s}\n  - {name: b, role: admin, keyFile: %s}\n", missing, bad), []string{
			"serviceAccounts[0].keyFile: open " + missing + ": no such file or directory",
			"serviceAccounts[1].keyFile: " + bad + " does not hold a key: it must be obk_ followed by 43 base64url characters",
		}},
		{"duplicates", fmt.Sprintf("serviceAccounts:\n  - {name: a, role: admin, keyFile: %s}\n  - {name: a, role: admin, keyFile: %s}\n", keyA, keyA2), []string{
			`serviceAccounts[1].name: "a" is already used by serviceAccounts[0]`,
			"serviceAccounts[1].keyFile: holds the same key as serviceAccounts[0]; every account needs its own key",
		}},
	}
	for _, tc := range cases {
		_, err := load(t, map[string]string{serviceAccountsEnv: writeFile(t, "sa.yaml", tc.yaml)})
		if want := serviceAccountsEnv + ": " + strings.Join(tc.want, "\n"); err == nil || err.Error() != want {
			t.Errorf("%s: err = %v\nwant  %s", tc.name, err, want)
		}
	}
	if _, err := load(t, map[string]string{serviceAccountsEnv: missing}); err == nil || err.Error() != serviceAccountsEnv+": open "+missing+": no such file or directory" {
		t.Errorf("missing file: %v", err)
	}
}

const mcpEnv = "OBSERVEBASE_MCP_SOURCES_FILE"

func TestMCPSourcesFile(t *testing.T) {
	t.Parallel()
	secretFile := writeFile(t, "secret", "file-secret\n")
	ok := fmt.Sprintf(`mcpSources:
  - uid: code
    url: " http://codeserver:8090/mcp "
    allowPrivate: true
    approve: [" read_file ", search.v2]
  - uid: tickets
    name: " Tickets "
    description: Ticket search
    url: https://tickets.example.com/mcp
    audience: admins
    secretHeader: Authorization
    secretFile: %s
  - uid: wiki
    url: https://wiki.example.com/mcp
    audience: everyone
    secretHeader: X-Key
    secretEnv: OBSERVEBASE_WIKI_KEY
`, secretFile)
	cfg := mustLoad(t, map[string]string{mcpEnv: writeFile(t, "mcp.yaml", ok), "OBSERVEBASE_WIKI_KEY": "env-secret"})
	got := make([]config.MCPSource, len(cfg.MCPSources))
	var secrets []string
	for i, s := range cfg.MCPSources {
		secrets = append(secrets, s.Secret.Reveal())
		s.Secret = datasource.Secret{}
		got[i] = s
	}
	want := []config.MCPSource{
		{UID: "code", Name: "code", URL: "http://codeserver:8090/mcp", Audience: datasource.AudienceEveryone, AllowPrivate: true, Approve: []string{"read_file", "search.v2"}},
		{UID: "tickets", Name: "Tickets", Description: "Ticket search", URL: "https://tickets.example.com/mcp", Audience: datasource.AudienceAdmins, SecretHeader: "Authorization", Approve: []string{}},
		{UID: "wiki", Name: "wiki", URL: "https://wiki.example.com/mcp", Audience: datasource.AudienceEveryone, SecretHeader: "X-Key", Approve: []string{}},
	}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(secrets, []string{"", "file-secret", "env-secret"}) {
		t.Errorf("sources = %+v\nwant %+v\nsecrets %q", got, want, secrets)
	}
	cases := []struct {
		name, yaml string
		want       []string
	}{
		{"empty", "", []string{"invalid MCP sources file: mcpSources: required"}},
		{"unknown", "mcpSources: []\nservers: []\n", []string{`invalid MCP sources file: line 2 column 1: unknown field "servers"`}},
		{"two documents", "mcpSources: []\n---\nmcpSources: []\n", []string{"invalid MCP sources file: multiple YAML documents are not supported"}},
		{"a list tagged as binary", "mcpSources: !!binary x\n", []string{"invalid MCP sources file: cannot parse"}},
		{"fields", "mcpSources:\n  - {uid: -x, name: \"a\\u200b\", description: " + strings.Repeat("d", 301) + ", audience: team, secretHeader: X-Key}\n", []string{
			"mcpSources[0].uid: must match ^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$",
			"mcpSources[0].name: must be 1 to 100 characters without control or format characters",
			"mcpSources[0].description: must be at most 300 characters on one line, without control or format characters",
			"mcpSources[0].url: required",
			`mcpSources[0].audience: must be everyone or admins, got "team"`,
			"mcpSources[0].secretHeader: needs secretEnv or secretFile",
		}},
		{"secret without header", "mcpSources:\n  - {uid: a, url: u, secretFile: " + secretFile + ", approve: [\"...\"]}\n", []string{
			"mcpSources[0].secretHeader: required when a secret is set",
			`mcpSources[0].approve: "..." is not a tool name: use 1 to 128 letters, digits, dots, dashes or underscores, with at least one letter or digit`,
		}},
		{"secret both", "mcpSources:\n  - {uid: a, url: u, secretHeader: X, secretEnv: OBSERVEBASE_A, secretFile: /a, approve: [t, ' t']}\n", []string{
			"mcpSources[0]: secretEnv and secretFile are mutually exclusive",
			`mcpSources[0].approve: "t" is listed twice`,
		}},
		{"duplicate uid", "mcpSources:\n  - {uid: a, url: u}\n  - {uid: a, url: u}\n  - {uid: '', url: u}\n  - {uid: '', url: u}\n", []string{
			`mcpSources[1].uid: "a" is already used by mcpSources[0]`,
			"mcpSources[2].uid: must match ^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$",
			"mcpSources[2].name: must be 1 to 100 characters without control or format characters",
			"mcpSources[3].uid: must match ^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$",
			"mcpSources[3].name: must be 1 to 100 characters without control or format characters",
		}},
	}
	for _, tc := range cases {
		_, err := load(t, map[string]string{mcpEnv: writeFile(t, "mcp.yaml", tc.yaml)})
		if want := mcpEnv + ": " + strings.Join(tc.want, "\n"); err == nil || err.Error() != want {
			t.Errorf("%s: err = %v\nwant  %s", tc.name, err, want)
		}
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := load(t, map[string]string{mcpEnv: missing}); err == nil || err.Error() != mcpEnv+": open "+missing+": no such file or directory" {
		t.Errorf("missing file: %v", err)
	}
}

func TestMCPNameRules(t *testing.T) {
	t.Parallel()
	tools := map[string]bool{"read_file": true, "a.b-c": true, "...": false, "": false, "has space": false, strings.Repeat("t", 128): true, strings.Repeat("t", 129): false}
	for name, want := range tools {
		if got := config.ValidMCPToolName(name); got != want {
			t.Errorf("ValidMCPToolName(%q) = %v", name, got)
		}
	}
	uids := map[string]bool{"code": true, "a_b-c": true, "_a": false, strings.Repeat("u", 40): true, strings.Repeat("u", 41): false}
	for uid, want := range uids {
		if got := config.ValidMCPSourceUID(uid); got != want {
			t.Errorf("ValidMCPSourceUID(%q) = %v", uid, got)
		}
	}
	if !config.ValidMCPSourceName(strings.Repeat("é", 100)) || config.ValidMCPSourceName(strings.Repeat("é", 101)) || config.ValidMCPSourceName("") || config.ValidMCPSourceName("a\nb") {
		t.Error("ValidMCPSourceName")
	}
	if !config.ValidMCPSourceDescription("") || config.ValidMCPSourceDescription("a\tb") {
		t.Error("ValidMCPSourceDescription")
	}
}
