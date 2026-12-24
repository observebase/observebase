package config

import (
	"cmp"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/llm/pricing"
	"github.com/observebase/observebase/internal/workspacepath"
)

type LogFormat string

const (
	groundingOff     = "off"
	groundingEnforce = "enforce"

	defaultInvestigationCallsMax = 40
)

const (
	LogFormatJSON LogFormat = "json"
	LogFormatText LogFormat = "text"
)

const ipv4InIPv6Bits = 96

const (
	defaultActivityRetention = 4320 * time.Hour
	minActivityRetention     = 24 * time.Hour
	maxActivityRetention     = 87600 * time.Hour

	defaultTrashRetention = 720 * time.Hour
	minTrashRetention     = 24 * time.Hour
	maxTrashRetention     = 8760 * time.Hour

	minAuditRetention = 24 * time.Hour
	maxAuditRetention = 87600 * time.Hour

	defaultRunEventsRetention = 4320 * time.Hour
	minRunEventsRetention     = 24 * time.Hour
	maxRunEventsRetention     = 87600 * time.Hour
)

const (
	defaultHTTPAddr    = ":8080"
	localHTTPAddr      = "127.0.0.1:8080"
	defaultDataDir     = "observebase-data"
	defaultMetricsAddr = "127.0.0.1:9464"
	defaultSessionTTL  = 168 * time.Hour
	defaultCLITTL      = 12 * time.Hour
	minSessionTTL      = 5 * time.Minute
	maxSessionTTL      = 720 * time.Hour
	maxProviderName    = 64
	allowAnyDomain     = "*"

	outboundDomainsNone = "none"

	defaultOutboundProxyBypass = "private"

	MaxOutboundDomains = 100

	maxAdminEmails    = 100
	maxGroupRoles     = 100
	maxGroupNameBytes = 256

	LLMProviderAnthropic = "anthropic"
	LLMProviderOpenAI    = "openai"
	LLMProviderReplay    = "replay"

	defaultLLMModel          = "claude-sonnet-5-5"
	defaultLLMMaxTokens      = 16000
	maxLLMModels             = 20
	maxLLMModelBytes         = 200
	minLLMMaxTokens          = 1024
	maxLLMMaxTokens          = 64000
	defaultLLMRequestTimeout = 10 * time.Minute
	minLLMRequestTimeout     = 10 * time.Second
	maxLLMRequestTimeout     = 60 * time.Minute
	defaultLLMIdleTimeout    = 180 * time.Second
	minLLMIdleTimeout        = 10 * time.Second
	maxLLMIdleTimeout        = 60 * time.Minute

	defaultAgentRunTimeout = 0
	minAgentRunTimeout     = time.Minute

	minAgentSessionRenewKiB = 32
	maxAgentSessionRenewKiB = 4096
	maxAgentRunCostUSD      = 10000
	maxAgentDailyCostUSD    = 1000000
	minAgentRunModelCalls   = 20
	maxAgentRunModelCalls   = 2000

	defaultAgentWorkers = 8
	minAgentWorkers     = 1
	maxAgentWorkers     = 64

	minAgentInvestigationCalls = 6
	maxAgentInvestigationCalls = 60

	minSecretKeyBytes = 32
)

var instanceRoles = []string{"admin", "editor", "commenter", "viewer"}

const DefaultQuestionEffort = "high"

var llmEfforts = map[string][]string{
	LLMProviderAnthropic: {"low", "medium", "high", "xhigh", "max"},
	LLMProviderOpenAI:    {"none", "minimal", "low", "medium", "high", "xhigh"},
}

func LLMEfforts(provider string) []string {
	if provider == LLMProviderReplay {
		provider = LLMProviderAnthropic
	}
	return slices.Clone(llmEfforts[provider])
}

var emailDomainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

