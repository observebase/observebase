package config

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func stateOf(t *testing.T, name, value string) string {
	t.Helper()
	return stateIn(t, MaskedSettings([]string{name + "=" + value}, func(asked string) (string, bool) { return value, asked == name }), name)
}

func stateIn(t *testing.T, masked []MaskedSetting, name string) string {
	t.Helper()
	for _, s := range masked {
		if s.Name == name {
			return s.State
		}
	}
	return "not listed"
}

func TestASettingShowsItsValueOnlyWhenTheValueIsKnownToBeSafe(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, value, want string }{
		{envLogLevel, "debug", "debug"},
		{envLogLevel, " DEBUG ", "DEBUG"},
		{envLogLevel, "hunter2", settingHidden},
		{envLogLevel, "", settingUnset},
		{envSessionTTL, "24h", "24h"},
		{envSessionTTL, "hunter2", settingHidden},
		{envHTTPAddr, ":8080", ":8080"},
		{envHTTPAddr, "[::1]:8080", "[::1]:8080"},
		{envHTTPAddr, "server.internal:8080", settingHidden},
		{envHTTPAddr, "10.1.2.3:8080", settingHidden},
		{envAgentRunMaxCostUSD, "2.50", "2.50"},
		{envAgentWorkers, "8 hunter2", settingHidden},
		{envLLMProvider, "anthropic", "anthropic"},
		{envLLMModel, "claude-haiku-5-5", "claude-haiku-5-5"},
		{envLLMModel, "acme-internal-model", settingHidden},
		{envAllowedEmailDomain, "*", "*"},
		{envAllowedEmailDomain, "example.com", settingHidden},
		{envOutboundDomains, "none", "none"},
		{envOutboundDomains, "api.example.com", settingHidden},
		{editionLicenseFile, "/etc/acme.license", settingHidden},
		{envConfigFile, "/etc/acme.yaml", settingHidden},
		{"HTTPS_PROXY", "http://user:hunter2@proxy.example.com", settingHidden},
		{"OBSERVEBASE_FROM_A_LATER_VERSION", "on", settingHidden},
	} {
		if got := stateOf(t, tc.name, tc.value); got != tc.want {
			t.Errorf("%s=%q shows %q, want %q", tc.name, tc.value, got, tc.want)
		}
	}
}

func TestASettingWithNoSafeValuesHidesEvenAHarmlessLookingOne(t *testing.T) {
	t.Parallel()
	for _, name := range settingEnvNames() {
		if safeValues[name] != nil {
			continue
		}
		for _, value := range []string{"on", "30", "24h", "none", "*", ":8080", "anthropic"} {
			if got := stateOf(t, name, value); got != settingHidden {
				t.Errorf("%s=%q shows %q", name, value, got)
			}
		}
	}
}

func TestEveryServerSettingIsListedOnceAndOtherVariablesAreNot(t *testing.T) {
	t.Parallel()
	var names []string
	for _, s := range MaskedSettings([]string{"PATH=/bin", "ACME_PASSWORD=hunter2", "MY_OBSERVEBASE_KEY=x", envLogLevel + "=info", "OBSERVEBASE_NEW=1"}, func(string) (string, bool) { return "", false }) {
		names = append(names, s.Name)
	}
	want := slices.Concat(settingEnvNames(), proxyEnvNames, []string{"OBSERVEBASE_NEW"})
	if !slices.Equal(names, want) {
		t.Errorf("listed %v, want %v", names, want)
	}
}

func TestAValueFromTheSettingsFileIsMaskedLikeTheVariable(t *testing.T) {
	t.Parallel()
	valuesOf := map[settingKind][]string{
		textSetting:     {"hunter2", "debug", "anthropic", ":8080"},
		listSetting:     {"hunter2", "none", "*", "none,hunter2"},
		onOffSetting:    {"on", "off"},
		wholeSetting:    {"30"},
		decimalSetting:  {"2.5"},
		durationSetting: {"24h", "hunter2"},
	}
	for _, s := range settings {
		for _, value := range valuesOf[s.kind] {
			file, err := parseSettingsFile("observebase.yaml", []byte(SettingsFileText(map[string]string{s.env: value})))
			if err != nil {
				t.Fatal(err)
			}
			masked := MaskedSettings(nil, file.under(func(string) (string, bool) { return "", false }))
			if got, want := stateIn(t, masked, s.env), stateOf(t, s.env, value); got != want || got == settingUnset {
				t.Errorf("%s: %q in the file shows %q, and in the variable %q", s.key(), value, got, want)
			}
		}
	}
}

func TestARefusalGivesOnlyTheNamesOfServerSettings(t *testing.T) {
	t.Parallel()
	err := errors.New(envSessionTTL + `: bad "hunter2"; ` + envLogLevel + ": bad; " + envSessionTTL + " again; OBSERVEBASE_HUNTER2 is odd")
	if got := SettingsNamedIn(err); !slices.Equal(got, []string{envSessionTTL, envLogLevel}) {
		t.Errorf("named %v", strings.Join(got, ", "))
	}
	if got := SettingsNamedIn(nil); got != nil {
		t.Errorf("no refusal named %v", got)
	}
}
