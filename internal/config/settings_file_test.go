package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/config"
)

func loadFile(t *testing.T, content string, vars map[string]string) (config.Config, error) {
	t.Helper()
	path := writeFile(t, "observebase.yaml", content)
	return config.Load(lookupOf(with(vars, "OBSERVEBASE_CONFIG_FILE", path)))
}

const required = "publicUrl: " + publicURL + "\ndatabase:\n  url: " + dbURL + "\n"

func TestTheEnvironmentWinsOverTheFileForEachKey(t *testing.T) {
	t.Parallel()
	cfg, err := loadFile(t, required+"log:\n  level: debug\n  format: text\nsessionTtl: 1m\nagent:\n  workers: 4\n  runTimeout: 0\n  runMaxCostUsd: 2.50\ntrashRetention: |\n  48h\n", map[string]string{
		"OBSERVEBASE_LOG_LEVEL":     "error",
		"OBSERVEBASE_LOG_FORMAT":    " ",
		"OBSERVEBASE_SESSION_TTL":   "1h",
		"OBSERVEBASE_AGENT_WORKERS": "2",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := []any{cfg.LogLevel.String(), cfg.LogFormat, cfg.SessionTTL, cfg.Agent.Workers, cfg.WorkspaceFromEnv}
	want := []any{"ERROR", config.LogFormatText, time.Hour, 2, map[string]string{"trash_retention": "48h", "agent_run_timeout": "0", "agent_run_max_cost_usd": "2.5"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v\nwant %#v", got, want)
	}
	if v, ok := cfg.Lookup("OBSERVEBASE_AGENT_WORKERS"); !ok || v != "2" {
		t.Errorf("Lookup of a value in both = %q, %v", v, ok)
	}
	if v, ok := cfg.Lookup("OBSERVEBASE_DATABASE_URL"); !ok || v != dbURL {
		t.Errorf("Lookup of a value in the file = %q, %v", v, ok)
	}
}

func TestAnEmptyFileChangesNothing(t *testing.T) {
	t.Parallel()
	vars := map[string]string{"OBSERVEBASE_DATABASE_URL": dbURL}
	want, err := config.Load(lookupOf(vars))
	if err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"", "# nothing yet\n", "---\n", "oidc:\n  # clientId: observebase\nllm:\n"} {
		got, err := loadFile(t, content, vars)
		if err != nil {
			t.Errorf("%q: %v", content, err)
			continue
		}
		got.Lookup, want.Lookup = nil, nil
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %+v\nwant %+v", content, got, want)
		}
	}
}

func TestABadFileStopsTheServerAndNamesThePlace(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, content, want string }{
		{"unknown key", "http:\n  addr: :8080\n  port: 1\n", "line 3 column 3: http.port: unknown key"},
		{"unknown section", "smtp:\n  host: x\n", "line 1 column 1: smtp: unknown key"},
		{"a variable's own name", "OBSERVEBASE_LOG_LEVEL: info\n", "line 1 column 1: OBSERVEBASE_LOG_LEVEL: unknown key"},
		{"an Enterprise variable's own name", "OBSERVEBASE_EE_SEATS: 5\n", "line 1 column 1: OBSERVEBASE_EE_SEATS: unknown key"},
		{"an Enterprise variable as a key", "eeSeats: 5\n", "line 1 column 1: eeSeats: unknown key"},
		{"an Enterprise section", "ee:\n  seats: 5\n", "line 1 column 1: ee: unknown key"},
		{"the file's own setting", "configFile: x\n", "configFile: unknown key"},
		{"duplicate key", "log:\n  level: info\n  level: debug\n", `line 3 column 3: mapping key "level" already defined at [2:3]`},
		{"duplicate section", "log:\n  level: info\nlog:\n  format: text\n", `line 3 column 1: mapping key "log" already defined at [1:1]`},
		{"text", "oidc:\n  clientId: 12\n", "line 2 column 13: oidc.clientId: must be text"},
		{"text as a section", "publicUrl:\n  host: x\n", "publicUrl: must be text"},
		{"a section as text", "oidc: on\n", "line 1 column 7: oidc: must be a section of keys"},
		{"a file of text", "observebase\n", "line 1 column 1: the file: must be a section of keys"},
		{"a key that is no name", "1: 2\n", "the file: has a key that is not a plain name"},
		{"a merge", "log: &log\n  level: info\n", "log: must be a section of keys"},
		{"no value", "log:\n  level:\n", "line 2 column 3: log.level: has no value"},
		{"empty text", "log:\n  level: \"\"\n", "log.level: has no value"},
		{"list", "adminEmails: ada@example.com\n", "line 1 column 14: adminEmails: must be a list"},
		{"empty list", "outbound:\n  domains: []\n", "outbound.domains: must be a list with at least one entry"},
		{"list entry", "adminEmails:\n  - ada@example.com\n  - 5\n", "adminEmails: entry 2 must be text"},
		{"list entry with a comma", "adminEmails: [\"a@example.com,b@example.com\"]\n", "adminEmails: entry 1 must not hold a comma"},
		{"switch", "webhooks: yes\n", "line 1 column 11: webhooks: must be on, off, true or false"},
		{"switch as a list", "mcpSources: []\n", "mcpSources: must be on, off, true or false"},
		{"whole number", "agent:\n  workers: 1.5\n", "line 2 column 12: agent.workers: must be a whole number"},
		{"quoted number", "agent:\n  workers: \"4\"\n", "agent.workers: must be a whole number"},
		{"number", "agent:\n  runMaxCostUsd: lots\n", "agent.runMaxCostUsd: must be a number"},
		{"duration", "sessionTtl: 60\n", "line 1 column 13: sessionTtl: must be a duration"},
		{"duration as a list", "sessionTtl: [1h]\n", "sessionTtl: must be a duration"},
		{"a list the parser gives up on", "provision:\n  datasources: !!binary x\n", "line 2: provision.datasources: cannot parse"},
		{"two documents", "log:\n  level: info\n---\nmetrics: off\n", "multiple YAML documents are not supported"},
		{"broken text", "log: \"\n", "line 1 column 6: could not find end character"},
		{"empty provision list", "provision:\n  datasources:\n", "line 2 column 3: provision.datasources: has no value"},
		{"unknown provision field", "provision:\n  datasources:\n    - uid: a\n      kind: x\n", `provision.datasources: line 4 column 7: unknown field "kind"`},
		{"unknown provision key", "provision:\n  dashboards: []\n", "provision.dashboards: unknown key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := writeFile(t, "observebase.yaml", tc.content)
			_, err := config.Load(lookupOf(map[string]string{"OBSERVEBASE_CONFIG_FILE": path, "OBSERVEBASE_DATABASE_URL": dbURL}))
			if err == nil || !strings.HasPrefix(err.Error(), path+": ") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q in %s", err, tc.want, path)
			}
		})
	}
}