const (
	envHTTPAddr          = "OBSERVEBASE_HTTP_ADDR"
	envDatabaseURL       = "OBSERVEBASE_DATABASE_URL"
	envDatabaseDirectURL = "OBSERVEBASE_DATABASE_DIRECT_URL"
	envLogLevel          = "OBSERVEBASE_LOG_LEVEL"
	envLogFormat         = "OBSERVEBASE_LOG_FORMAT"

	envPublicURL          = "OBSERVEBASE_PUBLIC_URL"
	envOIDCIssuerURL      = "OBSERVEBASE_OIDC_ISSUER_URL"
	envOIDCInternalURL    = "OBSERVEBASE_OIDC_INTERNAL_URL"
	envOIDCClientID       = "OBSERVEBASE_OIDC_CLIENT_ID"
	envOIDCClientSecret   = "OBSERVEBASE_OIDC_CLIENT_SECRET" //nolint:gosec // an environment variable name, not a credential
	envSessionTTL         = "OBSERVEBASE_SESSION_TTL"
	envCLISessionTTL      = "OBSERVEBASE_CLI_SESSION_TTL"
	envActivityRetention  = "OBSERVEBASE_ACTIVITY_RETENTION"
	envTrashRetention     = "OBSERVEBASE_TRASH_RETENTION"
	envAuditRetention     = "OBSERVEBASE_AUDIT_RETENTION"
	envRunEventsRetention = "OBSERVEBASE_RUN_EVENTS_RETENTION"
	envAuditOTLPEndpoint  = "OBSERVEBASE_AUDIT_OTLP_ENDPOINT"
	envAuditOTLPHeaders   = "OBSERVEBASE_AUDIT_OTLP_HEADERS_FILE"
	envAllowedEmailDomain = "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS"
	envAuthProviderName   = "OBSERVEBASE_AUTH_PROVIDER_NAME"

	envDatasourcesFile = "OBSERVEBASE_DATASOURCES_FILE"

	envServiceAccountsFile = "OBSERVEBASE_SERVICE_ACCOUNTS_FILE"

	envMCPSourcesFile     = "OBSERVEBASE_MCP_SOURCES_FILE"
	envModelProvidersFile = "OBSERVEBASE_MODEL_PROVIDERS_FILE"

	envAPIContractCheck = "OBSERVEBASE_API_CONTRACT_CHECK"

	envOutboundDomains     = "OBSERVEBASE_OUTBOUND_DOMAINS"
	envOutboundProxy       = "OBSERVEBASE_OUTBOUND_PROXY"
	envOutboundProxyBypass = "OBSERVEBASE_OUTBOUND_PROXY_BYPASS"
	envPrivateNetworks     = "OBSERVEBASE_PRIVATE_NETWORKS"

	envTrustedProxies = "OBSERVEBASE_TRUSTED_PROXIES"

	envAdminEmails    = "OBSERVEBASE_ADMIN_EMAILS"
	envOIDCGroupRoles = "OBSERVEBASE_OIDC_GROUP_ROLES"

	envLLMProvider       = "OBSERVEBASE_LLM_PROVIDER"
	envLLMModel          = "OBSERVEBASE_LLM_MODEL"
	envLLMModels         = "OBSERVEBASE_LLM_MODELS"
	envLLMAPIKey         = "OBSERVEBASE_LLM_API_KEY"      //nolint:gosec // an environment variable name, not a credential
	envLLMAPIKeyFile     = "OBSERVEBASE_LLM_API_KEY_FILE" //nolint:gosec // an environment variable name, not a credential
	envLLMBaseURL        = "OBSERVEBASE_LLM_BASE_URL"
	envLLMEffort         = "OBSERVEBASE_LLM_EFFORT"
	envLLMMaxTokens      = "OBSERVEBASE_LLM_MAX_TOKENS" //nolint:gosec // an environment variable name, not a credential
	envLLMRequestTimeout = "OBSERVEBASE_LLM_REQUEST_TIMEOUT"
	envLLMIdleTimeout    = "OBSERVEBASE_LLM_IDLE_TIMEOUT"
	envLLMReplayDir      = "OBSERVEBASE_LLM_REPLAY_DIR"

	envLLMLogProviderErrors = "OBSERVEBASE_LLM_LOG_PROVIDER_ERRORS"
	envLLMPricesFile        = "OBSERVEBASE_LLM_PRICES_FILE"

	envAgentRunTimeout         = "OBSERVEBASE_AGENT_RUN_TIMEOUT"
	envAgentSessionRenewKiB    = "OBSERVEBASE_AGENT_SESSION_RENEW_KIB"
	envAgentWorkers            = "OBSERVEBASE_AGENT_WORKERS"
	envAgentInvestigationCalls = "OBSERVEBASE_AGENT_INVESTIGATION_CALLS"
	envAgentInvestigationLoop  = "OBSERVEBASE_AGENT_INVESTIGATION_LOOP"
	envAgentInvestigationMax   = "OBSERVEBASE_AGENT_INVESTIGATION_CALLS_MAX"
	envAgentFindingGrounding   = "OBSERVEBASE_AGENT_FINDING_GROUNDING"
	envAgentInvestigationBrief = "OBSERVEBASE_AGENT_INVESTIGATION_BRIEF"
	envAgentRunMaxCostUSD      = "OBSERVEBASE_AGENT_RUN_MAX_COST_USD"
	envAgentDailyMaxCostUSD    = "OBSERVEBASE_AGENT_DAILY_MAX_COST_USD"
	envAgentRunMaxModelCalls   = "OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS"
	envAgentCodeMode           = "OBSERVEBASE_AGENT_CODE_MODE"

	envPrivateChatConnectedAgents = "OBSERVEBASE_PRIVATE_CHAT_CONNECTED_AGENTS"
	envPrivateChatServiceAccounts = "OBSERVEBASE_PRIVATE_CHAT_SERVICE_ACCOUNTS"
	envPrivateChatA2AAgents       = "OBSERVEBASE_PRIVATE_CHAT_A2A_AGENTS"

	envPublicLinks = "OBSERVEBASE_PUBLIC_LINKS"
	envMCPServer   = "OBSERVEBASE_MCP_SERVER"
	envWebhooks    = "OBSERVEBASE_WEBHOOKS"
	envMCPSources  = "OBSERVEBASE_MCP_SOURCES"

	envBuiltinAgent = "OBSERVEBASE_BUILTIN_AGENT"

	envProvisionDir = "OBSERVEBASE_PROVISION_DIR"
	envMetrics      = "OBSERVEBASE_METRICS"
	envMetricsAddr  = "OBSERVEBASE_METRICS_ADDR"
	envSecretKey    = "OBSERVEBASE_SECRET_KEY" //nolint:gosec // an environment variable name, not a credential
	envDataDir      = "OBSERVEBASE_DATA_DIR"
)

type GroupRoleSetting struct {
	Group     string
	Role      string
	Workspace string
}

type LLM struct {
	Provider       string
	Model          string
	Models         []string
	APIKey         datasource.Secret
	BaseURL        *url.URL
	Effort         string
	QuestionEffort string
	MaxTokens      int
	RequestTimeout time.Duration
	IdleTimeout    time.Duration
	ReplayDir      string
	Prices         pricing.Table

	LogProviderErrors bool
}

type Agent struct {
	SessionRenewBytes  int
	Workers            int
	InvestigationCalls int
	InvestigationLoop  bool

	InvestigationCallsMax int
	FindingGrounding      string
	InvestigationBrief    bool
	CodeMode              bool
}

