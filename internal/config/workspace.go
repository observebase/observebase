package config

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	KeyActivityRetention     = "activity_retention"
	KeyTrashRetention        = "trash_retention"
	KeyAgentRunTimeout       = "agent_run_timeout"
	KeyAgentRunMaxCostUSD    = "agent_run_max_cost_usd"
	KeyAgentDailyMaxCostUSD  = "agent_daily_max_cost_usd"
	KeyAgentRunMaxModelCalls = "agent_run_max_model_calls"
	KeyBuiltinAgent          = "builtin_agent"

	KeyPrivateChatConnectedAgents = "private_chat_connected_agents"
	KeyPrivateChatServiceAccounts = "private_chat_service_accounts"
	KeyPrivateChatA2AAgents       = "private_chat_a2a_agents"

	KeyPublicLinks = "public_links"
	KeyMCPServer   = "mcp_server"
	KeyWebhooks    = "webhooks"
	KeyMCPSources  = "mcp_sources"

	KeyLimitDatasources     = "limit.datasources"
	KeyLimitAgentRunsPerDay = "limit.agent_runs_per_day"
	KeyLimitDailySpendUSD   = "limit.daily_spend_usd"

	maxLimitDatasources     = 10000
	maxLimitAgentRunsPerDay = 1000000
)

var ErrUnknownWorkspaceSetting = errors.New("unknown workspace setting")

type WorkspaceLimits struct {
	Datasources     int
	AgentRunsPerDay int
	DailySpendUSD   float64
}

type PrivateChatResponders struct {
	ConnectedAgents bool
	ServiceAccounts bool
	A2AAgents       bool
}

type Features struct {
	PublicLinks bool
	MCPServer   bool
	Webhooks    bool
	MCPSources  bool
}

type WorkspaceSettings struct {
	ActivityRetention     time.Duration
	TrashRetention        time.Duration
	AgentRunTimeout       time.Duration
	AgentRunMaxCostUSD    float64
	AgentDailyMaxCostUSD  float64
	AgentRunMaxModelCalls int
	BuiltinAgent          bool
	PrivateChatResponders PrivateChatResponders
	Features              Features
	Limits                WorkspaceLimits
}

type workspaceSetting struct {
	key   string
	env   string
	def   string
	apply func(name, raw string, into *WorkspaceSettings) error
}

type WorkspaceSettingInfo struct {
	Key         string
	Environment string
	Default     string
}

func WorkspaceSettingInfos() []WorkspaceSettingInfo {
	out := make([]WorkspaceSettingInfo, len(workspaceSettingTable))
	for i, s := range workspaceSettingTable {
		out[i] = WorkspaceSettingInfo{Key: s.key, Environment: s.env, Default: s.def}
	}
	return out
}

var workspaceSettingTable = []workspaceSetting{
	{KeyActivityRetention, envActivityRetention, "4320h", func(name, raw string, into *WorkspaceSettings) error {
		v, err := parseRetention(name, raw, minActivityRetention, maxActivityRetention)
		if err == nil {
			into.ActivityRetention = v
		}
		return err
	}},
	{KeyTrashRetention, envTrashRetention, "720h", func(name, raw string, into *WorkspaceSettings) error {
		v, err := parseRetention(name, raw, minTrashRetention, maxTrashRetention)
		if err == nil {
			into.TrashRetention = v
		}
		return err
	}},
	{KeyAgentRunTimeout, envAgentRunTimeout, "0", func(name, raw string, into *WorkspaceSettings) error {
		v, err := parseTimeout(name, raw, defaultAgentRunTimeout, minAgentRunTimeout, 0)
		if err == nil {
			into.AgentRunTimeout = v
		}
		return err
	}},
	{KeyAgentRunMaxCostUSD, envAgentRunMaxCostUSD, "0", func(name, raw string, into *WorkspaceSettings) error {
		v, err := parseCostLimit(name, raw, maxAgentRunCostUSD)
		if err == nil {
			into.AgentRunMaxCostUSD = v
		}
		return err
	}},
	{KeyAgentDailyMaxCostUSD, envAgentDailyMaxCostUSD, "0", func(name, raw string, into *WorkspaceSettings) error {
		v, err := parseCostLimit(name, raw, maxAgentDailyCostUSD)
		if err == nil {
			into.AgentDailyMaxCostUSD = v
		}
		return err
	}},
	{KeyAgentRunMaxModelCalls, envAgentRunMaxModelCalls, "0", func(name, raw string, into *WorkspaceSettings) error {
		n, err := strconv.Atoi(raw)
		if err != nil || n < minAgentRunModelCalls || n > maxAgentRunModelCalls {
			return fmt.Errorf("%s: must be a whole number from %d to %d, got %q", name, minAgentRunModelCalls, maxAgentRunModelCalls, raw)
		}
		into.AgentRunMaxModelCalls = n
		return nil
	}},
	switchSetting(KeyBuiltinAgent, envBuiltinAgent, func(w *WorkspaceSettings) *bool { return &w.BuiltinAgent }),
	switchSetting(KeyPrivateChatConnectedAgents, envPrivateChatConnectedAgents, func(w *WorkspaceSettings) *bool { return &w.PrivateChatResponders.ConnectedAgents }),
	switchSetting(KeyPrivateChatServiceAccounts, envPrivateChatServiceAccounts, func(w *WorkspaceSettings) *bool { return &w.PrivateChatResponders.ServiceAccounts }),
	switchSetting(KeyPrivateChatA2AAgents, envPrivateChatA2AAgents, func(w *WorkspaceSettings) *bool { return &w.PrivateChatResponders.A2AAgents }),
	switchSetting(KeyPublicLinks, envPublicLinks, func(w *WorkspaceSettings) *bool { return &w.Features.PublicLinks }),
	switchSetting(KeyMCPServer, envMCPServer, func(w *WorkspaceSettings) *bool { return &w.Features.MCPServer }),
	switchSetting(KeyWebhooks, envWebhooks, func(w *WorkspaceSettings) *bool { return &w.Features.Webhooks }),
	switchSetting(KeyMCPSources, envMCPSources, func(w *WorkspaceSettings) *bool { return &w.Features.MCPSources }),
}

