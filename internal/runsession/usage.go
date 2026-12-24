package runsession

import (
	"math"
	"slices"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/llm/pricing"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	maxUsageTextRunes = 100
	maxMessageRunes   = 500
	maxCostUSD        = 10000.0
	silentFailure     = "the agent did not say why"

	maxReportedCallLimit = 1000
)

var reportedStages = []string{"orient", "hypothesize", "test", "conclude"}

func cleanUsage(u revisions.Usage) revisions.Usage {
	clean := revisions.Usage{
		Provider:            claims.CleanText(u.Provider, maxUsageTextRunes),
		Model:               claims.CleanText(u.Model, maxUsageTextRunes),
		Effort:              claims.CleanText(u.Effort, maxUsageTextRunes),
		InputTokens:         max(u.InputTokens, 0),
		OutputTokens:        max(u.OutputTokens, 0),
		CacheReadTokens:     max(u.CacheReadTokens, 0),
		CacheWriteTokens:    max(u.CacheWriteTokens, 0),
		ModelCalls:          max(u.ModelCalls, 0),
		FailedCalls:         max(u.FailedCalls, 0),
		Retries:             max(u.Retries, 0),
		Compactions:         max(u.Compactions, 0),
		Renewals:            max(u.Renewals, 0),
		ModelMS:             max(u.ModelMS, 0),
		MaxSaveOutputTokens: max(u.MaxSaveOutputTokens, 0),
		Nudges:              max(u.Nudges, 0),
		SaveNowRefusals:     max(u.SaveNowRefusals, 0),
		StalledTurns:        max(u.StalledTurns, 0),
		OnePanelRefusals:    max(u.OnePanelRefusals, 0),
		RepairRounds:        max(u.RepairRounds, 0),
		CallLimit:           min(max(u.CallLimit, 0), maxReportedCallLimit),
		CallCeiling:         min(max(u.CallCeiling, 0), maxReportedCallLimit),
		CallsUsed:           min(max(u.CallsUsed, 0), maxReportedCallLimit),
		Hypotheses:          keptLedger(u.Hypotheses),
		Focus:               claims.CleanText(u.Focus, tools.MaxHypothesisIDRunes),
	}
	if slices.Contains(reportedStages, u.StageAtSave) {
		clean.StageAtSave = u.StageAtSave
	}
	if slices.Contains(reportedStages, u.Stage) {
		clean.Stage = u.Stage
	}
	if cost := u.CostUSD; cost != nil && !math.IsNaN(*cost) && *cost >= 0 && *cost <= maxCostUSD {
		kept := *cost
		clean.CostUSD = &kept
	}
	return clean
}

func (s *State) noteModel(u revisions.Usage) {
	u = cleanUsage(u)
	have := &s.Usage
	if u.Provider != "" {
		have.Provider = u.Provider
	}
	if u.Model != "" {
		have.Model = u.Model
	}
	if u.Effort != "" {
		have.Effort = u.Effort
	}
	have.InputTokens = max(have.InputTokens, u.InputTokens)
	have.OutputTokens = max(have.OutputTokens, u.OutputTokens)
	have.CacheReadTokens = max(have.CacheReadTokens, u.CacheReadTokens)
	have.CacheWriteTokens = max(have.CacheWriteTokens, u.CacheWriteTokens)
	have.ModelCalls = max(have.ModelCalls, u.ModelCalls)
	have.FailedCalls = max(have.FailedCalls, u.FailedCalls)
	have.Retries = max(have.Retries, u.Retries)
	have.Compactions = max(have.Compactions, u.Compactions)
	have.Renewals = max(have.Renewals, u.Renewals)
	have.ModelMS = max(have.ModelMS, u.ModelMS)
	have.MaxSaveOutputTokens = max(have.MaxSaveOutputTokens, u.MaxSaveOutputTokens)
	have.Nudges = max(have.Nudges, u.Nudges)
	have.SaveNowRefusals = max(have.SaveNowRefusals, u.SaveNowRefusals)
	have.StalledTurns = max(have.StalledTurns, u.StalledTurns)
	have.OnePanelRefusals = max(have.OnePanelRefusals, u.OnePanelRefusals)
	have.RepairRounds = max(have.RepairRounds, u.RepairRounds)
	have.CallLimit = max(have.CallLimit, u.CallLimit)
	have.CallCeiling = max(have.CallCeiling, u.CallCeiling)
	have.CallsUsed = u.CallsUsed
	have.Focus = u.Focus
	if u.Stage != "" {
		have.Stage = u.Stage
	}
	if len(u.Hypotheses) > 0 {
		have.Hypotheses = u.Hypotheses
	}
	if u.StageAtSave != "" {
		have.StageAtSave = u.StageAtSave
	}
	if u.CostUSD != nil && (have.CostUSD == nil || *u.CostUSD > *have.CostUSD) {
		have.CostUSD = u.CostUSD
	}
}