type Config struct {
	HTTPAddr          string
	DatabaseURL       string
	DatabaseDirectURL string
	LogLevel          slog.Level
	LogFormat         LogFormat

	PublicURL           *url.URL
	BrowserSignIn       bool
	OIDCIssuerURL       string
	OIDCInternalURL     *url.URL
	OIDCClientID        string
	OIDCClientSecret    datasource.Secret
	SessionTTL          time.Duration
	CLISessionTTL       time.Duration
	AuditRetention      time.Duration
	RunEventsRetention  time.Duration
	AuditExport         AuditExport
	AllowedEmailDomains []string
	AllowAnyEmailDomain bool
	AuthProviderName    string
	AdminEmails         []string
	OIDCGroupRoles      []GroupRoleSetting

	unreadSignIn error

	DatasourcesFile string
	Datasources     []Datasource

	ServiceAccountsFile string
	ServiceAccounts     []ServiceAccount

	MCPSourcesFile     string
	MCPSources         []MCPSource
	ModelProvidersFile string
	ModelProviders     []ModelProvider

	APIContractCheck bool
	LLM              LLM
	Agent            Agent

	Workspace        WorkspaceSettings
	WorkspaceFromEnv map[string]string

	OutboundDomainsLocked bool
	OutboundDomains       domains.List
	OutboundProxy         *egress.Proxy
	PrivateNetworks       []netip.Prefix

	TrustedProxies []netip.Prefix

	ProvisionDir string
	Metrics      bool
	MetricsAddr  string
	SecretKey    datasource.Secret
	DataDir      string

	BuiltinAgent bool

	Lookup func(name string) (string, bool)
}

func loadBuiltinAgent(lookup func(string) (string, bool), cfg *Config) []error {
	switch v := get(lookup, envBuiltinAgent); v {
	case "", "on":
		cfg.BuiltinAgent = true
	case "off":
		if cfg.ModelProvidersFile != "" {
			name := envModelProvidersFile
			if get(lookup, name) == "" {
				name = keyProvisionedModelProviders
			}
			return []error{fmt.Errorf("%s: a model providers file needs %s=on", name, envBuiltinAgent)}
		}
	default:
		return []error{fmt.Errorf("%s: must be on or off, got %q", envBuiltinAgent, v)}
	}
	return nil
}

func loadModel(lookup func(string) (string, bool), cfg *Config) []error {
	if !cfg.BuiltinAgent {
		return nil
	}
	errs := loadLLM(lookup, cfg)
	logged, err := loadBool(lookup, envLLMLogProviderErrors, false)
	if err != nil {
		errs = append(errs, err)
	}
	cfg.LLM.LogProviderErrors = logged
	return errs
}

func Load(environment func(string) (string, bool)) (Config, error) {
	file, err := openSettingsFile(environment)
	if err != nil {
		return Config{}, err
	}
	lookup := file.under(environment)
	cfg := Config{Lookup: lookup, LogLevel: slog.LevelInfo, LogFormat: LogFormatJSON, SessionTTL: defaultSessionTTL, RunEventsRetention: defaultRunEventsRetention, Workspace: DefaultWorkspaceSettings()}
	var errs []error

	cfg.HTTPAddr, err = httpAddr(lookup)
	if err != nil {
		errs = append(errs, err)
	}

	cfg.DatabaseURL = get(lookup, envDatabaseURL)
	cfg.DatabaseDirectURL = get(lookup, envDatabaseDirectURL)
	if cfg.DatabaseURL == "" {
		errs = append(errs, fmt.Errorf("%s is required", envDatabaseURL))
	}

	if v := get(lookup, envLogLevel); v != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", envLogLevel, err))
		}
	}

	if v := get(lookup, envLogFormat); v != "" {
		switch format := LogFormat(strings.ToLower(v)); format {
		case LogFormatJSON, LogFormatText:
			cfg.LogFormat = format
		default:
			errs = append(errs, fmt.Errorf("%s: must be json or text, got %q", envLogFormat, v))
		}
	}

	errs = append(errs, loadURLs(lookup, &cfg)...)
	errs = append(errs, loadOIDC(lookup, &cfg)...)
	errs = append(errs, loadSessionTTL(lookup, &cfg)...)
	errs = append(errs, loadAuditRetention(lookup, &cfg)...)
	errs = append(errs, loadRunEventsRetention(lookup, &cfg)...)
	errs = append(errs, loadWorkspaceSettings(lookup, &cfg)...)
	errs = append(errs, loadAuditExport(lookup, &cfg)...)
	errs = append(errs, loadEmailDomains(lookup, &cfg)...)
	errs = append(errs, loadProviderName(lookup, &cfg)...)
	errs = append(errs, loadAdminEmails(lookup, &cfg)...)
	errs = append(errs, loadGroupRoles(lookup, &cfg)...)

	errs = append(errs, loadProvisionFiles(lookup, file, &cfg)...)

	cfg.APIContractCheck, err = loadBool(lookup, envAPIContractCheck, false)
	if err != nil {
		errs = append(errs, err)
	}
	errs = append(errs, loadBuiltinAgent(lookup, &cfg)...)
	errs = append(errs, loadModel(lookup, &cfg)...)
	errs = append(errs, loadAgent(lookup, &cfg)...)
	cfg.Agent.InvestigationLoop, err = loadBool(lookup, envAgentInvestigationLoop, true)
	if err != nil {
		errs = append(errs, err)
	}
	errs = append(errs, loadOutboundDomains(lookup, &cfg)...)
	errs = append(errs, loadOutboundProxy(lookup, &cfg)...)
	cfg.PrivateNetworks, err = loadNetworks(lookup, envPrivateNetworks)
	errs = append(errs, err)
	cfg.TrustedProxies, err = loadNetworks(lookup, envTrustedProxies)
	errs = append(errs, err)
	errs = append(errs, loadSecretKey(lookup, &cfg)...)
	cfg.DataDir = cmp.Or(get(lookup, envDataDir), defaultDataDir)

	cfg.ProvisionDir = get(lookup, envProvisionDir)
	cfg.Metrics, err = loadBool(lookup, envMetrics, true)
	if err != nil {
		errs = append(errs, err)
	}
	cfg.MetricsAddr, err = listenAddr(lookup, envMetricsAddr, defaultMetricsAddr)
	if err != nil {
		errs = append(errs, err)
	}

	cfg.unreadSignIn = file.locate([]error{cfg.unreadSignIn})
	return cfg, file.locate(errs)
}

