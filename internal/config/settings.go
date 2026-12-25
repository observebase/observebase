package config

import (
	"slices"
	"strings"
)

const (
	envPrefix     = "OBSERVEBASE_"
	envConfigFile = "OBSERVEBASE_CONFIG_FILE"
)

type settingKind string

const (
	textSetting     settingKind = "text"
	listSetting     settingKind = "list"
	onOffSetting    settingKind = "on or off"
	wholeSetting    settingKind = "whole number"
	decimalSetting  settingKind = "number"
	durationSetting settingKind = "duration"
)

type setting struct {
	env     string
	section string
	kind    settingKind
	secret  bool
	def     string
	about   string
}

func (s setting) key() string {
	name := strings.TrimPrefix(s.env, envPrefix)
	if s.section == "" {
		return camelCase(name)
	}
	return s.section + "." + camelCase(strings.TrimPrefix(name, envCase(s.section)+"_"))
}

func camelCase(envName string) string {
	words := strings.Split(strings.ToLower(envName), "_")
	for i, w := range words[1:] {
		words[i+1] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, "")
}

func envCase(camel string) string {
	var out strings.Builder
	for _, r := range camel {
		if r >= 'A' && r <= 'Z' {
			out.WriteByte('_')
		}
		out.WriteRune(r)
	}
	return strings.ToUpper(out.String())
}

func settingOf(key string) (setting, bool) {
	i := slices.IndexFunc(settings, func(s setting) bool { return s.key() == key })
	if i < 0 {
		return setting{}, false
	}
	return settings[i], true
}

func isSettingSection(key string) bool {
	return slices.ContainsFunc(settings, func(s setting) bool { return s.section != "" && s.section == key })
}

func settingEnvNames() []string {
	names := []string{envConfigFile}
	for _, s := range settings {
		names = append(names, s.env)
	}
	return names
}