func TestEveryProblemInAFileIsReportedAtOnce(t *testing.T) {
	t.Parallel()
	_, err := loadFile(t, "log:\n  levels: info\nagent:\n  workers: many\n", nil)
	if err == nil || strings.Count(err.Error(), "\n") != 1 {
		t.Errorf("got %v, want two problems", err)
	}
}

func TestAMissingFileStopsTheServer(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "none.yaml")
	for name, err := range map[string]error{
		"Load":     errOf(config.Load(lookupOf(map[string]string{"OBSERVEBASE_CONFIG_FILE": missing, "OBSERVEBASE_DATABASE_URL": dbURL}))),
		"HTTPAddr": errOf(config.HTTPAddr(lookupOf(map[string]string{"OBSERVEBASE_CONFIG_FILE": missing}))),
	} {
		if err == nil || !strings.Contains(err.Error(), "OBSERVEBASE_CONFIG_FILE: cannot read the file") || !strings.Contains(err.Error(), missing) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func errOf[T any](_ T, err error) error { return err }

func TestARefusedValueNamesItsPlaceInTheFile(t *testing.T) {
	t.Parallel()
	_, err := loadFile(t, required+"sessionTtl: 1m\nllm:\n  provider: openai\n", map[string]string{"OBSERVEBASE_LOG_FORMAT": "xml"})
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{
		"observebase.yaml: line 4 sessionTtl: OBSERVEBASE_SESSION_TTL: must be between",
		"observebase.yaml: line 6 llm.provider: OBSERVEBASE_LLM_MODEL is required when OBSERVEBASE_LLM_PROVIDER is openai",
		"\nOBSERVEBASE_LOG_FORMAT: must be json or text",
	} {
		if !strings.Contains("\n"+err.Error(), want) {
			t.Errorf("no %q in\n%v", want, err)
		}
	}
}

func TestNoErrorShowsASecretFromTheFile(t *testing.T) {
	t.Parallel()
	const secret = "hunter2-hunter2"
	keys := config.SettingKeys()
	for _, name := range config.SecretSettings() {
		section, key, nested := strings.Cut(keys[name], ".")
		at, indent := section+":\n  "+key+":", "    "
		if !nested {
			at, indent = section+":", "  "
		}
		for shape, content := range map[string]string{
			"text":           at + " " + secret + "\n",
			"list":           at + "\n" + indent + "- " + secret + "\n",
			"section":        at + "\n" + indent + "value: " + secret + "\n",
			"tagged":         at + " !!str " + secret + "\n",
			"unclosed":       at + " \"" + secret + "\n",
			"second mapping": at + " " + secret + ": x\n",
			"trailing":       at + " 'x' " + secret + "\n",
			"bad escape":     at + " \"\\q" + secret + "\"\n",
			"anchor":         at + " &a " + secret + "\n",
		} {
			_, err := loadFile(t, content, nil)
			if err == nil && shape != "text" {
				t.Errorf("%s as %s: no error", name, shape)
			}
			if err != nil && strings.Contains(err.Error(), secret) {
				t.Errorf("%s as %s shows the secret: %v", name, shape, err)
			}
		}
	}
}

const provisionInline = `provision:
  dir: /etc/observebase/dashboards
  datasources:
    - uid: prom
      type: prometheus
      prometheus:
        url: http://prometheus:9090
        bearerTokenEnv: OBSERVEBASE_PROM_TOKEN
  serviceAccounts: []
  mcpSources:
    - uid: docs
      url: https://docs.example.com/mcp
  modelProviders:
    - uid: vllm
      kind: openai_compatible
      label: vLLM
      baseUrl: http://vllm:8000/v1
`

func TestTheFileHoldsTheProvisioningListsOfTheFirstWorkspace(t *testing.T) {
	t.Parallel()
	path := writeFile(t, "observebase.yaml", required+provisionInline)
	cfg, err := config.Load(lookupOf(map[string]string{"OBSERVEBASE_CONFIG_FILE": path, "OBSERVEBASE_PROM_TOKEN": "tok"}))
	if err != nil {
		t.Fatal(err)
	}
	got := []any{cfg.ProvisionDir, cfg.Datasources[0].Prometheus.BearerToken.Reveal(), cfg.ServiceAccounts != nil, cfg.MCPSources[0].UID, cfg.ModelProviders[0].BaseURL}
	want := []any{"/etc/observebase/dashboards", "tok", true, "docs", "http://vllm:8000/v1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v\nwant %#v", got, want)
	}
	for _, from := range []string{cfg.DatasourcesFile, cfg.ServiceAccountsFile, cfg.MCPSourcesFile, cfg.ModelProvidersFile} {
		if from != path {
			t.Errorf("a list came from %q, want %q", from, path)
		}
	}
}