func loadProvisionFiles(lookup func(string) (string, bool), file settingsFile, cfg *Config) []error {
	var datasources, accounts, sources, providers error
	inline := file.provision
	cfg.DatasourcesFile, cfg.Datasources, datasources = provisioned(lookup, file, envDatasourcesFile, keyProvisionedDatasources, loadDatasources, inline.datasourcesFile.convert)
	cfg.ServiceAccountsFile, cfg.ServiceAccounts, accounts = provisioned(lookup, file, envServiceAccountsFile, keyProvisionedServiceAccounts, loadServiceAccounts, inline.serviceAccountsFile.convert)
	cfg.MCPSourcesFile, cfg.MCPSources, sources = provisioned(lookup, file, envMCPSourcesFile, keyProvisionedMCPSources, loadMCPSources, inline.mcpSourcesFile.convert)
	cfg.ModelProvidersFile, cfg.ModelProviders, providers = provisioned(lookup, file, envModelProvidersFile, keyProvisionedModelProviders, loadModelProviders, inline.modelProvidersFile.convert)
	return []error{datasources, accounts, sources, providers}
}

func loadURLs(lookup func(string) (string, bool), cfg *Config) []error {
	var errs []error

	v := get(lookup, envPublicURL)
	if v == "" && listensOnLoopback(cfg.HTTPAddr) {
		v = "http://" + cfg.HTTPAddr
	}
	if v == "" {
		errs = append(errs, fmt.Errorf("%s is required unless %s is a loopback address such as %s", envPublicURL, envHTTPAddr, localHTTPAddr))
	} else if u, err := parseBaseURL(v); err != nil {
		errs = append(errs, fmt.Errorf("%s: %w", envPublicURL, err))
	} else {
		cfg.PublicURL = u
	}

	return errs
}

var oidcSettings = []string{envOIDCIssuerURL, envOIDCClientID, envOIDCClientSecret}

func loadOIDC(lookup func(string) (string, bool), cfg *Config) []error {
	var missing []string
	for _, name := range oidcSettings {
		if get(lookup, name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) == len(oidcSettings) {
		var signInOnly []string
		for _, name := range []string{envAllowedEmailDomain, envAdminEmails, envOIDCGroupRoles, envAuthProviderName} {
			if get(lookup, name) != "" {
				signInOnly = append(signInOnly, name)
			}
		}
		if len(signInOnly) > 0 {
			cfg.unreadSignIn = fmt.Errorf("%s: only browser sign-in reads them; set all of %s, or remove them for a server with no identity provider", strings.Join(signInOnly, ", "), strings.Join(oidcSettings, ", "))
		}
		if get(lookup, envOIDCInternalURL) != "" {
			return []error{fmt.Errorf("%s: only OIDC sign-in reads it; set all of %s, or remove it", envOIDCInternalURL, strings.Join(oidcSettings, ", "))}
		}
		return nil
	}
	if len(missing) > 0 {
		return []error{fmt.Errorf("%s: set all of %s for browser sign-in, or none of them for a server with no identity provider", strings.Join(missing, ", "), strings.Join(oidcSettings, ", "))}
	}

	var errs []error
	issuer := get(lookup, envOIDCIssuerURL)
	if u, err := url.Parse(issuer); err != nil || !isAbsoluteHTTP(u) {
		errs = append(errs, fmt.Errorf("%s: must be an absolute http or https URL", envOIDCIssuerURL))
	} else {
		cfg.OIDCIssuerURL = issuer
	}
	if v := get(lookup, envOIDCInternalURL); v != "" {
		if u, err := parseBaseURL(v); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", envOIDCInternalURL, err))
		} else {
			cfg.OIDCInternalURL = u
		}
	}
	cfg.OIDCClientID = get(lookup, envOIDCClientID)
	cfg.OIDCClientSecret = datasource.NewSecret(get(lookup, envOIDCClientSecret))
	cfg.BrowserSignIn = true
	return errs
}

func (c Config) UnreadSignInSettings() error { return c.unreadSignIn }

func loadSessionTTL(lookup func(string) (string, bool), cfg *Config) []error {
	var errs []error

	if v := get(lookup, envSessionTTL); v != "" {
		ttl, err := time.ParseDuration(v)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("%s: %w", envSessionTTL, err))
		case ttl < minSessionTTL || ttl > maxSessionTTL:
			errs = append(errs, fmt.Errorf("%s: must be between %s and %s, got %q", envSessionTTL, minSessionTTL, maxSessionTTL, v))
		default:
			cfg.SessionTTL = ttl
		}
	}

	cfg.CLISessionTTL = min(defaultCLITTL, cfg.SessionTTL)
	if v := get(lookup, envCLISessionTTL); v != "" {
		ttl, err := time.ParseDuration(v)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("%s: %w", envCLISessionTTL, err))
		case ttl < minSessionTTL || ttl > cfg.SessionTTL:
			errs = append(errs, fmt.Errorf("%s: must be between %s and %s (%s), got %q", envCLISessionTTL, minSessionTTL, envSessionTTL, cfg.SessionTTL, v))
		default:
			cfg.CLISessionTTL = ttl
		}
	}

	return errs
}

func loadAuditRetention(lookup func(string) (string, bool), cfg *Config) []error {
	v := get(lookup, envAuditRetention)
	if v == "" {
		return nil
	}
	retention, err := parseRetention(envAuditRetention, v, minAuditRetention, maxAuditRetention)
	if err != nil {
		return []error{err}
	}
	cfg.AuditRetention = retention
	return nil
}

func loadRunEventsRetention(lookup func(string) (string, bool), cfg *Config) []error {
	v := get(lookup, envRunEventsRetention)
	if v == "" {
		return nil
	}
	retention, err := parseRetention(envRunEventsRetention, v, minRunEventsRetention, maxRunEventsRetention)
	if err != nil {
		return []error{err}
	}
	cfg.RunEventsRetention = retention
	return nil
}