func (s *State) usage() revisions.Usage {
	u := s.Usage
	counts := s.Counts
	u.ToolCalls = counts.ToolCalls
	u.RepairRounds = max(counts.Repairs, s.Usage.RepairRounds)
	u.BuildSaves = counts.BuildSaves
	u.OnePanelRefusals = max(counts.OnePanelRefusals, s.Usage.OnePanelRefusals)
	if len(s.Ledger) > 0 {
		u.Hypotheses = s.Ledger
	}
	return u
}

func usedNoModel(u revisions.Usage) bool {
	return u.ModelCalls == 0 && u.FailedCalls == 0 && u.InputTokens == 0 && u.OutputTokens == 0
}

func costOfBoth(u, before revisions.Usage) *float64 {
	switch {
	case usedNoModel(u) && u.CostUSD == nil:
		return before.CostUSD
	case usedNoModel(before) && before.CostUSD == nil:
		return u.CostUSD
	case u.CostUSD == nil || before.CostUSD == nil:
		return nil
	}
	total := *u.CostUSD + *before.CostUSD
	return &total
}

func withUsageBefore(u, before revisions.Usage) revisions.Usage {
	u.CostUSD = costOfBoth(u, before)
	u.InputTokens += before.InputTokens
	u.OutputTokens += before.OutputTokens
	u.CacheReadTokens += before.CacheReadTokens
	u.CacheWriteTokens += before.CacheWriteTokens
	u.ModelCalls += before.ModelCalls
	u.FailedCalls += before.FailedCalls
	u.Retries += before.Retries
	u.ModelMS += before.ModelMS
	u.ToolMS += before.ToolMS
	u.ToolCalls += before.ToolCalls
	if u.Model == "" {
		u.Provider, u.Model, u.Effort = before.Provider, before.Model, before.Effort
	}
	return u
}

func keptLedger(ledger []revisions.Hypothesis) []revisions.Hypothesis {
	if len(ledger) == 0 || len(ledger) > tools.MaxHypotheses {
		return nil
	}
	size := 0
	for _, h := range ledger {
		size += h.Size()
	}
	if size > tools.MaxLedgerBytes {
		return nil
	}
	return slices.Clone(ledger)
}

func (s *State) storedUsage(prices pricing.Table) *revisions.Usage {
	u := s.usage()
	if u.CostUSD == nil && !usedNoModel(u) {
		if cost, ok := modelCost(prices, u); ok {
			u.CostUSD = &cost
		}
	}
	if s.Before != nil {
		u = withUsageBefore(u, *s.Before)
	}
	if u.ToolCalls == 0 && usedNoModel(u) && u.CostUSD == nil {
		return nil
	}
	return &u
}

func modelCost(prices pricing.Table, u revisions.Usage) (float64, bool) {
	return prices.Cost(u.Model, pricing.Tokens{
		Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CacheReadTokens, CacheWrite: u.CacheWriteTokens,
	})
}

func agentCapped(limit float64, req revisions.Request) float64 {
	if req.CustomAgent != nil && req.CustomAgent.CostCapUSD > 0 && (limit <= 0 || req.CustomAgent.CostCapUSD < limit) {
		return req.CustomAgent.CostCapUSD
	}
	return limit
}

func (s *State) spentBefore() float64 {
	if s.Before == nil || s.Before.CostUSD == nil {
		return 0
	}
	return *s.Before.CostUSD
}

func (s *Service) overCostLimit(limit, spentBefore float64, u revisions.Usage) bool {
	if limit <= 0 {
		return false
	}
	cost, ok := modelCost(s.prices, u)
	if !ok && u.CostUSD != nil {
		cost, ok = *u.CostUSD, true
	}
	return ok && cost+spentBefore >= limit
}
