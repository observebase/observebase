package config_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/config"
)

func TestOnlyTheWorkspaceSettingsGivenInTheEnvironmentAreRecorded(t *testing.T) {
	t.Parallel()
	cfg := mustLoad(t, map[string]string{
		"OBSERVEBASE_AGENT_DAILY_MAX_COST_USD": " 12.5 ",
		"OBSERVEBASE_ACTIVITY_RETENTION":       "48h",
		"OBSERVEBASE_AGENT_RUN_TIMEOUT":        "",
	})
	want := map[string]string{config.KeyAgentDailyMaxCostUSD: "12.5", config.KeyActivityRetention: "48h"}
	if !reflect.DeepEqual(cfg.WorkspaceFromEnv, want) {
		t.Errorf("recorded %v, want %v", cfg.WorkspaceFromEnv, want)
	}
	if cfg.Workspace.AgentDailyMaxCostUSD != 12.5 || cfg.Workspace.ActivityRetention != 48*time.Hour || cfg.Workspace.AgentRunTimeout != 0 {
		t.Errorf("workspace = %+v", cfg.Workspace)
	}
}

func TestAWorkspaceSettingIsValidatedByTheSameRulesFromTheEnvironmentAndAStoredValue(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		key, env, bad string
	}{
		{config.KeyActivityRetention, "OBSERVEBASE_ACTIVITY_RETENTION", "1h"},
		{config.KeyAgentRunTimeout, "OBSERVEBASE_AGENT_RUN_TIMEOUT", "10s"},
		{config.KeyAgentRunMaxCostUSD, "OBSERVEBASE_AGENT_RUN_MAX_COST_USD", "-1"},
		{config.KeyAgentDailyMaxCostUSD, "OBSERVEBASE_AGENT_DAILY_MAX_COST_USD", "NaN"},
		{config.KeyAgentRunMaxModelCalls, "OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS", "5"},
	} {
		if _, err := config.DefaultWorkspaceSettings().With(tc.key, tc.bad); err == nil || !strings.HasPrefix(err.Error(), tc.key+":") {
			t.Errorf("stored %s=%q: %v", tc.key, tc.bad, err)
		}
		if _, err := load(t, map[string]string{tc.env: tc.bad}); err == nil || !strings.Contains(err.Error(), tc.env+":") {
			t.Errorf("environment %s=%q: %v", tc.env, tc.bad, err)
		}
	}
	if _, err := config.DefaultWorkspaceSettings().With("nope", "1"); !errors.Is(err, config.ErrUnknownWorkspaceSetting) {
		t.Errorf("unknown key: %v", err)
	}
}