func parseRetention(name, v string, lowest, highest time.Duration) (time.Duration, error) {
	retention, err := time.ParseDuration(v)
	switch {
	case err != nil:
		return 0, fmt.Errorf("%s: %w", name, err)
	case retention < lowest || retention > highest:
		return 0, fmt.Errorf("%s: must be between %s and %s, got %q", name, lowest, highest, v)
	}
	return retention, nil
}

func loadEmailDomains(lookup func(string) (string, bool), cfg *Config) []error {
	v := get(lookup, envAllowedEmailDomain)
	switch {
	case v == "" && cfg.BrowserSignIn:
		return []error{fmt.Errorf("%s is required; list the allowed domains or set it to %s to allow every account", envAllowedEmailDomain, allowAnyDomain)}
	case v == "":
		return nil
	case v == allowAnyDomain:
		cfg.AllowAnyEmailDomain = true
		return nil
	}
	domains, err := parseEmailDomains(v)
	if err != nil {
		return []error{err}
	}
	cfg.AllowedEmailDomains = domains
	return nil
}

func loadOutboundDomains(lookup func(string) (string, bool), cfg *Config) []error {
	v := get(lookup, envOutboundDomains)
	if v == "" {
		return nil
	}
	cfg.OutboundDomainsLocked = true
	if strings.EqualFold(v, outboundDomainsNone) {
		return nil
	}
	var errs []error
	seen := map[string]bool{}
	for _, item := range strings.Split(v, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		pattern, err := domains.ParsePattern(item)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %q: %w", envOutboundDomains, item, err))
			continue
		}
		if !seen[pattern.String()] {
			seen[pattern.String()] = true
			cfg.OutboundDomains = append(cfg.OutboundDomains, pattern)
		}
	}
	if len(cfg.OutboundDomains) > MaxOutboundDomains {
		errs = append(errs, fmt.Errorf("%s: at most %d entries, got %d", envOutboundDomains, MaxOutboundDomains, len(cfg.OutboundDomains)))
	}
	return errs
}

func loadOutboundProxy(lookup func(string) (string, bool), cfg *Config) []error {
	address, bypass := get(lookup, envOutboundProxy), get(lookup, envOutboundProxyBypass)
	if address == "" {
		if bypass != "" {
			return []error{fmt.Errorf("%s: needs %s", envOutboundProxyBypass, envOutboundProxy)}
		}
		return nil
	}
	proxy, err := egress.ParseProxy(address, cmp.Or(bypass, defaultOutboundProxyBypass))
	switch {
	case errors.Is(err, egress.ErrProxyBypass):
		return []error{fmt.Errorf("%s: %w", envOutboundProxyBypass, err)}
	case err != nil:
		return []error{fmt.Errorf("%s: %w", envOutboundProxy, err)}
	}
	cfg.OutboundProxy = proxy
	return nil
}

func loadNetworks(lookup func(string) (string, bool), name string) ([]netip.Prefix, error) {
	var errs []error
	var networks []netip.Prefix
	for _, item := range strings.Split(get(lookup, name), ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		prefix, err := parseNetwork(item)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %q: %w", name, item, err))
			continue
		}
		networks = append(networks, prefix)
	}
	return networks, errors.Join(errs...)
}

func parseNetwork(item string) (netip.Prefix, error) {
	errNotAddress := errors.New("not an IP address or a CIDR range")
	if !strings.Contains(item, "/") {
		addr, err := netip.ParseAddr(item)
		if err != nil || addr.Zone() != "" {
			return netip.Prefix{}, errNotAddress
		}
		addr = addr.Unmap()
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(item)
	if err != nil || prefix.Addr().Zone() != "" {
		return netip.Prefix{}, errNotAddress
	}
	bits := prefix.Bits()
	if prefix.Addr().Is4In6() {
		bits -= ipv4InIPv6Bits
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), max(bits, 0))
	}
	if bits <= 0 {
		return netip.Prefix{}, errors.New("a range with no network bits would trust every address")
	}
	return prefix.Masked(), nil
}

func loadSecretKey(lookup func(string) (string, bool), cfg *Config) []error {
	v := get(lookup, envSecretKey)
	if v == "" {
		return nil
	}
	key, ok := decodeSecretKey(v)
	if !ok || len(key) < minSecretKeyBytes {
		return []error{fmt.Errorf("%s: must be at least %d bytes written as hex or base64", envSecretKey, minSecretKeyBytes)}
	}
	cfg.SecretKey = datasource.NewSecret(string(key))
	return nil
}

func decodeSecretKey(v string) ([]byte, bool) {
	if key, err := hex.DecodeString(v); err == nil {
		return key, true
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if key, err := enc.DecodeString(v); err == nil {
			return key, true
		}
	}
	return nil, false
}

func loadProviderName(lookup func(string) (string, bool), cfg *Config) []error {
	name := get(lookup, envAuthProviderName)
	if utf8.RuneCountInString(name) > maxProviderName {
		return []error{fmt.Errorf("%s: must be at most %d characters", envAuthProviderName, maxProviderName)}
	}
	cfg.AuthProviderName = name

	return nil
}

func loadAdminEmails(lookup func(string) (string, bool), cfg *Config) []error {
	var errs []error
	for i, item := range strings.Split(get(lookup, envAdminEmails), ",") {
		email := strings.ToLower(strings.TrimSpace(item))
		if email == "" {
			continue
		}
		local, domain, found := strings.Cut(email, "@")
		if !found || local == "" || domain == "" || strings.Contains(domain, "@") {
			errs = append(errs, fmt.Errorf("%s: entry %d is not an email address", envAdminEmails, i+1))
			continue
		}
		if !slices.Contains(cfg.AdminEmails, email) {
			cfg.AdminEmails = append(cfg.AdminEmails, email)
		}
	}
	if cfg.AllowAnyEmailDomain && len(cfg.AdminEmails) == 0 {
		errs = append(errs, fmt.Errorf("%s=%s would make whoever signs in first an Admin; set %s to the addresses of the Admins", envAllowedEmailDomain, allowAnyDomain, envAdminEmails))
	}
	if len(cfg.AdminEmails) > maxAdminEmails {
		errs = append(errs, fmt.Errorf("%s: at most %d entries, got %d", envAdminEmails, maxAdminEmails, len(cfg.AdminEmails)))
	}
	return errs
}