func switchSetting(key, env string, field func(*WorkspaceSettings) *bool) workspaceSetting {
	return workspaceSetting{key: key, env: env, def: "on", apply: func(name, raw string, into *WorkspaceSettings) error {
		switch raw {
		case "on", "off":
			*field(into) = raw == "on"
			return nil
		}
		return fmt.Errorf("%s: must be on or off, got %q", name, raw)
	}}
}

func DefaultWorkspaceSettings() WorkspaceSettings {
	return WorkspaceSettings{
		ActivityRetention:     defaultActivityRetention,
		TrashRetention:        defaultTrashRetention,
		AgentRunTimeout:       defaultAgentRunTimeout,
		BuiltinAgent:          true,
		PrivateChatResponders: PrivateChatResponders{ConnectedAgents: true, ServiceAccounts: true, A2AAgents: true},
		Features:              Features{PublicLinks: true, MCPServer: true, Webhooks: true, MCPSources: true},
	}
}

var limitKeys = []string{KeyLimitDatasources, KeyLimitAgentRunsPerDay, KeyLimitDailySpendUSD}

func WorkspaceLimitKeys() []string { return slices.Clone(limitKeys) }

func (w WorkspaceSettings) WithLimit(key, raw string) (WorkspaceSettings, error) {
	raw = strings.TrimSpace(raw)
	switch key {
	case KeyLimitDatasources:
		n, err := parseLimitCount(key, raw, maxLimitDatasources)
		w.Limits.Datasources = n
		return w, err
	case KeyLimitAgentRunsPerDay:
		n, err := parseLimitCount(key, raw, maxLimitAgentRunsPerDay)
		w.Limits.AgentRunsPerDay = n
		return w, err
	case KeyLimitDailySpendUSD:
		v, err := parseCostLimit(key, raw, maxAgentDailyCostUSD)
		w.Limits.DailySpendUSD = v
		return w, err
	}
	return w, fmt.Errorf("%w: %q", ErrUnknownWorkspaceSetting, key)
}

func parseLimitCount(name, raw string, most int) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > most {
		return 0, fmt.Errorf("%s: must be a whole number from 0 to %d, or 0 for no limit, got %q", name, most, raw)
	}
	return n, nil
}

func (w WorkspaceSettings) Capped() WorkspaceSettings {
	ceiling := w.Limits.DailySpendUSD
	if ceiling > 0 && (w.AgentDailyMaxCostUSD == 0 || w.AgentDailyMaxCostUSD > ceiling) {
		w.AgentDailyMaxCostUSD = ceiling
	}
	return w
}

func (w WorkspaceSettings) With(key, raw string) (WorkspaceSettings, error) {
	i := slices.IndexFunc(workspaceSettingTable, func(s workspaceSetting) bool { return s.key == key })
	if i < 0 {
		return w, fmt.Errorf("%w: %q", ErrUnknownWorkspaceSetting, key)
	}
	err := workspaceSettingTable[i].apply(key, strings.TrimSpace(raw), &w)
	return w, err
}

func loadWorkspaceSettings(lookup func(string) (string, bool), cfg *Config) []error {
	var errs []error
	for _, s := range workspaceSettingTable {
		if s.key == KeyBuiltinAgent {
			continue
		}
		raw := get(lookup, s.env)
		if raw == "" {
			continue
		}
		if err := s.apply(s.env, raw, &cfg.Workspace); err != nil {
			errs = append(errs, err)
			continue
		}
		if cfg.WorkspaceFromEnv == nil {
			cfg.WorkspaceFromEnv = map[string]string{}
		}
		cfg.WorkspaceFromEnv[s.key] = raw
	}
	return errs
}
