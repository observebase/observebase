package config

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/llm/pricing"
)

const (
	settingUnset  = "not set"
	settingHidden = "set, value hidden"
)

type MaskedSetting struct {
	Name  string
	State string
}

type safeValue func(v string) bool

var (
	proxyEnvNames = []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy"}

	settingNamePattern  = regexp.MustCompile(`OBSERVEBASE_[A-Z0-9_]+`)
	numberPattern       = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,4})?$`)
	localAddressPattern = regexp.MustCompile(`^(127\.0\.0\.1|0\.0\.0\.0|localhost|\[::1?\])?:[0-9]{1,5}$`)
)

var (
	aSwitch  = oneOf("on", "off", "true", "false")
	aNumber  = safeValue(numberPattern.MatchString)
	anEffort = oneOf(slices.Concat(slices.Collect(maps.Values(llmEfforts))...)...)
)

var safeValues = map[string]safeValue{
	envLogLevel:  oneOf("debug", "info", "warn", "error"),
	envLogFormat: oneOf(string(LogFormatJSON), string(LogFormatText)),

	envHTTPAddr:    localAddressPattern.MatchString,
	envMetricsAddr: localAddressPattern.MatchString,

	envSessionTTL:         aDuration,
	envCLISessionTTL:      aDuration,
	envActivityRetention:  aDuration,
	envTrashRetention:     aDuration,
	envAuditRetention:     aDuration,
	envRunEventsRetention: aDuration,
	envLLMRequestTimeout:  aDuration,
	envLLMIdleTimeout:     aDuration,
	envAgentRunTimeout:    aDuration,

	envLLMProvider:  oneOf(LLMProviderAnthropic, LLMProviderOpenAI, LLMProviderReplay),
	envLLMModel:     func(v string) bool { return pricing.Default().Lists(v) },
	envLLMEffort:    anEffort,
	envLLMMaxTokens: aNumber,

	envAgentSessionRenewKiB:    aNumber,
	envAgentWorkers:            aNumber,
	envAgentInvestigationCalls: aNumber,
	envAgentInvestigationMax:   aNumber,
	envAgentRunMaxCostUSD:      aNumber,
	envAgentDailyMaxCostUSD:    aNumber,
	envAgentRunMaxModelCalls:   aNumber,
	envAgentFindingGrounding:   oneOf(groundingOff, groundingEnforce),

	envAllowedEmailDomain: oneOf(allowAnyDomain),
	envOutboundDomains:    oneOf(outboundDomainsNone),

	envAPIContractCheck:           aSwitch,
	envLLMLogProviderErrors:       aSwitch,
	envAgentInvestigationLoop:     aSwitch,
	envAgentInvestigationBrief:    aSwitch,
	envAgentCodeMode:              aSwitch,
	envPrivateChatConnectedAgents: aSwitch,
	envPrivateChatServiceAccounts: aSwitch,
	envPrivateChatA2AAgents:       aSwitch,
	envPublicLinks:                aSwitch,
	envMCPServer:                  aSwitch,
	envWebhooks:                   aSwitch,
	envMCPSources:                 aSwitch,
	envBuiltinAgent:               aSwitch,
	envMetrics:                    aSwitch,
}

func oneOf(words ...string) safeValue {
	return func(v string) bool { return slices.Contains(words, strings.ToLower(v)) }
}

func aDuration(v string) bool {
	_, err := time.ParseDuration(v)
	return err == nil
}

func MaskedSettings(environ []string, lookup func(string) (string, bool)) []MaskedSetting {
	names := slices.Concat(settingEnvNames(), proxyEnvNames)
	for _, entry := range slices.Sorted(slices.Values(environ)) {
		name, _, _ := strings.Cut(entry, "=")
		if settingNamePattern.FindString(name) == name && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	masked := make([]MaskedSetting, len(names))
	for i, name := range names {
		masked[i] = MaskedSetting{Name: name, State: maskedState(name, get(lookup, name))}
	}
	return masked
}

func maskedState(name, value string) string {
	if value == "" {
		return settingUnset
	}
	if safe := safeValues[name]; safe != nil && safe(value) {
		return value
	}
	return settingHidden
}

func SettingsNamedIn(err error) []string {
	if err == nil {
		return nil
	}
	var named []string
	for _, name := range settingNamePattern.FindAllString(err.Error(), -1) {
		if slices.Contains(settingEnvNames(), name) && !slices.Contains(named, name) {
			named = append(named, name)
		}
	}
	return named
}