func loadGroupRoles(lookup func(string) (string, bool), cfg *Config) []error {
	var errs []error
	entries := 0
	for i, item := range strings.Split(get(lookup, envOIDCGroupRoles), ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		entries++
		cut := strings.LastIndex(item, "=")
		if cut < 0 {
			errs = append(errs, fmt.Errorf("%s: entry %d must be group=role", envOIDCGroupRoles, i+1))
			continue
		}
		group, role := strings.TrimSpace(item[:cut]), strings.ToLower(strings.TrimSpace(item[cut+1:]))

		if len(group) < 1 || len(group) > maxGroupNameBytes || strings.ContainsFunc(group, unicode.IsControl) {
			errs = append(errs, fmt.Errorf("%s: entry %d needs a group name of 1 to %d bytes without control characters", envOIDCGroupRoles, i+1, maxGroupNameBytes))
			continue
		}
		slug, role, scoped := strings.Cut(role, ":")
		if !scoped {
			slug, role = "", slug
		}
		if scoped && !workspacepath.ValidSlug(slug) {
			errs = append(errs, fmt.Errorf("%s: entry %d names workspace %q, want lowercase letters, digits and single hyphens", envOIDCGroupRoles, i+1, slug))
			continue
		}
		if !slices.Contains(instanceRoles, role) {
			errs = append(errs, fmt.Errorf("%s: entry %d has role %q, want one of %s", envOIDCGroupRoles, i+1, role, strings.Join(instanceRoles, ", ")))
			continue
		}
		cfg.OIDCGroupRoles = append(cfg.OIDCGroupRoles, GroupRoleSetting{Group: group, Role: role, Workspace: slug})
	}
	if entries > maxGroupRoles {
		errs = append(errs, fmt.Errorf("%s: at most %d entries, got %d", envOIDCGroupRoles, maxGroupRoles, entries))
	}
	return errs
}

func loadLLM(lookup func(string) (string, bool), cfg *Config) []error {
	llm := LLM{
		MaxTokens:      defaultLLMMaxTokens,
		RequestTimeout: defaultLLMRequestTimeout,
		IdleTimeout:    defaultLLMIdleTimeout,
		Model:          get(lookup, envLLMModel),
		ReplayDir:      get(lookup, envLLMReplayDir),
	}
	var errs []error

	switch provider := strings.ToLower(get(lookup, envLLMProvider)); provider {
	case "", LLMProviderAnthropic, LLMProviderOpenAI, LLMProviderReplay:
		llm.Provider = provider
	default:
		errs = append(errs, fmt.Errorf("%s: must be %s, %s or %s, got %q", envLLMProvider, LLMProviderAnthropic, LLMProviderOpenAI, LLMProviderReplay, provider))
	}

	key, err := loadLLMAPIKey(lookup, llm.Provider)
	if err != nil {
		errs = append(errs, err)
	}
	llm.APIKey = datasource.NewSecret(key)

	if v := get(lookup, envLLMBaseURL); v != "" {
		if u, err := parseURLWithPath(v); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", envLLMBaseURL, err))
		} else {
			llm.BaseURL = u
		}
	}

	if err := loadEffort(lookup, &llm); err != nil {
		errs = append(errs, err)
	}

	if v := get(lookup, envLLMMaxTokens); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < minLLMMaxTokens || n > maxLLMMaxTokens {
			errs = append(errs, fmt.Errorf("%s: must be a number between %d and %d, got %q", envLLMMaxTokens, minLLMMaxTokens, maxLLMMaxTokens, v))
		} else {
			llm.MaxTokens = n
		}
	}

	timeout, err := loadTimeout(lookup, envLLMRequestTimeout, defaultLLMRequestTimeout, minLLMRequestTimeout, maxLLMRequestTimeout)
	if err != nil {
		errs = append(errs, err)
	}
	llm.RequestTimeout = timeout

	idle, err := loadTimeout(lookup, envLLMIdleTimeout, defaultLLMIdleTimeout, minLLMIdleTimeout, maxLLMIdleTimeout)
	if err != nil {
		errs = append(errs, err)
	}
	llm.IdleTimeout = idle

	prices, err := loadPrices(lookup)
	if err != nil {
		errs = append(errs, err)
	}
	llm.Prices = prices

	errs = append(errs, requireLLMSettings(&llm)...)
	models, err := loadModels(lookup, llm)
	if err != nil {
		errs = append(errs, err)
	}
	llm.Models = models
	cfg.LLM = llm
	return errs
}

func loadModels(lookup func(string) (string, bool), llm LLM) ([]string, error) {
	v := get(lookup, envLLMModels)
	switch {
	case v == "" && (llm.Provider == "" || llm.Model == ""):
		return nil, nil
	case v == "":
		return []string{llm.Model}, nil
	case llm.Provider == "":
		return nil, fmt.Errorf("%s needs %s", envLLMModels, envLLMProvider)
	case llm.Model == "":
		return nil, fmt.Errorf("%s needs %s, the default model", envLLMModels, envLLMModel)
	}
	models := []string{llm.Model}
	for _, name := range strings.Split(v, ",") {
		name = strings.TrimSpace(name)
		if err := checkModelName(name); err != nil {
			return nil, fmt.Errorf("%s: %w", envLLMModels, err)
		}
		if !slices.Contains(models, name) {
			models = append(models, name)
		}
	}
	if len(models) > maxLLMModels {
		return nil, fmt.Errorf("%s: at most %d models besides %s, got %d", envLLMModels, maxLLMModels-1, envLLMModel, len(models)-1)
	}
	return models, nil
}

