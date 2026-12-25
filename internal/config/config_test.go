package config_test

import (
	"encoding/base64"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/config"
)

const (
	dbURL     = "postgres://db.internal/observebase"
	publicURL = "https://observebase.example.com"
)

func lookupOf(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

func load(t *testing.T, overrides map[string]string) (config.Config, error) {
	t.Helper()
	vars := map[string]string{
		"OBSERVEBASE_DATABASE_URL": dbURL,
		"OBSERVEBASE_PUBLIC_URL":   publicURL,
	}
	for k, v := range overrides {
		vars[k] = v
	}
	return config.Load(lookupOf(vars))
}

func mustLoad(t *testing.T, overrides map[string]string) config.Config {
	t.Helper()
	cfg, err := load(t, overrides)
	if err != nil {
		t.Fatalf("Load(%v): %v", overrides, err)
	}
	return cfg
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

var signIn = map[string]string{
	"OBSERVEBASE_OIDC_ISSUER_URL":            "https://id.example.com/realms/main",
	"OBSERVEBASE_OIDC_CLIENT_ID":             "observebase",
	"OBSERVEBASE_OIDC_CLIENT_SECRET":         "oidc-secret",
	"OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS": "example.com",
}

func with(base map[string]string, pairs ...string) map[string]string {
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		out[pairs[i]] = pairs[i+1]
	}
	return out
}

func TestDefaults(t *testing.T) {
	t.Parallel()
	cfg := mustLoad(t, nil)
	got := map[string]any{
		"HTTPAddr":              cfg.HTTPAddr,
		"DatabaseURL":           cfg.DatabaseURL,
		"DatabaseDirectURL":     cfg.DatabaseDirectURL,
		"LogLevel":              cfg.LogLevel,
		"LogFormat":             cfg.LogFormat,
		"PublicURL":             cfg.PublicURL.String(),
		"BrowserSignIn":         cfg.BrowserSignIn,
		"SessionTTL":            cfg.SessionTTL,
		"CLISessionTTL":         cfg.CLISessionTTL,
		"Workspace":             cfg.Workspace,
		"WorkspaceFromEnv":      len(cfg.WorkspaceFromEnv),
		"AuditRetention":        cfg.AuditRetention,
		"RunEventsRetention":    cfg.RunEventsRetention,
		"AuditExport":           cfg.AuditExport.Endpoint == nil && cfg.AuditExport.Headers == nil,
		"APIContractCheck":      cfg.APIContractCheck,
		"LLM.Provider":          cfg.LLM.Provider,
		"LLM.Model":             cfg.LLM.Model,
		"LLM.Models":            cfg.LLM.Models,
		"LLM.APIKey":            cfg.LLM.APIKey.IsZero(),
		"LLM.MaxTokens":         cfg.LLM.MaxTokens,
		"LLM.RequestTimeout":    cfg.LLM.RequestTimeout,
		"LLM.IdleTimeout":       cfg.LLM.IdleTimeout,
		"LLM.Effort":            cfg.LLM.Effort,
		"LLM.QuestionEffort":    cfg.LLM.QuestionEffort,
		"LLM.LogProviderErrors": cfg.LLM.LogProviderErrors,
		"Agent":                 cfg.Agent,
		"OutboundDomainsLocked": cfg.OutboundDomainsLocked,
		"TrustedProxies":        len(cfg.TrustedProxies),
		"SecretKey":             cfg.SecretKey.IsZero(),
		"DataDir":               cfg.DataDir,
		"Metrics":               cfg.Metrics,
		"MetricsAddr":           cfg.MetricsAddr,
		"ProvisionDir":          cfg.ProvisionDir,
	}
	want := map[string]any{
		"HTTPAddr":              ":8080",
		"MetricsAddr":           "127.0.0.1:9464",
		"DataDir":               "observebase-data",
		"DatabaseURL":           dbURL,
		"DatabaseDirectURL":     "",
		"LogLevel":              slog.LevelInfo,
		"LogFormat":             config.LogFormatJSON,
		"PublicURL":             publicURL,
		"BrowserSignIn":         false,
		"SessionTTL":            168 * time.Hour,
		"CLISessionTTL":         12 * time.Hour,
		"Workspace":             config.WorkspaceSettings{ActivityRetention: 4320 * time.Hour, TrashRetention: 720 * time.Hour, BuiltinAgent: true, PrivateChatResponders: allPrivateChatResponders, Features: allFeatures},
		"WorkspaceFromEnv":      0,
		"AuditRetention":        time.Duration(0),
		"RunEventsRetention":    4320 * time.Hour,
		"AuditExport":           true,
		"APIContractCheck":      false,
		"LLM.Provider":          "",
		"LLM.Model":             "",
		"LLM.Models":            []string(nil),
		"LLM.APIKey":            true,
		"LLM.MaxTokens":         16000,
		"LLM.RequestTimeout":    10 * time.Minute,
		"LLM.IdleTimeout":       180 * time.Second,
		"LLM.Effort":            "",
		"LLM.QuestionEffort":    "",
		"LLM.LogProviderErrors": false,
		"Agent":                 config.Agent{Workers: 8, InvestigationLoop: true, InvestigationCallsMax: 40, FindingGrounding: "enforce", InvestigationBrief: true},
		"OutboundDomainsLocked": false,
		"TrustedProxies":        0,
		"SecretKey":             true,
		"Metrics":               true,
		"ProvisionDir":          "",
	}
	for name, w := range want {
		if !reflect.DeepEqual(got[name], w) {
			t.Errorf("%s = %#v, want %#v", name, got[name], w)
		}
	}
	if _, ok := cfg.LLM.Prices.Lookup("claude-sonnet-5-5"); !ok {
		t.Error("the built-in price table does not price the default model")
	}
}

func TestAnEditionReadsOnlyItsOwnPrefixAndTheLicenseFile(t *testing.T) {
	t.Parallel()
	vars := map[string]string{"OBSERVEBASE_EE_LICENSE": "k", "OBSERVEBASE_LICENSE_FILE": "/run/license.json", "OBSERVEBASE_DATABASE_URL": dbURL, "OTHER": "x", "OBSERVEBASE_EE": "bare", "observebase_ee_license": "lower"}
	lookup := config.EditionLookup(lookupOf(vars))
	if v, ok := lookup("OBSERVEBASE_EE_LICENSE"); !ok || v != "k" {
		t.Errorf("its own setting = %q, %v", v, ok)
	}
	if v, ok := lookup("OBSERVEBASE_LICENSE_FILE"); !ok || v != "/run/license.json" {
		t.Errorf("the license file = %q, %v", v, ok)
	}
	if _, ok := lookup("OBSERVEBASE_EE_MISSING"); ok {
		t.Error("an unset edition setting was found")
	}
	for _, name := range []string{"OBSERVEBASE_DATABASE_URL", "OTHER", "OBSERVEBASE_EE", "observebase_ee_license"} {
		if v, ok := lookup(name); ok || v != "" {
			t.Errorf("%s = %q, %v", name, v, ok)
		}
	}
}

func TestEveryVariableIsRead(t *testing.T) {
	t.Parallel()
	datasourcesFile := writeFile(t, "datasources.yaml", "datasources:\n  - uid: prom\n    type: prometheus\n    prometheus:\n      url: http://prometheus:9090\n")
	accountsFile := writeFile(t, "service-accounts.yaml", "serviceAccounts: []\n")
	sourcesFile := writeFile(t, "mcp-sources.yaml", "mcpSources:\n  - uid: docs\n    url: https://docs.example.com/mcp\n")
	providersFile := writeFile(t, "model-providers.yaml", "modelProviders:\n  - uid: vllm\n    kind: openai_compatible\n    label: vLLM\n")
	headersFile := writeFile(t, "headers", "X-Team: core\n")
	hexKey := strings.Repeat("ab", 32)
	keyFile := writeFile(t, "llm-key", "  sk-from-file \n")
	prices := writeFile(t, "prices.yaml", "models:\n  house-model:\n    input: 1\n    output: 2\n")
	cases := []struct {
		name string
		vars map[string]string
		read func(config.Config) any
		want any
	}{
		{"http addr", map[string]string{"OBSERVEBASE_HTTP_ADDR": " 127.0.0.1:9090 "}, func(c config.Config) any { return c.HTTPAddr }, "127.0.0.1:9090"},
		{"direct database url", map[string]string{"OBSERVEBASE_DATABASE_DIRECT_URL": "postgres://primary/observebase"}, func(c config.Config) any { return c.DatabaseDirectURL }, "postgres://primary/observebase"},
		{"log level", map[string]string{"OBSERVEBASE_LOG_LEVEL": "debug"}, func(c config.Config) any { return c.LogLevel }, slog.LevelDebug},
		{"log level offset", map[string]string{"OBSERVEBASE_LOG_LEVEL": "WARN+2"}, func(c config.Config) any { return c.LogLevel }, slog.LevelWarn + 2},
		{"log format", map[string]string{"OBSERVEBASE_LOG_FORMAT": "TEXT"}, func(c config.Config) any { return c.LogFormat }, config.LogFormatText},
		{"public url", map[string]string{"OBSERVEBASE_PUBLIC_URL": "HTTP://Observebase.Example.COM:8443/"}, func(c config.Config) any { return c.PublicURL.String() }, "http://observebase.example.com:8443"},
		{"session ttl", map[string]string{"OBSERVEBASE_SESSION_TTL": "5m"}, func(c config.Config) any { return c.SessionTTL }, 5 * time.Minute},
		{"cli session ttl under a short session", map[string]string{"OBSERVEBASE_SESSION_TTL": "1h"}, func(c config.Config) any { return c.CLISessionTTL }, time.Hour},
		{"cli session ttl", map[string]string{"OBSERVEBASE_CLI_SESSION_TTL": "168h"}, func(c config.Config) any { return c.CLISessionTTL }, 168 * time.Hour},
		{"activity retention", map[string]string{"OBSERVEBASE_ACTIVITY_RETENTION": "24h"}, func(c config.Config) any { return c.Workspace.ActivityRetention }, 24 * time.Hour},
		{"trash retention", map[string]string{"OBSERVEBASE_TRASH_RETENTION": "48h"}, func(c config.Config) any { return c.Workspace.TrashRetention }, 48 * time.Hour},
		{"audit retention", map[string]string{"OBSERVEBASE_AUDIT_RETENTION": "87600h"}, func(c config.Config) any { return c.AuditRetention }, 87600 * time.Hour},
		{"run events retention", map[string]string{"OBSERVEBASE_RUN_EVENTS_RETENTION": "24h"}, func(c config.Config) any { return c.RunEventsRetention }, 24 * time.Hour},
		{"audit endpoint", map[string]string{"OBSERVEBASE_AUDIT_OTLP_ENDPOINT": "https://OTLP.example.com/v1/logs"}, func(c config.Config) any { return c.AuditExport.Endpoint.String() }, "https://otlp.example.com/v1/logs"},
		{"contract check", map[string]string{"OBSERVEBASE_API_CONTRACT_CHECK": "true"}, func(c config.Config) any { return c.APIContractCheck }, true},
		{"provider errors", map[string]string{"OBSERVEBASE_LLM_LOG_PROVIDER_ERRORS": "true"}, func(c config.Config) any { return c.LLM.LogProviderErrors }, true},
		{"provision dir", map[string]string{"OBSERVEBASE_PROVISION_DIR": "/etc/observebase"}, func(c config.Config) any { return c.ProvisionDir }, "/etc/observebase"},
		{"metrics addr", map[string]string{"OBSERVEBASE_METRICS_ADDR": ":9100"}, func(c config.Config) any { return c.MetricsAddr }, ":9100"},
		{"metrics off", map[string]string{"OBSERVEBASE_METRICS": "false"}, func(c config.Config) any { return c.Metrics }, false},
		{"built-in agent unset", nil, func(c config.Config) any { return c.BuiltinAgent }, true},
		{"built-in agent on", map[string]string{"OBSERVEBASE_BUILTIN_AGENT": "on"}, func(c config.Config) any { return c.BuiltinAgent }, true},
		{"built-in agent off", map[string]string{"OBSERVEBASE_BUILTIN_AGENT": "off"}, func(c config.Config) any { return c.BuiltinAgent }, false},
		{"built-in agent off reads no llm setting", map[string]string{"OBSERVEBASE_BUILTIN_AGENT": "off", "OBSERVEBASE_LLM_PROVIDER": "anthropic", "OBSERVEBASE_LLM_EFFORT": "bogus", "OBSERVEBASE_LLM_MAX_TOKENS": "1"}, func(c config.Config) any { return c.LLM.Provider }, ""},
		{"secret key hex", map[string]string{"OBSERVEBASE_SECRET_KEY": hexKey}, func(c config.Config) any { return len(c.SecretKey.Reveal()) }, 32},
		{"secret key base64", map[string]string{"OBSERVEBASE_SECRET_KEY": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 33)))}, func(c config.Config) any { return c.SecretKey.Reveal() }, strings.Repeat("k", 33)},
		{"secret key raw url base64", map[string]string{"OBSERVEBASE_SECRET_KEY": base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("\xfb", 32)))}, func(c config.Config) any { return c.SecretKey.Reveal() }, strings.Repeat("\xfb", 32)},
		{"outbound none", map[string]string{"OBSERVEBASE_OUTBOUND_DOMAINS": "NONE"}, func(c config.Config) any { return [2]any{c.OutboundDomainsLocked, len(c.OutboundDomains)} }, [2]any{true, 0}},
		{"outbound list", map[string]string{"OBSERVEBASE_OUTBOUND_DOMAINS": "api.example.com, *.example.org,, API.example.com"}, func(c config.Config) any {
			var out []string
			for _, p := range c.OutboundDomains {
				out = append(out, p.String())
			}
			return [2]any{c.OutboundDomainsLocked, strings.Join(out, " ")}
		}, [2]any{true, "api.example.com *.example.org"}},
		{"outbound proxy unset", nil, func(c config.Config) any { return c.OutboundProxy == nil }, true},
		{"outbound proxy", map[string]string{"OBSERVEBASE_OUTBOUND_PROXY": "http://u:p" + "@proxy.corp:3128"}, func(c config.Config) any {
			return [2]string{c.OutboundProxy.RevealURL(), c.OutboundProxy.Bypass()}
		}, [2]string{"http://u:p" + "@proxy.corp:3128", "private"}},
		{"outbound proxy bypass", map[string]string{"OBSERVEBASE_OUTBOUND_PROXY": "http://proxy.corp:3128", "OBSERVEBASE_OUTBOUND_PROXY_BYPASS": strings.Join([]string{"10.0.0.0/8", "*.example.com"}, ", ")}, func(c config.Config) any { return c.OutboundProxy.Bypass() }, "10.0.0.0/8,*.example.com"},
		{"private networks", map[string]string{"OBSERVEBASE_PRIVATE_NETWORKS": "10.20.0.0/16, 127.0.0.1"}, func(c config.Config) any { return c.PrivateNetworks }, []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16"), netip.MustParsePrefix("127.0.0.1/32")}},
		{"trusted proxies", map[string]string{"OBSERVEBASE_TRUSTED_PROXIES": "10.0.0.7, 10.1.2.3/16,,::ffff:10.2.0.0/112, 2001:db8::1/32, ::ffff:10.3.3.3"}, func(c config.Config) any { return c.TrustedProxies }, []netip.Prefix{
			netip.MustParsePrefix("10.0.0.7/32"), netip.MustParsePrefix("10.1.0.0/16"), netip.MustParsePrefix("10.2.0.0/16"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("10.3.3.3/32"),
		}},
		{"anthropic", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "Anthropic", "OBSERVEBASE_LLM_API_KEY": "sk-env"}, func(c config.Config) any {
			return []any{c.LLM.Provider, c.LLM.Model, c.LLM.Models, c.LLM.APIKey.Reveal(), c.LLM.Effort, c.LLM.QuestionEffort}
		}, []any{"anthropic", "claude-sonnet-5-5", []string{"claude-sonnet-5-5"}, "sk-env", "", "high"}},
		{"anthropic effort and key file", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "anthropic", "OBSERVEBASE_LLM_API_KEY_FILE": keyFile, "OBSERVEBASE_LLM_EFFORT": "MAX"}, func(c config.Config) any {
			return []any{c.LLM.APIKey.Reveal(), c.LLM.Effort, c.LLM.QuestionEffort}
		}, []any{"sk-from-file", "max", "max"}},
		{"openai", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "openai", "OBSERVEBASE_LLM_MODEL": "gpt-x", "OBSERVEBASE_LLM_EFFORT": "minimal", "OBSERVEBASE_LLM_BASE_URL": "https://LLM.example.com/v1"}, func(c config.Config) any {
			return []any{c.LLM.Model, c.LLM.Effort, c.LLM.QuestionEffort, c.LLM.BaseURL.String(), c.LLM.APIKey.IsZero()}
		}, []any{"gpt-x", "minimal", "minimal", "https://llm.example.com/v1", true}},
		{"openai without effort", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "openai", "OBSERVEBASE_LLM_MODEL": "gpt-x"}, func(c config.Config) any { return c.LLM.QuestionEffort }, ""},
		{"replay ignores key file and effort", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "replay", "OBSERVEBASE_LLM_REPLAY_DIR": "/replays", "OBSERVEBASE_LLM_API_KEY_FILE": "/missing", "OBSERVEBASE_LLM_EFFORT": "bogus"}, func(c config.Config) any {
			return []any{c.LLM.ReplayDir, c.LLM.APIKey.IsZero(), c.LLM.Effort, c.LLM.Models}
		}, []any{"/replays", true, "", []string(nil)}},
		{"models", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "openai", "OBSERVEBASE_LLM_MODEL": "m1", "OBSERVEBASE_LLM_MODELS": "m2, m1 ,m3,m2"}, func(c config.Config) any { return c.LLM.Models }, []string{"m1", "m2", "m3"}},
		{"max tokens", map[string]string{"OBSERVEBASE_LLM_MAX_TOKENS": "64000"}, func(c config.Config) any { return c.LLM.MaxTokens }, 64000},
		{"timeouts", map[string]string{"OBSERVEBASE_LLM_REQUEST_TIMEOUT": "0", "OBSERVEBASE_LLM_IDLE_TIMEOUT": "60m"}, func(c config.Config) any { return [2]time.Duration{c.LLM.RequestTimeout, c.LLM.IdleTimeout} }, [2]time.Duration{0, time.Hour}},
		{"prices file", map[string]string{"OBSERVEBASE_LLM_PRICES_FILE": prices}, func(c config.Config) any {
			_, house := c.LLM.Prices.Lookup("house-model")
			_, builtIn := c.LLM.Prices.Lookup("claude-sonnet-5-5")
			return [2]bool{house, builtIn}
		}, [2]bool{true, false}},
		{"agent", map[string]string{
			"OBSERVEBASE_AGENT_RUN_TIMEOUT":         "1m",
			"OBSERVEBASE_AGENT_SESSION_RENEW_KIB":   "32",
			"OBSERVEBASE_AGENT_WORKERS":             "64",
			"OBSERVEBASE_AGENT_INVESTIGATION_CALLS": "50",
			"OBSERVEBASE_AGENT_INVESTIGATION_LOOP":  "false",
			"OBSERVEBASE_AGENT_FINDING_GROUNDING":   "off",
			"OBSERVEBASE_AGENT_INVESTIGATION_BRIEF": "off",
			"OBSERVEBASE_AGENT_RUN_MAX_COST_USD":    "2.5",
			"OBSERVEBASE_AGENT_DAILY_MAX_COST_USD":  "1000000",
			"OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS": "2000",
			"OBSERVEBASE_AGENT_CODE_MODE":           "true",
		}, func(c config.Config) any { return []any{c.Agent, c.Workspace} }, []any{config.Agent{
			SessionRenewBytes: 32 << 10, Workers: 64, InvestigationCalls: 50, InvestigationCallsMax: 50,
			FindingGrounding: "off", CodeMode: true,
		}, config.WorkspaceSettings{
			ActivityRetention: 4320 * time.Hour, TrashRetention: 720 * time.Hour, AgentRunTimeout: time.Minute, AgentRunMaxCostUSD: 2.5, AgentDailyMaxCostUSD: 1000000, AgentRunMaxModelCalls: 2000, BuiltinAgent: true, PrivateChatResponders: allPrivateChatResponders, Features: allFeatures,
		}}},
		{"investigation calls and max", map[string]string{"OBSERVEBASE_AGENT_INVESTIGATION_CALLS": "6", "OBSERVEBASE_AGENT_INVESTIGATION_CALLS_MAX": "60", "OBSERVEBASE_AGENT_INVESTIGATION_BRIEF": "on", "OBSERVEBASE_AGENT_FINDING_GROUNDING": "enforce"}, func(c config.Config) any {
			return []any{c.Agent.InvestigationCalls, c.Agent.InvestigationCallsMax, c.Agent.InvestigationBrief, c.Agent.FindingGrounding}
		}, []any{6, 60, true, "enforce"}},
		{"no limits", map[string]string{"OBSERVEBASE_AGENT_RUN_TIMEOUT": "0", "OBSERVEBASE_AGENT_RUN_MAX_COST_USD": "0"}, func(c config.Config) any { return [2]any{c.Workspace.AgentRunTimeout, c.Workspace.AgentRunMaxCostUSD} }, [2]any{time.Duration(0), 0.0}},
		{"sign-in", with(signIn,
			"OBSERVEBASE_OIDC_INTERNAL_URL", "http://dex:5556",
			"OBSERVEBASE_AUTH_PROVIDER_NAME", "Example",
			"OBSERVEBASE_ADMIN_EMAILS", "ada@example.com,bob@example.com",
			"OBSERVEBASE_OIDC_GROUP_ROLES", "ops=admin, team=a=editor",
		), func(c config.Config) any {
			return []any{c.OIDCIssuerURL, c.OIDCInternalURL.String(), c.OIDCClientID, c.OIDCClientSecret.Reveal(), c.AllowedEmailDomains, c.AuthProviderName, c.AdminEmails, c.OIDCGroupRoles}
		}, []any{
			"https://id.example.com/realms/main", "http://dex:5556", "observebase", "oidc-secret", []string{"example.com"}, "Example", []string{"ada@example.com", "bob@example.com"},
			[]config.GroupRoleSetting{{Group: "ops", Role: "admin"}, {Group: "team=a", Role: "editor"}},
		}},
		{"provisioning files", map[string]string{
			"OBSERVEBASE_DATASOURCES_FILE": datasourcesFile, "OBSERVEBASE_SERVICE_ACCOUNTS_FILE": accountsFile,
			"OBSERVEBASE_MCP_SOURCES_FILE": sourcesFile, "OBSERVEBASE_MODEL_PROVIDERS_FILE": providersFile,
		}, func(c config.Config) any {
			return []any{c.DatasourcesFile, c.Datasources[0].UID, c.ServiceAccountsFile, len(c.ServiceAccounts), c.MCPSourcesFile, c.MCPSources[0].UID, c.ModelProvidersFile, c.ModelProviders[0].UID}
		}, []any{datasourcesFile, "prom", accountsFile, 0, sourcesFile, "docs", providersFile, "vllm"}},
		{"audit headers", map[string]string{"OBSERVEBASE_AUDIT_OTLP_ENDPOINT": "https://otlp.example.com", "OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE": headersFile}, func(c config.Config) any { return c.AuditExport.Headers["X-Team"].Reveal() }, "core"},
		{"private chat responders", map[string]string{"OBSERVEBASE_PRIVATE_CHAT_CONNECTED_AGENTS": "off", "OBSERVEBASE_PRIVATE_CHAT_SERVICE_ACCOUNTS": "off", "OBSERVEBASE_PRIVATE_CHAT_A2A_AGENTS": "off"}, func(c config.Config) any { return c.Workspace.PrivateChatResponders }, config.PrivateChatResponders{}},
		{"features", map[string]string{"OBSERVEBASE_PUBLIC_LINKS": "off", "OBSERVEBASE_MCP_SERVER": "off", "OBSERVEBASE_WEBHOOKS": "off", "OBSERVEBASE_MCP_SOURCES": "off"}, func(c config.Config) any { return c.Workspace.Features }, config.Features{}},
		{"data dir", map[string]string{"OBSERVEBASE_DATA_DIR": "/var/lib/observebase"}, func(c config.Config) any { return c.DataDir }, "/var/lib/observebase"},
		{"license file", map[string]string{"OBSERVEBASE_LICENSE_FILE": "/run/license.json"}, func(c config.Config) any {
			v, _ := config.EditionLookup(c.Lookup)("OBSERVEBASE_LICENSE_FILE")
			return v
		}, "/run/license.json"},
		{"audit key file", map[string]string{"OBSERVEBASE_EE_AUDIT_KEY_FILE": "/run/audit-key.pem"}, func(c config.Config) any {
			v, _ := config.EditionLookup(c.Lookup)("OBSERVEBASE_EE_AUDIT_KEY_FILE")
			return v
		}, "/run/audit-key.pem"},
		{"SAML", map[string]string{
			"OBSERVEBASE_EE_SAML_METADATA_FILE": "/run/idp.xml", "OBSERVEBASE_EE_SAML_KEY_FILE": "/run/saml.pem", "OBSERVEBASE_EE_SAML_LABEL": "Example SSO", "OBSERVEBASE_EE_SAML_ID_ATTRIBUTE": "uid",
			"OBSERVEBASE_EE_SAML_EMAIL_ATTRIBUTE": "mail", "OBSERVEBASE_EE_SAML_NAME_ATTRIBUTE": "cn", "OBSERVEBASE_EE_SAML_GROUPS_ATTRIBUTE": "memberOf",
		}, func(c config.Config) any {
			var read []string
			for _, name := range []string{"METADATA_FILE", "KEY_FILE", "LABEL", "ID_ATTRIBUTE", "EMAIL_ATTRIBUTE", "NAME_ATTRIBUTE", "GROUPS_ATTRIBUTE"} {
				v, _ := config.EditionLookup(c.Lookup)("OBSERVEBASE_EE_SAML_" + name)
				read = append(read, v)
			}
			return read
		}, []string{"/run/idp.xml", "/run/saml.pem", "Example SSO", "uid", "mail", "cn", "memberOf"}},
		{"SCIM", map[string]string{"OBSERVEBASE_EE_SCIM_TOKEN": "0123456789abcdef0123456789abcdef", "OBSERVEBASE_EE_SCIM_SUBJECT": "external_id"}, func(c config.Config) any {
			token, _ := config.EditionLookup(c.Lookup)("OBSERVEBASE_EE_SCIM_TOKEN")
			subject, _ := config.EditionLookup(c.Lookup)("OBSERVEBASE_EE_SCIM_SUBJECT")
			return []string{token, subject}
		}, []string{"0123456789abcdef0123456789abcdef", "external_id"}},
		{"required settings", nil, func(c config.Config) any { return []string{c.DatabaseURL, c.PublicURL.String()} }, []string{dbURL, publicURL}},
	}
	read := map[string]bool{"OBSERVEBASE_DATABASE_URL": true, "OBSERVEBASE_PUBLIC_URL": true}
	for _, tc := range cases {
		for name := range tc.vars {
			read[name] = true
		}
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.read(mustLoad(t, tc.vars)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("from the environment: got %#v, want %#v", got, tc.want)
			}
			inFile := config.SettingsFileText(with(map[string]string{"OBSERVEBASE_DATABASE_URL": dbURL, "OBSERVEBASE_PUBLIC_URL": publicURL}, pairsOf(tc.vars)...))
			cfg, err := loadFile(t, inFile, nil)
			if err != nil {
				t.Fatalf("Load of a file with\n%s: %v", inFile, err)
			}
			if got := tc.read(cfg); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("from the file: got %#v, want %#v", got, tc.want)
			}
		})
	}
	for name, key := range config.SettingKeys() {
		if !read[name] {
			t.Errorf("no case reads %s (%s)", name, key)
		}
	}
}