func TestAWorkspaceSettingKeepsTheRestWhenOneIsApplied(t *testing.T) {
	t.Parallel()
	base := config.DefaultWorkspaceSettings()
	got, err := base.With(config.KeyAgentRunMaxModelCalls, " 40 ")
	if err != nil {
		t.Fatal(err)
	}
	want := base
	want.AgentRunMaxModelCalls = 40
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestALimitIsParsedWithinItsBounds(t *testing.T) {
	t.Parallel()
	got, err := config.DefaultWorkspaceSettings().WithLimit(config.KeyLimitDatasources, " 12 ")
	if err != nil || got.Limits.Datasources != 12 {
		t.Fatalf("got %+v, %v", got.Limits, err)
	}
	for _, bad := range [][2]string{
		{config.KeyLimitDatasources, "-1"},
		{config.KeyLimitDatasources, "10001"},
		{config.KeyLimitAgentRunsPerDay, "1.5"},
		{config.KeyLimitDailySpendUSD, "-3"},
		{config.KeyLimitDailySpendUSD, "lots"},
	} {
		if _, err := config.DefaultWorkspaceSettings().WithLimit(bad[0], bad[1]); err == nil {
			t.Errorf("%s = %q was accepted", bad[0], bad[1])
		}
	}
	if _, err := config.DefaultWorkspaceSettings().WithLimit("limit.nothing", "1"); !errors.Is(err, config.ErrUnknownWorkspaceSetting) {
		t.Errorf("an unknown limit: %v", err)
	}
}

func TestTheDailySpendLimitCapsTheSettingAndNothingElse(t *testing.T) {
	t.Parallel()
	limited := func(setting, ceiling float64) config.WorkspaceSettings {
		w := config.DefaultWorkspaceSettings()
		w.AgentDailyMaxCostUSD = setting
		w.Limits.DailySpendUSD = ceiling
		w.AgentRunMaxCostUSD = 9
		return w.Capped()
	}
	for _, tc := range []struct{ setting, ceiling, want float64 }{
		{0, 0, 0}, {50, 0, 50}, {0, 100, 100}, {150, 100, 100}, {60, 100, 60},
	} {
		got := limited(tc.setting, tc.ceiling)
		if got.AgentDailyMaxCostUSD != tc.want || got.AgentRunMaxCostUSD != 9 {
			t.Errorf("setting %v under limit %v = %+v, want %v", tc.setting, tc.ceiling, got, tc.want)
		}
	}
}

func TestEveryWorkspaceSettingNamesItsVariableAndDefault(t *testing.T) {
	t.Parallel()
	infos := config.WorkspaceSettingInfos()
	if len(infos) != 14 {
		t.Fatalf("%d settings", len(infos))
	}
	for _, info := range infos {
		if !strings.HasPrefix(info.Environment, "OBSERVEBASE_") || info.Default == "" {
			t.Errorf("%+v", info)
		}
	}
}

func TestEveryPrivateChatResponderIsAllowedByDefaultAndTakesOnOrOff(t *testing.T) {
	t.Parallel()
	allowed := config.PrivateChatResponders{ConnectedAgents: true, ServiceAccounts: true, A2AAgents: true}
	if got := config.DefaultWorkspaceSettings().PrivateChatResponders; got != allowed {
		t.Fatalf("defaults = %+v", got)
	}
	fields := map[string]func(config.PrivateChatResponders) bool{
		config.KeyPrivateChatConnectedAgents: func(r config.PrivateChatResponders) bool { return r.ConnectedAgents },
		config.KeyPrivateChatServiceAccounts: func(r config.PrivateChatResponders) bool { return r.ServiceAccounts },
		config.KeyPrivateChatA2AAgents:       func(r config.PrivateChatResponders) bool { return r.A2AAgents },
	}
	for key, field := range fields {
		off, err := config.DefaultWorkspaceSettings().With(key, "off")
		if err != nil || field(off.PrivateChatResponders) || off.PrivateChatResponders == allowed {
			t.Errorf("%s off = %+v, %v", key, off.PrivateChatResponders, err)
		}
		for other, read := range fields {
			if other != key && !read(off.PrivateChatResponders) {
				t.Errorf("turning %s off also turned %s off", key, other)
			}
		}
		on, err := off.With(key, "on")
		if err != nil || on.PrivateChatResponders != allowed {
			t.Errorf("%s back on = %+v, %v", key, on.PrivateChatResponders, err)
		}
		if _, err := config.DefaultWorkspaceSettings().With(key, "maybe"); err == nil {
			t.Errorf("%s took maybe", key)
		}
	}
}

func TestEachFeatureIsOnByDefaultAndItsSwitchTurnsOffOnlyThatFeature(t *testing.T) {
	t.Parallel()
	on := config.Features{PublicLinks: true, MCPServer: true, Webhooks: true, MCPSources: true}
	if got := config.DefaultWorkspaceSettings().Features; got != on {
		t.Fatalf("defaults = %+v", got)
	}
	for _, tc := range []struct {
		key, env string
		off      config.Features
	}{
		{config.KeyPublicLinks, "OBSERVEBASE_PUBLIC_LINKS", config.Features{MCPServer: true, Webhooks: true, MCPSources: true}},
		{config.KeyMCPServer, "OBSERVEBASE_MCP_SERVER", config.Features{PublicLinks: true, Webhooks: true, MCPSources: true}},
		{config.KeyWebhooks, "OBSERVEBASE_WEBHOOKS", config.Features{PublicLinks: true, MCPServer: true, MCPSources: true}},
		{config.KeyMCPSources, "OBSERVEBASE_MCP_SOURCES", config.Features{PublicLinks: true, MCPServer: true, Webhooks: true}},
	} {
		off, err := config.DefaultWorkspaceSettings().With(tc.key, "off")
		if err != nil || off.Features != tc.off {
			t.Errorf("%s off = %+v, %v", tc.key, off.Features, err)
		}
		back, err := off.With(tc.key, "on")
		if err != nil || back.Features != on {
			t.Errorf("%s back on = %+v, %v", tc.key, back.Features, err)
		}
		if _, err := config.DefaultWorkspaceSettings().With(tc.key, "maybe"); err == nil {
			t.Errorf("%s took maybe", tc.key)
		}
		cfg := mustLoad(t, map[string]string{tc.env: "off"})
		if cfg.Workspace.Features != tc.off || !reflect.DeepEqual(cfg.WorkspaceFromEnv, map[string]string{tc.key: "off"}) {
			t.Errorf("%s=off loads %+v, recorded %v", tc.env, cfg.Workspace.Features, cfg.WorkspaceFromEnv)
		}
	}
}

func TestTheBuiltInAgentSettingTakesOnOrOffAndIsNotSeededFromTheInstallSwitch(t *testing.T) {
	t.Parallel()
	if !config.DefaultWorkspaceSettings().BuiltinAgent {
		t.Error("the built-in agent is not on by default")
	}
	for raw, want := range map[string]bool{"on": true, "off": false} {
		got, err := config.DefaultWorkspaceSettings().With(config.KeyBuiltinAgent, raw)
		if err != nil || got.BuiltinAgent != want {
			t.Errorf("%q: %+v, %v", raw, got.BuiltinAgent, err)
		}
	}
	if _, err := config.DefaultWorkspaceSettings().With(config.KeyBuiltinAgent, "maybe"); err == nil {
		t.Error("maybe was accepted")
	}
	for _, value := range []string{"on", "off"} {
		cfg := mustLoad(t, map[string]string{"OBSERVEBASE_BUILTIN_AGENT": value})
		if _, seeded := cfg.WorkspaceFromEnv[config.KeyBuiltinAgent]; seeded {
			t.Errorf("OBSERVEBASE_BUILTIN_AGENT=%s is seeded as a workspace setting", value)
		}
	}
}

func TestAPrivateChatSwitchGivenInTheEnvironmentIsSeededAsAWorkspaceSetting(t *testing.T) {
	t.Parallel()
	cfg := mustLoad(t, map[string]string{
		"OBSERVEBASE_PRIVATE_CHAT_A2A_AGENTS":       "off",
		"OBSERVEBASE_PRIVATE_CHAT_SERVICE_ACCOUNTS": " on ",
	})
	want := map[string]string{config.KeyPrivateChatA2AAgents: "off", config.KeyPrivateChatServiceAccounts: "on"}
	if !reflect.DeepEqual(cfg.WorkspaceFromEnv, want) {
		t.Errorf("recorded %v, want %v", cfg.WorkspaceFromEnv, want)
	}
	if cfg.Workspace.PrivateChatResponders.A2AAgents || !cfg.Workspace.PrivateChatResponders.ConnectedAgents {
		t.Errorf("responders = %+v", cfg.Workspace.PrivateChatResponders)
	}
}