func checkModelName(name string) error {
	switch {
	case name == "":
		return errors.New("a model name is empty")
	case len(name) > maxLLMModelBytes:
		return fmt.Errorf("a model name is longer than %d bytes", maxLLMModelBytes)
	case strings.IndexFunc(name, func(r rune) bool { return r <= ' ' || r == 0x7f || r > '~' }) >= 0:
		return fmt.Errorf("model %q holds a space or a character outside printable ASCII", name)
	}
	return nil
}

func loadPrices(lookup func(string) (string, bool)) (pricing.Table, error) {
	path := get(lookup, envLLMPricesFile)
	if path == "" {
		return pricing.Default(), nil
	}
	table, err := pricing.Load(path)
	if err != nil {
		return pricing.Default(), fmt.Errorf("%s: %w", envLLMPricesFile, err)
	}
	return table, nil
}

func loadAgent(lookup func(string) (string, bool), cfg *Config) []error {
	var errs []error
	if v := get(lookup, envAgentSessionRenewKiB); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < minAgentSessionRenewKiB || n > maxAgentSessionRenewKiB {
			errs = append(errs, fmt.Errorf("%s: must be a number of KiB between %d and %d, got %q", envAgentSessionRenewKiB, minAgentSessionRenewKiB, maxAgentSessionRenewKiB, v))
		} else {
			cfg.Agent.SessionRenewBytes = n << 10
		}
	}
	cfg.Agent.Workers = defaultAgentWorkers
	if v := get(lookup, envAgentWorkers); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < minAgentWorkers || n > maxAgentWorkers {
			errs = append(errs, fmt.Errorf("%s: must be a whole number from %d to %d, got %q", envAgentWorkers, minAgentWorkers, maxAgentWorkers, v))
		} else {
			cfg.Agent.Workers = n
		}
	}
	errs = append(errs, loadInvestigationCalls(lookup, cfg)...)
	mode, err := groundingMode(get(lookup, envAgentFindingGrounding))
	if err != nil {
		errs = append(errs, fmt.Errorf("%s: %w", envAgentFindingGrounding, err))
	}
	cfg.Agent.FindingGrounding = mode
	if cfg.Agent.InvestigationBrief, err = loadBool(lookup, envAgentInvestigationBrief, true); err != nil {
		errs = append(errs, err)
	}
	if cfg.Agent.CodeMode, err = loadBool(lookup, envAgentCodeMode, false); err != nil {
		errs = append(errs, err)
	}
	return errs
}

func groundingMode(raw string) (string, error) {
	switch raw {
	case "":
		return groundingEnforce, nil
	case groundingOff, groundingEnforce:
		return raw, nil
	}
	return groundingOff, fmt.Errorf("must be off or enforce, got %q", raw)
}

func loadInvestigationCalls(lookup func(string) (string, bool), cfg *Config) []error {
	var errs []error
	if v := get(lookup, envAgentInvestigationCalls); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < minAgentInvestigationCalls || n > maxAgentInvestigationCalls {
			errs = append(errs, fmt.Errorf("%s: must be a whole number from %d to %d, got %q", envAgentInvestigationCalls, minAgentInvestigationCalls, maxAgentInvestigationCalls, v))
		} else {
			cfg.Agent.InvestigationCalls = n
		}
	}
	cfg.Agent.InvestigationCallsMax = max(defaultInvestigationCallsMax, cfg.Agent.InvestigationCalls)
	if v := get(lookup, envAgentInvestigationMax); v != "" {
		floor := max(minAgentInvestigationCalls, cfg.Agent.InvestigationCalls)
		n, err := strconv.Atoi(v)
		if err != nil || n < floor || n > maxAgentInvestigationCalls {
			errs = append(errs, fmt.Errorf("%s: must be a whole number from %d, and not below %s, to %d, got %q", envAgentInvestigationMax, floor, envAgentInvestigationCalls, maxAgentInvestigationCalls, v))
		} else {
			cfg.Agent.InvestigationCallsMax = n
		}
	}
	return errs
}

func loadEffort(lookup func(string) (string, bool), llm *LLM) error {
	var err error
	if v, allowed := strings.ToLower(get(lookup, envLLMEffort)), llmEfforts[llm.Provider]; v != "" && allowed != nil {
		if !slices.Contains(allowed, v) {
			err = fmt.Errorf("%s: for provider %s must be one of %s, got %q", envLLMEffort, llm.Provider, strings.Join(allowed, ", "), v)
		} else {
			llm.Effort = v
		}
	}
	llm.QuestionEffort = llm.Effort
	if llm.Effort == "" && llm.Provider == LLMProviderAnthropic {
		llm.QuestionEffort = DefaultQuestionEffort
	}
	return err
}

func parseCostLimit(name, v string, most int) (float64, error) {
	usd, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(usd) || math.IsInf(usd, 0) || usd < 0 || usd > float64(most) {
		return 0, fmt.Errorf("%s: must be a number of US dollars above 0 and at most %d, or 0 for no limit, got %q", name, most, v)
	}
	return usd, nil
}

func loadTimeout(lookup func(string) (string, bool), name string, def, minimum, maximum time.Duration) (time.Duration, error) {
	v := get(lookup, name)
	if v == "" {
		return def, nil
	}
	return parseTimeout(name, v, def, minimum, maximum)
}

func parseTimeout(name, v string, def, minimum, maximum time.Duration) (time.Duration, error) {
	d, err := time.ParseDuration(v)
	switch {
	case err != nil:
		return def, fmt.Errorf("%s: %w", name, err)
	case d == 0:
		return 0, nil
	case maximum > 0 && (d < minimum || d > maximum):
		return def, fmt.Errorf("%s: must be 0 or between %s and %s, got %q", name, minimum, maximum, v)
	case d < minimum:
		return def, fmt.Errorf("%s: must be 0 or at least %s, got %q", name, minimum, v)
	}
	return d, nil
}