func pairsOf(vars map[string]string) []string {
	var out []string
	for name, value := range vars {
		out = append(out, name, value)
	}
	return out
}

func TestBrowserSignIn(t *testing.T) {
	t.Parallel()
	cfg := mustLoad(t, with(signIn,
		"OBSERVEBASE_OIDC_INTERNAL_URL", "http://Dex:5556",
		"OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS", "Example.com, example.com,b.example.org",
		"OBSERVEBASE_AUTH_PROVIDER_NAME", strings.Repeat("é", 64),
		"OBSERVEBASE_ADMIN_EMAILS", " Ada@Example.com,,ada@example.com, bob@example.com",
		"OBSERVEBASE_OIDC_GROUP_ROLES", "ops=Admin, team=a=editor ,, readers = viewer, pay=Payments:Admin",
	))
	got := []any{cfg.BrowserSignIn, cfg.OIDCIssuerURL, cfg.OIDCInternalURL.String(), cfg.OIDCClientID, cfg.OIDCClientSecret.Reveal(), cfg.AllowedEmailDomains, cfg.AllowAnyEmailDomain, cfg.AuthProviderName, cfg.AdminEmails, cfg.OIDCGroupRoles}
	want := []any{true, "https://id.example.com/realms/main", "http://dex:5556", "observebase", "oidc-secret", []string{"example.com", "b.example.org"}, false, strings.Repeat("é", 64),
		[]string{"ada@example.com", "bob@example.com"},
		[]config.GroupRoleSetting{{Group: "ops", Role: "admin"}, {Group: "team=a", Role: "editor"}, {Group: "readers", Role: "viewer"}, {Group: "pay", Role: "admin", Workspace: "payments"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v\nwant %#v", got, want)
	}
	anyDomain := mustLoad(t, with(signIn, "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS", "*", "OBSERVEBASE_ADMIN_EMAILS", "ada@example.com"))
	if !anyDomain.AllowAnyEmailDomain || anyDomain.AllowedEmailDomains != nil {
		t.Errorf("* = %v %v", anyDomain.AllowAnyEmailDomain, anyDomain.AllowedEmailDomains)
	}
}

func TestSignInSettingsLoadWithoutOIDCForAnotherWayToSignIn(t *testing.T) {
	t.Parallel()
	cfg := mustLoad(t, map[string]string{"OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS": "example.com", "OBSERVEBASE_ADMIN_EMAILS": "ada@example.com", "OBSERVEBASE_OIDC_GROUP_ROLES": "ops=admin", "OBSERVEBASE_AUTH_PROVIDER_NAME": "Okta"})
	got := []any{cfg.BrowserSignIn, cfg.AllowedEmailDomains, cfg.AdminEmails, cfg.OIDCGroupRoles, cfg.AuthProviderName}
	want := []any{false, []string{"example.com"}, []string{"ada@example.com"}, []config.GroupRoleSetting{{Group: "ops", Role: "admin"}}, "Okta"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v\nwant %#v", got, want)
	}
	unread := "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS, OBSERVEBASE_ADMIN_EMAILS, OBSERVEBASE_OIDC_GROUP_ROLES, OBSERVEBASE_AUTH_PROVIDER_NAME: only browser sign-in reads them; set all of OBSERVEBASE_OIDC_ISSUER_URL, OBSERVEBASE_OIDC_CLIENT_ID, OBSERVEBASE_OIDC_CLIENT_SECRET, or remove them for a server with no identity provider"
	if err := cfg.UnreadSignInSettings(); err == nil || err.Error() != unread {
		t.Errorf("with no way to sign in = %v, want %s", err, unread)
	}
	for name, vars := range map[string]map[string]string{"oidc": signIn, "keys only": nil} {
		if err := mustLoad(t, vars).UnreadSignInSettings(); err != nil {
			t.Errorf("%s = %v", name, err)
		}
	}
}

func TestAuditExportHeaders(t *testing.T) {
	t.Parallel()
	headers := writeFile(t, "headers", "\nAuthorization: Bearer abc:def\n  x-scope-orgid :\ttenant\t1 \n")
	cfg := mustLoad(t, map[string]string{"OBSERVEBASE_AUDIT_OTLP_ENDPOINT": "http://collector:4318/v1/logs", "OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE": headers})
	got := map[string]string{}
	for k, v := range cfg.AuditExport.Headers {
		got[k] = v.Reveal()
	}
	if want := map[string]string{"Authorization": "Bearer abc:def", "X-Scope-Orgid": "tenant\t1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("headers = %v, want %v", got, want)
	}
}

func TestRefusedValues(t *testing.T) {
	t.Parallel()
	emptyKey := writeFile(t, "empty-key", " \n")
	badPrices := writeFile(t, "prices.yaml", "models: {}\n---\nmodels: {}\n")
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	headers := func(content string) string { return writeFile(t, "headers", content) }
	endpoint := "OBSERVEBASE_AUDIT_OTLP_ENDPOINT"
	headersFile := "OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE"
	manyDomains := make([]string, 101)
	manyEmails := make([]string, 101)
	manyRoles := make([]string, 101)
	manyModels := make([]string, 20)
	for i := range manyDomains {
		manyDomains[i] = "d" + strconv.Itoa(i) + ".example.com"
		manyEmails[i] = "u" + strconv.Itoa(i) + "@example.com"
		manyRoles[i] = "g" + strconv.Itoa(i) + "=viewer"
	}
	for i := range manyModels {
		manyModels[i] = "m" + strconv.Itoa(i)
	}
	openai := map[string]string{"OBSERVEBASE_LLM_PROVIDER": "openai", "OBSERVEBASE_LLM_MODEL": "m"}
	cases := []struct {
		name string
		vars map[string]string
		want string
	}{
		{"database url", map[string]string{"OBSERVEBASE_DATABASE_URL": " "}, "OBSERVEBASE_DATABASE_URL is required"},
		{"addr without port", map[string]string{"OBSERVEBASE_HTTP_ADDR": "8080"}, "OBSERVEBASE_HTTP_ADDR: address 8080: missing port in address"},
		{"addr port 0", map[string]string{"OBSERVEBASE_HTTP_ADDR": ":0"}, `OBSERVEBASE_HTTP_ADDR: port must be a number between 1 and 65535, got "0"`},
		{"addr port too high", map[string]string{"OBSERVEBASE_HTTP_ADDR": ":65536"}, `OBSERVEBASE_HTTP_ADDR: port must be a number between 1 and 65535, got "65536"`},
		{"addr named port", map[string]string{"OBSERVEBASE_HTTP_ADDR": ":http"}, `OBSERVEBASE_HTTP_ADDR: port must be a number between 1 and 65535, got "http"`},
		{"log level", map[string]string{"OBSERVEBASE_LOG_LEVEL": "loud"}, `OBSERVEBASE_LOG_LEVEL: slog: level string "loud": unknown name`},
		{"log format", map[string]string{"OBSERVEBASE_LOG_FORMAT": "xml"}, `OBSERVEBASE_LOG_FORMAT: must be json or text, got "xml"`},
		{"public url missing on every address", map[string]string{"OBSERVEBASE_PUBLIC_URL": "", "OBSERVEBASE_HTTP_ADDR": ":8080"}, "OBSERVEBASE_PUBLIC_URL is required unless OBSERVEBASE_HTTP_ADDR is a loopback address such as 127.0.0.1:8080"},
		{"public url scheme", map[string]string{"OBSERVEBASE_PUBLIC_URL": "ftp://observebase.example.com"}, "OBSERVEBASE_PUBLIC_URL: must be an absolute http or https URL"},
		{"public url relative", map[string]string{"OBSERVEBASE_PUBLIC_URL": "observebase.example.com"}, "OBSERVEBASE_PUBLIC_URL: must be an absolute http or https URL"},
		{"public url no hostname", map[string]string{"OBSERVEBASE_PUBLIC_URL": "https://:443"}, "OBSERVEBASE_PUBLIC_URL: must be an absolute http or https URL"},
		{"public url unparsable", map[string]string{"OBSERVEBASE_PUBLIC_URL": "https://exa mple.com/%zz"}, "OBSERVEBASE_PUBLIC_URL: must be an absolute http or https URL"},
		{"public url path", map[string]string{"OBSERVEBASE_PUBLIC_URL": "https://observebase.example.com/app"}, "OBSERVEBASE_PUBLIC_URL: must not have a path"},
		{"public url query", map[string]string{"OBSERVEBASE_PUBLIC_URL": "https://observebase.example.com/?a=1"}, "OBSERVEBASE_PUBLIC_URL: must not have a query, fragment or user info"},
		{"public url empty query", map[string]string{"OBSERVEBASE_PUBLIC_URL": "https://observebase.example.com?"}, "OBSERVEBASE_PUBLIC_URL: must not have a query, fragment or user info"},
		{"public url fragment", map[string]string{"OBSERVEBASE_PUBLIC_URL": "https://observebase.example.com#top"}, "OBSERVEBASE_PUBLIC_URL: must not have a query, fragment or user info"},
		{"public url user", map[string]string{"OBSERVEBASE_PUBLIC_URL": "https://admin@observer.example.com"}, "OBSERVEBASE_PUBLIC_URL: must not have a query, fragment or user info"},
		{"oidc partial", map[string]string{"OBSERVEBASE_OIDC_CLIENT_ID": "x"}, "OBSERVEBASE_OIDC_ISSUER_URL, OBSERVEBASE_OIDC_CLIENT_SECRET: set all of OBSERVEBASE_OIDC_ISSUER_URL, OBSERVEBASE_OIDC_CLIENT_ID, OBSERVEBASE_OIDC_CLIENT_SECRET for browser sign-in, or none of them for a server with no identity provider"},
		{"oidc internal url without oidc", map[string]string{"OBSERVEBASE_OIDC_INTERNAL_URL": "http://dex"}, "OBSERVEBASE_OIDC_INTERNAL_URL: only OIDC sign-in reads it; set all of OBSERVEBASE_OIDC_ISSUER_URL, OBSERVEBASE_OIDC_CLIENT_ID, OBSERVEBASE_OIDC_CLIENT_SECRET, or remove it"},
		{"every account without oidc or an admin", map[string]string{"OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS": "*"}, "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS=* would make whoever signs in first an Admin; set OBSERVEBASE_ADMIN_EMAILS to the addresses of the Admins"},
		{"email domain without oidc", map[string]string{"OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS": "exa mple"}, `OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS: invalid domain "exa mple"`},
		{"oidc issuer", with(signIn, "OBSERVEBASE_OIDC_ISSUER_URL", "id.example.com"), "OBSERVEBASE_OIDC_ISSUER_URL: must be an absolute http or https URL"},
		{"oidc internal url", with(signIn, "OBSERVEBASE_OIDC_INTERNAL_URL", "http://dex:5556/dex"), "OBSERVEBASE_OIDC_INTERNAL_URL: must not have a path"},
		{"email domains required", with(signIn, "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS", ""), "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS is required; list the allowed domains or set it to * to allow every account"},
		{"email domains with *", with(signIn, "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS", "example.com,*"), "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS: * cannot be combined with domains"},
		{"email domain invalid", with(signIn, "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS", "example.com,localhost"), `OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS: invalid domain "localhost"`},
		{"email domains empty", with(signIn, "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS", " , "), "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS: at least one domain is required"},
		{"provider name", with(signIn, "OBSERVEBASE_AUTH_PROVIDER_NAME", strings.Repeat("x", 65)), "OBSERVEBASE_AUTH_PROVIDER_NAME: must be at most 64 characters"},
		{"every domain without an admin", with(signIn, "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS", "*"), "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS=* would make whoever signs in first an Admin; set OBSERVEBASE_ADMIN_EMAILS to the addresses of the Admins"},
		{"every domain with only a group for admins", with(signIn, "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS", "*", "OBSERVEBASE_ADMIN_EMAILS", " , ", "OBSERVEBASE_OIDC_GROUP_ROLES", "ops=admin"), "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS=* would make whoever signs in first an Admin; set OBSERVEBASE_ADMIN_EMAILS to the addresses of the Admins"},
		{"admin email", with(signIn, "OBSERVEBASE_ADMIN_EMAILS", "a@example.com, nobody"), "OBSERVEBASE_ADMIN_EMAILS: entry 2 is not an email address"},
		{"admin email empty local", with(signIn, "OBSERVEBASE_ADMIN_EMAILS", "@example.com"), "OBSERVEBASE_ADMIN_EMAILS: entry 1 is not an email address"},
		{"admin email two ats", with(signIn, "OBSERVEBASE_ADMIN_EMAILS", "a@b@example.com"), "OBSERVEBASE_ADMIN_EMAILS: entry 1 is not an email address"},
		{"admin emails too many", with(signIn, "OBSERVEBASE_ADMIN_EMAILS", strings.Join(manyEmails, ",")), "OBSERVEBASE_ADMIN_EMAILS: at most 100 entries, got 101"},
		{"group role shape", with(signIn, "OBSERVEBASE_OIDC_GROUP_ROLES", "ops"), "OBSERVEBASE_OIDC_GROUP_ROLES: entry 1 must be group=role"},
		{"group name", with(signIn, "OBSERVEBASE_OIDC_GROUP_ROLES", "ok=viewer, =admin"), "OBSERVEBASE_OIDC_GROUP_ROLES: entry 2 needs a group name of 1 to 256 bytes without control characters"},
		{"group name control", with(signIn, "OBSERVEBASE_OIDC_GROUP_ROLES", "a\x01b=admin"), "OBSERVEBASE_OIDC_GROUP_ROLES: entry 1 needs a group name of 1 to 256 bytes without control characters"},
		{"group name long", with(signIn, "OBSERVEBASE_OIDC_GROUP_ROLES", strings.Repeat("g", 257)+"=admin"), "OBSERVEBASE_OIDC_GROUP_ROLES: entry 1 needs a group name of 1 to 256 bytes without control characters"},
		{"group role", with(signIn, "OBSERVEBASE_OIDC_GROUP_ROLES", "ops=Owner"), `OBSERVEBASE_OIDC_GROUP_ROLES: entry 1 has role "owner", want one of admin, editor, commenter, viewer`},
		{"group role workspace", with(signIn, "OBSERVEBASE_OIDC_GROUP_ROLES", "ops=pay--ments:admin"), `OBSERVEBASE_OIDC_GROUP_ROLES: entry 1 names workspace "pay--ments", want lowercase letters, digits and single hyphens`},
		{"group role workspace role", with(signIn, "OBSERVEBASE_OIDC_GROUP_ROLES", "ops=payments:owner"), `OBSERVEBASE_OIDC_GROUP_ROLES: entry 1 has role "owner", want one of admin, editor, commenter, viewer`},
		{"built-in agent", map[string]string{"OBSERVEBASE_BUILTIN_AGENT": "maybe"}, `OBSERVEBASE_BUILTIN_AGENT: must be on or off, got "maybe"`},
		{"group roles too many", with(signIn, "OBSERVEBASE_OIDC_GROUP_ROLES", strings.Join(manyRoles, ",")), "OBSERVEBASE_OIDC_GROUP_ROLES: at most 100 entries, got 101"},
		{"session ttl unit", map[string]string{"OBSERVEBASE_SESSION_TTL": "7d"}, `OBSERVEBASE_SESSION_TTL: time: unknown unit "d" in duration "7d"`},
		{"session ttl short", map[string]string{"OBSERVEBASE_SESSION_TTL": "4m59s"}, `OBSERVEBASE_SESSION_TTL: must be between 5m0s and 720h0m0s, got "4m59s"`},
		{"session ttl long", map[string]string{"OBSERVEBASE_SESSION_TTL": "721h"}, `OBSERVEBASE_SESSION_TTL: must be between 5m0s and 720h0m0s, got "721h"`},
		{"cli session ttl unit", map[string]string{"OBSERVEBASE_CLI_SESSION_TTL": "1d"}, `OBSERVEBASE_CLI_SESSION_TTL: time: unknown unit "d" in duration "1d"`},
		{"cli session ttl short", map[string]string{"OBSERVEBASE_CLI_SESSION_TTL": "1m"}, `OBSERVEBASE_CLI_SESSION_TTL: must be between 5m0s and OBSERVEBASE_SESSION_TTL (168h0m0s), got "1m"`},
		{"cli session ttl past the session", map[string]string{"OBSERVEBASE_SESSION_TTL": "24h", "OBSERVEBASE_CLI_SESSION_TTL": "25h"}, `OBSERVEBASE_CLI_SESSION_TTL: must be between 5m0s and OBSERVEBASE_SESSION_TTL (24h0m0s), got "25h"`},
		{"activity retention", map[string]string{"OBSERVEBASE_ACTIVITY_RETENTION": "23h"}, `OBSERVEBASE_ACTIVITY_RETENTION: must be between 24h0m0s and 87600h0m0s, got "23h"`},
		{"activity retention unparsable", map[string]string{"OBSERVEBASE_ACTIVITY_RETENTION": "forever"}, `OBSERVEBASE_ACTIVITY_RETENTION: time: invalid duration "forever"`},
		{"audit retention", map[string]string{"OBSERVEBASE_AUDIT_RETENTION": "87601h"}, `OBSERVEBASE_AUDIT_RETENTION: must be between 24h0m0s and 87600h0m0s, got "87601h"`},
		{"run events retention", map[string]string{"OBSERVEBASE_RUN_EVENTS_RETENTION": "23h"}, `OBSERVEBASE_RUN_EVENTS_RETENTION: must be between 24h0m0s and 87600h0m0s, got "23h"`},
		{"audit headers without endpoint", map[string]string{headersFile: "/x"}, "OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE requires OBSERVEBASE_AUDIT_OTLP_ENDPOINT"},
		{"audit endpoint", map[string]string{endpoint: "https://otlp.example.com/v1/logs?x=1"}, "OBSERVEBASE_AUDIT_OTLP_ENDPOINT: must not have a query, fragment or user info"},
		{"audit endpoint relative", map[string]string{endpoint: "/v1/logs"}, "OBSERVEBASE_AUDIT_OTLP_ENDPOINT: must be an absolute http or https URL"},
		{"audit headers missing", map[string]string{endpoint: "https://o.example.com", headersFile: missing}, "OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE: cannot read the file: open " + missing + ": no such file or directory"},
		{"audit headers directory", map[string]string{endpoint: "https://o.example.com", headersFile: dir}, "OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE: cannot read the file: read " + dir + ": is a directory"},
		{"audit header shape", map[string]string{endpoint: "https://o.example.com", headersFile: headers("A: 1\nno colon\n")}, "OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE: line 2: must be a header name, a colon and a value"},
		{"audit header name", map[string]string{endpoint: "https://o.example.com", headersFile: headers("Bad Name: 1\n")}, "OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE: line 1: must be a header name, a colon and a value"},
		{"audit header empty value", map[string]string{endpoint: "https://o.example.com", headersFile: headers("A:  \n")}, `OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE: line 1: the value of header "A" is empty or holds a control character`},
		{"audit header control", map[string]string{endpoint: "https://o.example.com", headersFile: headers("A: x\x7fy\n")}, `OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE: line 1: the value of header "A" is empty or holds a control character`},
		{"audit header twice", map[string]string{endpoint: "https://o.example.com", headersFile: headers("x-token: 1\n\nX-Token: 2\n")}, `OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE: line 3: header "X-Token" is already set on line 1`},
		{"audit headers none", map[string]string{endpoint: "https://o.example.com", headersFile: headers("\n\n")}, "OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE: the file has no header"},
		{"audit header too long", map[string]string{endpoint: "https://o.example.com", headersFile: headers("A: " + strings.Repeat("v", 70000) + "\n")}, "OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE: cannot read the file: bufio.Scanner: token too long"},
		{"contract check", map[string]string{"OBSERVEBASE_API_CONTRACT_CHECK": "yes"}, `OBSERVEBASE_API_CONTRACT_CHECK: must be true, false, on or off, got "yes"`},
		{"provider", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "Gemini"}, `OBSERVEBASE_LLM_PROVIDER: must be anthropic, openai or replay, got "gemini"`},
		{"anthropic key", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "anthropic"}, "OBSERVEBASE_LLM_API_KEY or OBSERVEBASE_LLM_API_KEY_FILE is required when OBSERVEBASE_LLM_PROVIDER is anthropic"},
		{"openai model", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "openai"}, "OBSERVEBASE_LLM_MODEL is required when OBSERVEBASE_LLM_PROVIDER is openai"},
		{"replay dir", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "replay"}, "OBSERVEBASE_LLM_REPLAY_DIR is required when OBSERVEBASE_LLM_PROVIDER is replay"},
		{"key and key file", with(openai, "OBSERVEBASE_LLM_API_KEY", "k", "OBSERVEBASE_LLM_API_KEY_FILE", "/k"), "OBSERVEBASE_LLM_API_KEY and OBSERVEBASE_LLM_API_KEY_FILE are mutually exclusive"},
		{"key file missing", with(openai, "OBSERVEBASE_LLM_API_KEY_FILE", missing), "OBSERVEBASE_LLM_API_KEY_FILE: cannot read the file: open " + missing + ": no such file or directory"},
		{"key file empty", with(openai, "OBSERVEBASE_LLM_API_KEY_FILE", emptyKey), "OBSERVEBASE_LLM_API_KEY_FILE: the file is empty"},
		{"base url", map[string]string{"OBSERVEBASE_LLM_BASE_URL": "https://u:p" + "@llm.example.com"}, "OBSERVEBASE_LLM_BASE_URL: must not have a query, fragment or user info"},
		{"base url scheme", map[string]string{"OBSERVEBASE_LLM_BASE_URL": "unix:///run/llm.sock"}, "OBSERVEBASE_LLM_BASE_URL: must be an absolute http or https URL"},
		{"anthropic effort", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "anthropic", "OBSERVEBASE_LLM_API_KEY": "k", "OBSERVEBASE_LLM_EFFORT": "none"}, `OBSERVEBASE_LLM_EFFORT: for provider anthropic must be one of low, medium, high, xhigh, max, got "none"`},
		{"openai effort", with(openai, "OBSERVEBASE_LLM_EFFORT", "max"), `OBSERVEBASE_LLM_EFFORT: for provider openai must be one of none, minimal, low, medium, high, xhigh, got "max"`},
		{"max tokens low", map[string]string{"OBSERVEBASE_LLM_MAX_TOKENS": "1023"}, `OBSERVEBASE_LLM_MAX_TOKENS: must be a number between 1024 and 64000, got "1023"`},
		{"max tokens text", map[string]string{"OBSERVEBASE_LLM_MAX_TOKENS": "many"}, `OBSERVEBASE_LLM_MAX_TOKENS: must be a number between 1024 and 64000, got "many"`},
		{"request timeout short", map[string]string{"OBSERVEBASE_LLM_REQUEST_TIMEOUT": "9s"}, `OBSERVEBASE_LLM_REQUEST_TIMEOUT: must be 0 or between 10s and 1h0m0s, got "9s"`},
		{"idle timeout long", map[string]string{"OBSERVEBASE_LLM_IDLE_TIMEOUT": "61m"}, `OBSERVEBASE_LLM_IDLE_TIMEOUT: must be 0 or between 10s and 1h0m0s, got "61m"`},
		{"idle timeout unparsable", map[string]string{"OBSERVEBASE_LLM_IDLE_TIMEOUT": "3"}, `OBSERVEBASE_LLM_IDLE_TIMEOUT: time: missing unit in duration "3"`},
		{"prices file missing", map[string]string{"OBSERVEBASE_LLM_PRICES_FILE": missing}, "OBSERVEBASE_LLM_PRICES_FILE: open " + missing + ": no such file or directory"},
		{"prices file broken", map[string]string{"OBSERVEBASE_LLM_PRICES_FILE": badPrices}, "OBSERVEBASE_LLM_PRICES_FILE: " + badPrices + ": multiple YAML documents are not supported"},
		{"models without provider", map[string]string{"OBSERVEBASE_LLM_MODELS": "m"}, "OBSERVEBASE_LLM_MODELS needs OBSERVEBASE_LLM_PROVIDER"},
		{"models without model", map[string]string{"OBSERVEBASE_LLM_PROVIDER": "replay", "OBSERVEBASE_LLM_REPLAY_DIR": "/r", "OBSERVEBASE_LLM_MODELS": "m"}, "OBSERVEBASE_LLM_MODELS needs OBSERVEBASE_LLM_MODEL, the default model"},
		{"models empty entry", with(openai, "OBSERVEBASE_LLM_MODELS", "a,,b"), "OBSERVEBASE_LLM_MODELS: a model name is empty"},
		{"models long entry", with(openai, "OBSERVEBASE_LLM_MODELS", strings.Repeat("m", 201)), "OBSERVEBASE_LLM_MODELS: a model name is longer than 200 bytes"},
		{"models space", with(openai, "OBSERVEBASE_LLM_MODELS", "my model"), `OBSERVEBASE_LLM_MODELS: model "my model" holds a space or a character outside printable ASCII`},
		{"models non-ascii", with(openai, "OBSERVEBASE_LLM_MODELS", "modèle"), `OBSERVEBASE_LLM_MODELS: model "modèle" holds a space or a character outside printable ASCII`},
		{"models too many", with(openai, "OBSERVEBASE_LLM_MODELS", strings.Join(manyModels, ",")), "OBSERVEBASE_LLM_MODELS: at most 19 models besides OBSERVEBASE_LLM_MODEL, got 20"},
		{"provider errors", map[string]string{"OBSERVEBASE_LLM_LOG_PROVIDER_ERRORS": "1"}, `OBSERVEBASE_LLM_LOG_PROVIDER_ERRORS: must be true, false, on or off, got "1"`},
		{"run timeout", map[string]string{"OBSERVEBASE_AGENT_RUN_TIMEOUT": "59s"}, `OBSERVEBASE_AGENT_RUN_TIMEOUT: must be 0 or at least 1m0s, got "59s"`},
		{"session renew", map[string]string{"OBSERVEBASE_AGENT_SESSION_RENEW_KIB": "4097"}, `OBSERVEBASE_AGENT_SESSION_RENEW_KIB: must be a number of KiB between 32 and 4096, got "4097"`},
		{"workers zero", map[string]string{"OBSERVEBASE_AGENT_WORKERS": "0"}, `OBSERVEBASE_AGENT_WORKERS: must be a whole number from 1 to 64, got "0"`},
		{"workers text", map[string]string{"OBSERVEBASE_AGENT_WORKERS": "eight"}, `OBSERVEBASE_AGENT_WORKERS: must be a whole number from 1 to 64, got "eight"`},
		{"investigation calls", map[string]string{"OBSERVEBASE_AGENT_INVESTIGATION_CALLS": "5"}, `OBSERVEBASE_AGENT_INVESTIGATION_CALLS: must be a whole number from 6 to 60, got "5"`},
		{"investigation max below calls", map[string]string{"OBSERVEBASE_AGENT_INVESTIGATION_CALLS": "30", "OBSERVEBASE_AGENT_INVESTIGATION_CALLS_MAX": "29"}, `OBSERVEBASE_AGENT_INVESTIGATION_CALLS_MAX: must be a whole number from 30, and not below OBSERVEBASE_AGENT_INVESTIGATION_CALLS, to 60, got "29"`},
		{"investigation max high", map[string]string{"OBSERVEBASE_AGENT_INVESTIGATION_CALLS_MAX": "61"}, `OBSERVEBASE_AGENT_INVESTIGATION_CALLS_MAX: must be a whole number from 6, and not below OBSERVEBASE_AGENT_INVESTIGATION_CALLS, to 60, got "61"`},
		{"investigation loop", map[string]string{"OBSERVEBASE_AGENT_INVESTIGATION_LOOP": "yes"}, `OBSERVEBASE_AGENT_INVESTIGATION_LOOP: must be true, false, on or off, got "yes"`},
		{"grounding unknown", map[string]string{"OBSERVEBASE_AGENT_FINDING_GROUNDING": "strict"}, `OBSERVEBASE_AGENT_FINDING_GROUNDING: must be off or enforce, got "strict"`},
		{"brief", map[string]string{"OBSERVEBASE_AGENT_INVESTIGATION_BRIEF": "On"}, `OBSERVEBASE_AGENT_INVESTIGATION_BRIEF: must be true, false, on or off, got "On"`},
		{"code mode", map[string]string{"OBSERVEBASE_AGENT_CODE_MODE": "enabled"}, `OBSERVEBASE_AGENT_CODE_MODE: must be true, false, on or off, got "enabled"`},
		{"run cost negative", map[string]string{"OBSERVEBASE_AGENT_RUN_MAX_COST_USD": "-1"}, `OBSERVEBASE_AGENT_RUN_MAX_COST_USD: must be a number of US dollars above 0 and at most 10000, or 0 for no limit, got "-1"`},
		{"run cost high", map[string]string{"OBSERVEBASE_AGENT_RUN_MAX_COST_USD": "10000.01"}, `OBSERVEBASE_AGENT_RUN_MAX_COST_USD: must be a number of US dollars above 0 and at most 10000, or 0 for no limit, got "10000.01"`},
		{"run cost nan", map[string]string{"OBSERVEBASE_AGENT_RUN_MAX_COST_USD": "NaN"}, `OBSERVEBASE_AGENT_RUN_MAX_COST_USD: must be a number of US dollars above 0 and at most 10000, or 0 for no limit, got "NaN"`},
		{"daily cost inf", map[string]string{"OBSERVEBASE_AGENT_DAILY_MAX_COST_USD": "+Inf"}, `OBSERVEBASE_AGENT_DAILY_MAX_COST_USD: must be a number of US dollars above 0 and at most 1000000, or 0 for no limit, got "+Inf"`},
		{"daily cost text", map[string]string{"OBSERVEBASE_AGENT_DAILY_MAX_COST_USD": "$5"}, `OBSERVEBASE_AGENT_DAILY_MAX_COST_USD: must be a number of US dollars above 0 and at most 1000000, or 0 for no limit, got "$5"`},
		{"model calls low", map[string]string{"OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS": "19"}, `OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS: must be a whole number from 20 to 2000, got "19"`},
		{"model calls high", map[string]string{"OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS": "2001"}, `OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS: must be a whole number from 20 to 2000, got "2001"`},
		{"outbound pattern", map[string]string{"OBSERVEBASE_OUTBOUND_DOMAINS": "ok.example.com, *.com"}, `OBSERVEBASE_OUTBOUND_DOMAINS: "*.com": a wildcard must sit before a full domain, like *.example.com, not before a top-level name like *.com`},
		{"outbound too many", map[string]string{"OBSERVEBASE_OUTBOUND_DOMAINS": strings.Join(manyDomains, ",")}, "OBSERVEBASE_OUTBOUND_DOMAINS: at most 100 entries, got 101"},
		{"outbound proxy", map[string]string{"OBSERVEBASE_OUTBOUND_PROXY": "https://u:hunter2" + "@proxy.corp"}, "OBSERVEBASE_OUTBOUND_PROXY: must be http://host:port, with an optional user:password@ before the host"},
		{"outbound proxy bypass", map[string]string{"OBSERVEBASE_OUTBOUND_PROXY": "http://proxy.corp:3128", "OBSERVEBASE_OUTBOUND_PROXY_BYPASS": "private, prometheus"}, `OBSERVEBASE_OUTBOUND_PROXY_BYPASS: "prometheus": must be private, an IP address, a CIDR range, or a domain such as example.com or *.example.com`},
		{"outbound proxy bypass alone", map[string]string{"OBSERVEBASE_OUTBOUND_PROXY_BYPASS": "private"}, "OBSERVEBASE_OUTBOUND_PROXY_BYPASS: needs OBSERVEBASE_OUTBOUND_PROXY"},
		{"proxy text", map[string]string{"OBSERVEBASE_TRUSTED_PROXIES": "10.0.0.1, proxy"}, `OBSERVEBASE_TRUSTED_PROXIES: "proxy": not an IP address or a CIDR range`},
		{"proxy zone", map[string]string{"OBSERVEBASE_TRUSTED_PROXIES": "fe80::1%eth0"}, `OBSERVEBASE_TRUSTED_PROXIES: "fe80::1%eth0": not an IP address or a CIDR range`},
		{"proxy zone range", map[string]string{"OBSERVEBASE_TRUSTED_PROXIES": "fe80::1%eth0/64"}, `OBSERVEBASE_TRUSTED_PROXIES: "fe80::1%eth0/64": not an IP address or a CIDR range`},
		{"proxy bits", map[string]string{"OBSERVEBASE_TRUSTED_PROXIES": "10.0.0.0/33"}, `OBSERVEBASE_TRUSTED_PROXIES: "10.0.0.0/33": not an IP address or a CIDR range`},
		{"proxy everything", map[string]string{"OBSERVEBASE_TRUSTED_PROXIES": "0.0.0.0/0"}, `OBSERVEBASE_TRUSTED_PROXIES: "0.0.0.0/0": a range with no network bits would trust every address`},
		{"proxy everything mapped", map[string]string{"OBSERVEBASE_TRUSTED_PROXIES": "::ffff:0.0.0.0/90"}, `OBSERVEBASE_TRUSTED_PROXIES: "::ffff:0.0.0.0/90": a range with no network bits would trust every address`},
		{"secret key short", map[string]string{"OBSERVEBASE_SECRET_KEY": strings.Repeat("ab", 31)}, "OBSERVEBASE_SECRET_KEY: must be at least 32 bytes written as hex or base64"},
		{"secret key text", map[string]string{"OBSERVEBASE_SECRET_KEY": strings.Repeat("not hex! ", 8)}, "OBSERVEBASE_SECRET_KEY: must be at least 32 bytes written as hex or base64"},
		{"metrics addr", map[string]string{"OBSERVEBASE_METRICS_ADDR": "127.0.0.1:0"}, `OBSERVEBASE_METRICS_ADDR: port must be a number between 1 and 65535, got "0"`},
		{"metrics", map[string]string{"OBSERVEBASE_METRICS": "0"}, `OBSERVEBASE_METRICS: must be true, false, on or off, got "0"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := load(t, tc.vars)
			switch {
			case err == nil:
				t.Fatalf("no error, want %q", tc.want)
			case err.Error() != tc.want:
				t.Errorf("err = %q\nwant  %q", err, tc.want)
			}
		})
	}
}

func TestEveryProblemIsReportedAtOnce(t *testing.T) {
	t.Parallel()
	_, err := config.Load(lookupOf(map[string]string{"OBSERVEBASE_HTTP_ADDR": ":8080", "OBSERVEBASE_LOG_FORMAT": "xml", "OBSERVEBASE_METRICS": "no"}))
	want := strings.Join([]string{
		"OBSERVEBASE_DATABASE_URL is required",
		`OBSERVEBASE_LOG_FORMAT: must be json or text, got "xml"`,
		"OBSERVEBASE_PUBLIC_URL is required unless OBSERVEBASE_HTTP_ADDR is a loopback address such as 127.0.0.1:8080",
		`OBSERVEBASE_METRICS: must be true, false, on or off, got "no"`,
	}, "\n")
	if err == nil || err.Error() != want {
		t.Errorf("err = %v\nwant %s", err, want)
	}
}

func TestEverySwitchTakesBothSpellings(t *testing.T) {
	t.Parallel()
	switches := map[string]func(config.Config) bool{
		"OBSERVEBASE_API_CONTRACT_CHECK":        func(c config.Config) bool { return c.APIContractCheck },
		"OBSERVEBASE_LLM_LOG_PROVIDER_ERRORS":   func(c config.Config) bool { return c.LLM.LogProviderErrors },
		"OBSERVEBASE_METRICS":                   func(c config.Config) bool { return c.Metrics },
		"OBSERVEBASE_AGENT_INVESTIGATION_LOOP":  func(c config.Config) bool { return c.Agent.InvestigationLoop },
		"OBSERVEBASE_AGENT_INVESTIGATION_BRIEF": func(c config.Config) bool { return c.Agent.InvestigationBrief },
		"OBSERVEBASE_AGENT_CODE_MODE":           func(c config.Config) bool { return c.Agent.CodeMode },
	}
	spellings := map[string]bool{"true": true, "on": true, "false": false, "off": false}
	for key, read := range switches {
		for value, want := range spellings {
			t.Run(key+"="+value, func(t *testing.T) {
				t.Parallel()
				if got := read(mustLoad(t, map[string]string{key: value})); got != want {
					t.Errorf("got %v, want %v", got, want)
				}
			})
		}
	}
}

func TestHTTPAddrIsReadAlone(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value, want, err string
	}{
		{"", "127.0.0.1:8080", ""},
		{"[::1]:9000", "[::1]:9000", ""},
		{"localhost", "localhost", "OBSERVEBASE_HTTP_ADDR: address localhost: missing port in address"},
	} {
		got, err := config.HTTPAddr(lookupOf(map[string]string{"OBSERVEBASE_HTTP_ADDR": tc.value}))
		if got != tc.want || (err == nil) != (tc.err == "") || (err != nil && err.Error() != tc.err) {
			t.Errorf("HTTPAddr(%q) = %q, %v", tc.value, got, err)
		}
	}
}

func TestEachProviderListsItsOwnEffortsAndReplayTakesAnthropics(t *testing.T) {
	cases := map[string][]string{
		config.LLMProviderAnthropic: {"low", "medium", "high", "xhigh", "max"},
		config.LLMProviderOpenAI:    {"none", "minimal", "low", "medium", "high", "xhigh"},
		config.LLMProviderReplay:    {"low", "medium", "high", "xhigh", "max"},
		"unknown":                   nil,
	}
	for provider, want := range cases {
		if got := config.LLMEfforts(provider); !reflect.DeepEqual(got, want) {
			t.Errorf("LLMEfforts(%q) = %v, want %v", provider, got, want)
		}
	}
	efforts := config.LLMEfforts(config.LLMProviderAnthropic)
	efforts[0] = "changed"
	if got := config.LLMEfforts(config.LLMProviderAnthropic)[0]; got != "low" {
		t.Errorf("a caller changed the provider's list: first effort = %q", got)
	}
}

var allFeatures = config.Features{PublicLinks: true, MCPServer: true, Webhooks: true, MCPSources: true}

var allPrivateChatResponders = config.PrivateChatResponders{ConnectedAgents: true, ServiceAccounts: true, A2AAgents: true}

func TestThePublicURLDefaultsToTheListenAddressOnlyOnLoopback(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ addr, listens, url string }{
		{"", "127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"127.0.0.1:9000", "127.0.0.1:9000", "http://127.0.0.1:9000"},
		{"127.8.0.1:9000", "127.8.0.1:9000", "http://127.8.0.1:9000"},
		{"[::1]:9000", "[::1]:9000", "http://[::1]:9000"},
		{":9000", "", ""},
		{"0.0.0.0:9000", "", ""},
		{"[::]:9000", "", ""},
		{"10.0.0.4:9000", "", ""},
		{"localhost:9000", "", ""},
		{"127.0.0.1.example.com:9000", "", ""},
	} {
		cfg, err := load(t, map[string]string{"OBSERVEBASE_PUBLIC_URL": "", "OBSERVEBASE_HTTP_ADDR": tc.addr})
		if tc.url == "" {
			if err == nil || !strings.Contains(err.Error(), "OBSERVEBASE_PUBLIC_URL is required") {
				t.Errorf("listening on %q with no public URL: err = %v, want it required", tc.addr, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("listening on %q: %v", tc.addr, err)
			continue
		}
		if cfg.HTTPAddr != tc.listens || cfg.PublicURL.String() != tc.url {
			t.Errorf("OBSERVEBASE_HTTP_ADDR=%q listens on %s at %s, want %s at %s", tc.addr, cfg.HTTPAddr, cfg.PublicURL, tc.listens, tc.url)
		}
	}
	if cfg := mustLoad(t, nil); cfg.HTTPAddr != ":8080" {
		t.Errorf("with a public URL the server listens on %s, want every address", cfg.HTTPAddr)
	}
}

func TestTheDataFolderIsTakenAsGiven(t *testing.T) {
	t.Parallel()
	if cfg := mustLoad(t, map[string]string{"OBSERVEBASE_DATA_DIR": " /srv/observebase "}); cfg.DataDir != "/srv/observebase" {
		t.Errorf("DataDir = %q", cfg.DataDir)
	}
}