func TestAProvisioningListIsRefusedWithItsPlace(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, content string
		vars          map[string]string
		want          string
	}{
		{"entry", required + "provision:\n  datasources:\n    - uid: prom\n      type: graphite\n", nil, "observebase.yaml: line 5: provision.datasources: datasources[0].type: must be"},
		{"secret", required + provisionInline, nil, "provision.datasources: datasources[0].prometheus.bearerTokenEnv: OBSERVEBASE_PROM_TOKEN is not set or empty"},
		{"reserved name", required + "provision:\n  mcpSources:\n    - uid: docs\n      url: https://docs.example.com/mcp\n      secretHeader: Authorization\n      secretEnv: OBSERVEBASE_CONFIG_FILE\n", nil, "OBSERVEBASE_CONFIG_FILE is reserved"},
		{"file too", required + "provision:\n  serviceAccounts: []\n", map[string]string{"OBSERVEBASE_SERVICE_ACCOUNTS_FILE": "/etc/accounts.yaml"}, "line 5: provision.serviceAccounts: OBSERVEBASE_SERVICE_ACCOUNTS_FILE is set too; use only one of them"},
		{"agent off", required + "builtinAgent: off\nprovision:\n  modelProviders: []\n", nil, "line 4 builtinAgent: provision.modelProviders: a model providers file needs OBSERVEBASE_BUILTIN_AGENT=on"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := loadFile(t, tc.content, tc.vars); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestTheListenAddressComesFromTheFile(t *testing.T) {
	t.Parallel()
	path := writeFile(t, "observebase.yaml", "publicUrl: "+publicURL+"\n")
	other := writeFile(t, "other.yaml", "http:\n  addr: 127.0.0.1:9000\n")
	bad := writeFile(t, "bad.yaml", "http:\n  addr: 127.0.0.1\n")
	for _, tc := range []struct{ file, addr, want, problem string }{
		{path, "", ":8080", ""},
		{other, "", "127.0.0.1:9000", ""},
		{other, ":7000", ":7000", ""},
		{bad, "", "127.0.0.1", bad + ": line 2 http.addr: OBSERVEBASE_HTTP_ADDR: "},
		{bad + ".gone", ":7000", ":7000", ""},
	} {
		got, err := config.HTTPAddr(lookupOf(map[string]string{"OBSERVEBASE_CONFIG_FILE": tc.file, "OBSERVEBASE_HTTP_ADDR": tc.addr}))
		if got != tc.want || (err == nil) != (tc.problem == "") || (err != nil && !strings.HasPrefix(err.Error(), tc.problem)) {
			t.Errorf("%s with %q: got %q, %v", filepath.Base(tc.file), tc.addr, got, err)
		}
	}
}

func TestAnEditionsCommandReadsTheFileUnderTheEnvironment(t *testing.T) {
	t.Parallel()
	const keySetting = "OBSERVEBASE_EE_AUDIT_KEY_FILE"
	path := writeFile(t, "observebase.yaml", "logLevelTypo: x\n")
	if _, _, err := config.EditionCommand(lookupOf(map[string]string{"OBSERVEBASE_CONFIG_FILE": path})); err == nil || !strings.Contains(err.Error(), "logLevelTypo: unknown key") {
		t.Errorf("a file with an unknown key = %v", err)
	}
	path = writeFile(t, "observebase.yaml", "database:\n  url: postgres://file/observebase\neeAuditKeyFile: /file/key.pem\ndatasourcesFile: /only/on/the/server.yaml\n")
	for _, tc := range []struct {
		name              string
		vars              map[string]string
		database, keyFile string
	}{
		{"only the file", nil, "postgres://file/observebase", "/file/key.pem"},
		{"empty variables", map[string]string{"OBSERVEBASE_DATABASE_URL": "", keySetting: " "}, "postgres://file/observebase", "/file/key.pem"},
		{"one variable", map[string]string{keySetting: "/env/key.pem"}, "postgres://file/observebase", "/env/key.pem"},
		{"both variables", map[string]string{"OBSERVEBASE_DATABASE_URL": "postgres://env/observebase", keySetting: "/env/key.pem"}, "postgres://env/observebase", "/env/key.pem"},
	} {
		database, lookup, err := config.EditionCommand(lookupOf(with(map[string]string{"OBSERVEBASE_CONFIG_FILE": path}, pairsOf(tc.vars)...)))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if keyFile, _ := lookup(keySetting); database != tc.database || keyFile != tc.keyFile {
			t.Errorf("%s: got %q and %q, want %q and %q", tc.name, database, keyFile, tc.database, tc.keyFile)
		}
		if _, ok := lookup("OBSERVEBASE_DATABASE_URL"); ok {
			t.Errorf("%s: the edition's lookup reads a setting of the core", tc.name)
		}
	}
}

func TestTheSettingsFileExampleLoads(t *testing.T) {
	t.Parallel()
	file, err := os.ReadFile("../../reference/settings-file.yaml")
	if err != nil {
		t.Fatal(err)
	}
	secrets := t.TempDir()
	for name, content := range map[string]string{"llm-api-key": "sk-example", "otlp-headers": "X-Team: core", "ci-key": "obk_" + strings.Repeat("a", 43)} {
		if err := os.WriteFile(filepath.Join(secrets, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	example := strings.ReplaceAll(string(file), "/run/secrets", secrets)
	if _, err := loadFile(t, example, map[string]string{
		"OBSERVEBASE_DATABASE_URL":        dbURL,
		"OBSERVEBASE_OIDC_CLIENT_SECRET":  "oidc-secret",
		"OBSERVEBASE_CLICKHOUSE_PASSWORD": "ch-secret",
		"OBSERVEBASE_VLLM_KEY":            "vllm-secret",
		"OBSERVEBASE_DOCS_TOKEN":          "docs-secret",
	}); err != nil {
		t.Errorf("the example does not load: %v", err)
	}
	keys, err := config.KeysOfExample([]byte(example))
	if err != nil {
		t.Fatalf("the example with every key on does not parse: %v", err)
	}
	for name, key := range config.SettingKeys() {
		if !keys[name] {
			t.Errorf("the example has no %s (%s)", key, name)
		}
	}
}