func requireLLMSettings(llm *LLM) []error {
	var errs []error
	switch llm.Provider {
	case LLMProviderAnthropic:
		if llm.Model == "" {
			llm.Model = defaultLLMModel
		}
		if llm.APIKey.IsZero() {
			errs = append(errs, fmt.Errorf("%s or %s is required when %s is %s", envLLMAPIKey, envLLMAPIKeyFile, envLLMProvider, llm.Provider))
		}
	case LLMProviderOpenAI:
		if llm.Model == "" {
			errs = append(errs, fmt.Errorf("%s is required when %s is %s", envLLMModel, envLLMProvider, llm.Provider))
		}
	case LLMProviderReplay:
		if llm.ReplayDir == "" {
			errs = append(errs, fmt.Errorf("%s is required when %s is %s", envLLMReplayDir, envLLMProvider, llm.Provider))
		}
	}
	return errs
}

func loadLLMAPIKey(lookup func(string) (string, bool), provider string) (string, error) {
	key, file := get(lookup, envLLMAPIKey), get(lookup, envLLMAPIKeyFile)
	switch {
	case key != "" && file != "":
		return "", fmt.Errorf("%s and %s are mutually exclusive", envLLMAPIKey, envLLMAPIKeyFile)
	case file == "" || (provider != LLMProviderAnthropic && provider != LLMProviderOpenAI):
		return key, nil
	}
	b, err := os.ReadFile(file) //nolint:gosec // the path is operator configuration
	if err != nil {
		return "", fmt.Errorf("%s: cannot read the file: %w", envLLMAPIKeyFile, err)
	}
	key = strings.TrimSpace(string(b))
	if key == "" {
		return "", fmt.Errorf("%s: the file is empty", envLLMAPIKeyFile)
	}
	return key, nil
}

func parseURLWithPath(v string) (*url.URL, error) {
	u, err := url.Parse(v)
	if err != nil || !isAbsoluteHTTP(u) {
		return nil, errors.New("must be an absolute http or https URL")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.User != nil {
		return nil, errors.New("must not have a query, fragment or user info")
	}
	u.Host = strings.ToLower(u.Host)
	return u, nil
}

func parseBaseURL(v string) (*url.URL, error) {
	u, err := url.Parse(v)
	if err != nil || !isAbsoluteHTTP(u) {
		return nil, errors.New("must be an absolute http or https URL")
	}
	if u.Path != "" && u.Path != "/" {
		return nil, errors.New("must not have a path")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.User != nil {
		return nil, errors.New("must not have a query, fragment or user info")
	}
	u.Path, u.RawPath = "", ""
	u.Host = strings.ToLower(u.Host)
	return u, nil
}

func isAbsoluteHTTP(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.Hostname() != ""
}

func parseEmailDomains(v string) ([]string, error) {
	var domains []string
	seen := map[string]bool{}
	for item := range strings.SplitSeq(v, ",") {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if item == allowAnyDomain {
			return nil, fmt.Errorf("%s: %s cannot be combined with domains", envAllowedEmailDomain, allowAnyDomain)
		}
		if !emailDomainPattern.MatchString(item) {
			return nil, fmt.Errorf("%s: invalid domain %q", envAllowedEmailDomain, item)
		}
		if !seen[item] {
			seen[item] = true
			domains = append(domains, item)
		}
	}
	if len(domains) == 0 {
		return nil, fmt.Errorf("%s: at least one domain is required", envAllowedEmailDomain)
	}
	return domains, nil
}

func HTTPAddr(environment func(string) (string, bool)) (string, error) {
	if get(environment, envHTTPAddr) != "" {
		return httpAddr(environment)
	}
	file, err := openSettingsFile(environment)
	if err != nil {
		return "", err
	}
	addr, err := httpAddr(file.under(environment))
	return addr, file.locate([]error{err})
}

func httpAddr(lookup func(string) (string, bool)) (string, error) {
	fallback := defaultHTTPAddr
	if get(lookup, envPublicURL) == "" {
		fallback = localHTTPAddr
	}
	return listenAddr(lookup, envHTTPAddr, fallback)
}

func listensOnLoopback(addr string) bool {
	bound, err := netip.ParseAddrPort(addr)
	return err == nil && bound.Addr().Unmap().IsLoopback()
}

func listenAddr(lookup func(string) (string, bool), name, fallback string) (string, error) {
	addr := cmp.Or(get(lookup, name), fallback)
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, fmt.Errorf("%s: %w", name, err)
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return addr, fmt.Errorf("%s: port must be a number between 1 and 65535, got %q", name, port)
	}
	return addr, nil
}

func loadBool(lookup func(string) (string, bool), key string, def bool) (bool, error) {
	switch v := get(lookup, key); v {
	case "":
		return def, nil
	case "false", "off":
		return false, nil
	case "true", "on":
		return true, nil
	default:
		return def, fmt.Errorf("%s: must be true, false, on or off, got %q", key, v)
	}
}

const (
	editionPrefix       = "OBSERVEBASE_EE_"
	editionLicenseFile  = "OBSERVEBASE_LICENSE_FILE"
	editionAuditKeyFile = "OBSERVEBASE_EE_AUDIT_KEY_FILE"
)

func EditionLookup(lookup func(string) (string, bool)) func(string) (string, bool) {
	return func(name string) (string, bool) {
		if name != editionLicenseFile && !strings.HasPrefix(name, editionPrefix) {
			return "", false
		}
		return lookup(name)
	}
}

func EditionCommand(environment func(string) (string, bool)) (databaseURL string, lookup func(string) (string, bool), err error) {
	file, err := openSettingsFile(environment)
	if err != nil {
		return "", nil, err
	}
	settings := file.under(environment)
	return get(settings, envDatabaseURL), EditionLookup(settings), nil
}

func get(lookup func(string) (string, bool), key string) string {
	v, _ := lookup(key)
	return strings.TrimSpace(v)
}