var settings = []setting{
	{env: envHTTPAddr, section: "http", kind: textSetting, def: "`:8080`, or `127.0.0.1:8080` without `OBSERVEBASE_PUBLIC_URL`", about: "Listen address as `host:port`."},
	{env: envDatabaseURL, section: "database", kind: textSetting, secret: true, def: "none", about: "Required. Postgres connection string."},
	{env: envDatabaseDirectURL, section: "database", kind: textSetting, secret: true, def: "unset", about: "Connection string straight to Postgres, for use behind a pooler."},
	{env: envLogLevel, section: "log", kind: textSetting, def: "`info`", about: "`debug`, `info`, `warn` or `error`."},
	{env: envLogFormat, section: "log", kind: textSetting, def: "`json`", about: "`json` or `text`. Logs go to standard error."},
	{env: envPublicURL, kind: textSetting, def: "the listen address when it is loopback", about: "The `http` or `https` origin users use. Required on every other listen address."},
	{env: envOIDCIssuerURL, section: "oidc", kind: textSetting, def: "none", about: "The identity provider's issuer URL."},
	{env: envOIDCInternalURL, section: "oidc", kind: textSetting, def: "unset", about: "Origin the server calls instead of the issuer's host."},
	{env: envOIDCClientID, section: "oidc", kind: textSetting, def: "none", about: "The client ID registered with the provider."},
	{env: envOIDCClientSecret, section: "oidc", kind: textSetting, secret: true, def: "none", about: "The client secret. Never logged."},
	{env: envSessionTTL, kind: durationSetting, def: "`168h`", about: "A session lasts this long from sign-in, a Go duration from `5m` to `720h`."},
	{env: envCLISessionTTL, kind: durationSetting, def: "`12h`", about: "A CLI sign-in from `observebase login --browser`, with or without `--write`, lasts this long, from `5m` up to `OBSERVEBASE_SESSION_TTL`; the default is the shorter of `12h` and the session length."},
	{env: envActivityRetention, kind: durationSetting, def: "`4320h`", about: "Workspace setting. How long to keep events, a Go duration from `24h` to `87600h`."},
	{env: envTrashRetention, kind: durationSetting, def: "`720h`", about: "Workspace setting. How long an item stays in the trash, a Go duration from `24h` to `8760h`."},
	{env: envAuditRetention, section: "audit", kind: durationSetting, def: "unset", about: "How long to keep audit events, a Go duration from `24h` to `87600h`. Unset keeps every event."},
	{env: envRunEventsRetention, kind: durationSetting, def: "`4320h`", about: "How long to keep run events, a Go duration from `24h` to `87600h`."},
	{env: envAuditOTLPEndpoint, section: "audit", kind: textSetting, def: "unset", about: "OTLP/HTTP receiver that gets every audit event. Unset turns export off."},
	{env: envAuditOTLPHeaders, section: "audit", kind: textSetting, def: "unset", about: "File of request headers sent with every export. Needs the endpoint."},
	{env: envAllowedEmailDomain, section: "auth", kind: listSetting, def: "none", about: "Comma-separated domains, or `*` for every account."},
	{env: envAuthProviderName, section: "auth", kind: textSetting, def: "unset", about: "Provider display name, up to 64 characters."},
	{env: envDatasourcesFile, kind: textSetting, def: "unset", about: "Path to the [datasources file](datasources-file.md)."},
	{env: envAPIContractCheck, kind: onOffSetting, def: "`false`", about: "Checks every `/api/v1` request and response against the OpenAPI document."},
	{env: envOutboundDomains, section: "outbound", kind: listSetting, def: "unset", about: "Workspace setting. Locks every workspace's allowed domains: `none` or a comma-separated list."},
	{env: envOutboundProxy, section: "outbound", kind: textSetting, secret: true, def: "unset", about: "`http://host:port` of the proxy for every outbound connection, with an optional `user:password@` before the host. Never logged."},
	{env: envOutboundProxyBypass, section: "outbound", kind: listSetting, def: "`private`", about: "Comma-separated targets that the server reaches without the proxy."},
	{env: envPrivateNetworks, kind: listSetting, def: "none", about: "On a server with several workspaces, comma-separated IP addresses and CIDR ranges that every workspace may reach."},
	{env: envTrustedProxies, kind: listSetting, def: "unset", about: "Addresses and ranges of the proxies in front of the server."},
	{env: envAdminEmails, kind: listSetting, def: "unset", about: "Comma-separated email addresses of Admins who are also Superusers, at most 100."},
	{env: envOIDCGroupRoles, section: "oidc", kind: listSetting, def: "unset", about: "Comma-separated `group=role` entries, at most 100."},
	{env: envLLMProvider, section: "llm", kind: textSetting, def: "unset", about: "`anthropic`, `openai` or `replay`, in any case."},
	{env: envLLMModel, section: "llm", kind: textSetting, def: "`claude-sonnet-5-5` for `anthropic`", about: "Model name. Required for `openai`."},
	{env: envLLMModels, section: "llm", kind: listSetting, def: "unset", about: "Comma-separated models of the same provider that are always offered for a run, besides `OBSERVEBASE_LLM_MODEL` and the models the provider lists."},
	{env: envLLMAPIKey, section: "llm", kind: textSetting, secret: true, def: "unset", about: "Provider credential."},
	{env: envLLMAPIKeyFile, section: "llm", kind: textSetting, def: "unset", about: "File that holds the credential."},
	{env: envLLMBaseURL, section: "llm", kind: textSetting, def: "the provider's endpoint", about: "Endpoint URL, with a path if needed."},
	{env: envLLMEffort, section: "llm", kind: textSetting, def: "unset", about: "Reasoning effort, checked against the provider's list; unset on `anthropic`, an investigation and a question about a dashboard or an observation run at `high`."},
	{env: envLLMMaxTokens, section: "llm", kind: wholeSetting, def: "`16000`", about: "Output token cap of a model call, `1024` to `64000`."},
	{env: envLLMRequestTimeout, section: "llm", kind: durationSetting, def: "`10m`", about: "Limit for one model call, `10s` to `60m`, or `0` for none."},
	{env: envLLMIdleTimeout, section: "llm", kind: durationSetting, def: "`180s`", about: "Silence limit while a call streams, `10s` to `60m`, or `0` for none."},
	{env: envLLMReplayDir, section: "llm", kind: textSetting, def: "unset", about: "Folder of recorded model scripts. Required for `replay`."},
	{env: envLLMLogProviderErrors, section: "llm", kind: onOffSetting, def: "`false`", about: "`true` logs the provider's own error message."},
	{env: envLLMPricesFile, section: "llm", kind: textSetting, def: "the built-in table", about: "YAML file of model prices."},
	{env: envAgentRunTimeout, section: "agent", kind: durationSetting, def: "`0`", about: "Workspace setting. Cap on one agent run. `0` is no limit."},
	{env: envAgentRunMaxCostUSD, section: "agent", kind: decimalSetting, def: "`0`", about: "Workspace setting. Cost cap of a run in US dollars. `0` is no limit."},
	{env: envAgentDailyMaxCostUSD, section: "agent", kind: decimalSetting, def: "unset", about: "Workspace setting. What the built-in agent can spend in one UTC day in US dollars. Unset or `0` is no limit."},
	{env: envAgentRunMaxModelCalls, section: "agent", kind: wholeSetting, def: "unset", about: "Workspace setting. Model calls one attempt of a built-in agent's run can make, `20` to `2000`. Unset is no limit."},
	{env: envAgentSessionRenewKiB, section: "agent", kind: wholeSetting, def: "`256`", about: "Session size that triggers shortening, `32` to `4096` KiB."},
	{env: envAgentWorkers, section: "agent", kind: wholeSetting, def: "`8`", about: "Agent requests this server runs at once, `1` to `64`."},
	{env: envAgentInvestigationCalls, section: "agent", kind: wholeSetting, def: "unset: by task type, `12` to `30`", about: "Model calls an investigation makes, `6` to `60`."},
	{env: envAgentInvestigationLoop, section: "agent", kind: onOffSetting, def: "`true`", about: "Gives investigations of the built-in agent a hypothesis ledger, stages, and a call limit that grows with progress."},
	{env: envAgentInvestigationMax, section: "agent", kind: wholeSetting, def: "`40`, or `OBSERVEBASE_AGENT_INVESTIGATION_CALLS` when that is higher", about: "The most model calls a growing investigation limit can reach, from `OBSERVEBASE_AGENT_INVESTIGATION_CALLS` (or `6`) to `60`."},
	{env: envAgentFindingGrounding, section: "agent", kind: textSetting, def: "`enforce`", about: "Numbers what reads return as facts and has the built-in agent check its answer against what the run read: `off` or `enforce`; any other value stops the server at startup."},
	{env: envAgentInvestigationBrief, section: "agent", kind: onOffSetting, def: "`on`", about: "Sweeps the datasources before an investigation's first model call and gives the agent the result as a starting point: `on` or `off`."},
	{env: envAgentCodeMode, section: "agent", kind: onOffSetting, def: "`false`", about: "Gives the built-in agent's investigations and searches `run_code`, which runs a short TypeScript program over the run's read tools: `true` or `false`."},
	{env: envPrivateChatConnectedAgents, section: "privateChat", kind: onOffSetting, def: "`on`", about: "Workspace setting. `on` or `off`. Whether a user's connected agents may answer their private chats."},
	{env: envPrivateChatServiceAccounts, section: "privateChat", kind: onOffSetting, def: "`on`", about: "Workspace setting. `on` or `off`. Whether service accounts that take runs may answer a private chat."},
	{env: envPrivateChatA2AAgents, section: "privateChat", kind: onOffSetting, def: "`on`", about: "Workspace setting. `on` or `off`. Whether A2A agents may answer a private chat."},
	{env: envPublicLinks, kind: onOffSetting, def: "`on`", about: "Public links of dashboards and RCA revisions."},
	{env: envMCPServer, kind: onOffSetting, def: "`on`", about: "The MCP server for outside clients, with OAuth and client registration."},
	{env: envWebhooks, kind: onOffSetting, def: "`on`", about: "Webhooks and their deliveries."},
	{env: envMCPSources, kind: onOffSetting, def: "`on`", about: "MCP sources and the tools that reach them."},
	{env: envProvisionDir, section: "provision", kind: textSetting, def: "unset", about: "Directory of ObserveSpec JSON files to load as dashboards into the first workspace. A subdirectory named for the slug of another served workspace holds that workspace's dashboards, `datasources.yaml`, `service-accounts.yaml`, `mcp-sources.yaml` and `model-providers.yaml`; see [Provision each workspace from its own folder](../operate/provisioning.md#provision-each-workspace-from-its-own-folder)."},
	{env: envMetrics, kind: onOffSetting, def: "`true`", about: "`true` serves `/metrics` without sign-in on `OBSERVEBASE_METRICS_ADDR`; `false` serves no metrics."},
	{env: envMetricsAddr, kind: textSetting, def: "`127.0.0.1:9464`", about: "Listen address of `/metrics` as `host:port`. The public address never serves the metrics."},
	{env: envSecretKey, kind: textSetting, secret: true, def: "a key the server makes", about: "Key that encrypts credentials the server stores."},
	{env: envDataDir, kind: textSetting, def: "`observebase-data`", about: "Folder that holds the key the server makes. Read only when `OBSERVEBASE_SECRET_KEY` is unset."},
	{env: envServiceAccountsFile, kind: textSetting, def: "unset", about: "Path to a YAML file of service accounts."},
	{env: envMCPSourcesFile, kind: textSetting, def: "unset", about: "Path to a YAML file of [MCP sources](../operate/mcp-sources.md#provision-sources-from-a-file) the server keeps in step with its entries."},
	{env: envModelProvidersFile, kind: textSetting, def: "unset", about: "Path to a YAML file of [model providers](../operate/provisioning.md#provision-model-providers) the first workspace keeps in step with its entries. Refused when `OBSERVEBASE_BUILTIN_AGENT` is `off`."},
	{env: envBuiltinAgent, kind: onOffSetting, def: "`on`", about: "`on` or `off`. `off` removes the built-in agent from the install and locks each workspace's `builtin_agent` setting to `off`; `on` leaves it to each workspace's Admins. See [Turn the built-in agent off](../connect/llm-providers.md#turn-the-built-in-agent-off)."},
	{env: editionLicenseFile, kind: textSetting, def: "unset", about: "Path of the license file of an [Enterprise server](../operate/enterprise-license.md), read at every start. The open edition ignores it."},
	{env: editionAuditKeyFile, kind: textSetting, def: "unset", about: "Path of the PEM file with the key that signs the [audit record](../operate/audit-record.md) of an Enterprise server. Unset turns the record off. The open edition ignores it."},
	{env: editionSAMLMetadataFile, kind: textSetting, def: "unset", about: "Path of the metadata file of a SAML identity provider, whose root element is `EntityDescriptor`. It turns SAML sign-in on, on an Enterprise server whose license covers `saml`. Read at every start; nothing is fetched from the provider. The open edition ignores it."},
	{env: editionSAMLKeyFile, kind: textSetting, def: "unset", about: "Path of a PEM file with an RSA private key and its certificate. The server then signs its SAML requests and accepts encrypted assertions. The open edition ignores it."},
	{env: editionSAMLLabel, kind: textSetting, def: "`single sign-on`", about: "What the sign-in page calls the SAML identity provider, after `Continue with`, up to 64 characters. The open edition ignores it."},
	{env: editionSAMLIDAttribute, kind: textSetting, def: "the NameID", about: "SAML attribute with an ID of the user that never changes and is never given to another user. The open edition ignores it."},
	{env: editionSAMLEmailAttribute, kind: textSetting, def: "the usual names", about: "SAML attribute with the user's email address. The server trusts the address, so only administrators of the identity provider may be able to change it. The open edition ignores it."},
	{env: editionSAMLNameAttribute, kind: textSetting, def: "the usual names", about: "SAML attribute with the user's display name. The open edition ignores it."},
	{env: editionSAMLGroupsAttribute, kind: textSetting, def: "the usual names", about: "SAML attribute with the user's groups, which `OBSERVEBASE_OIDC_GROUP_ROLES` maps to roles. The open edition ignores it."},
	{env: editionSCIMToken, kind: textSetting, secret: true, def: "unset", about: "Bearer token of 32 to 512 characters with which the SAML identity provider adds, changes and deactivates users at `/scim/v2`. It turns SCIM on, on an Enterprise server that signs in with SAML and whose license covers `scim`. The open edition ignores it."},
	{env: editionSCIMSubject, kind: textSetting, def: "`user_name`", about: "`user_name` or `external_id`: the SCIM attribute that holds the ID with which the user signs in with SAML. The open edition ignores it."},
}
