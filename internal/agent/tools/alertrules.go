package tools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/observebase/observebase/internal/alertrules"
	"github.com/observebase/observebase/internal/auth"
)

const (
	nameListAlertRules = "list_alert_rules"

	descListAlertRules = "List the alert rules of this workspace by name: what each one watches (source), its condition, whether it is active or paused, and what its last check found (ok, pending, firing, no_data or error, with the problem). Give an id as alert_rule_id of an event trigger to wake a custom agent on that rule's alerts. Use list_alerts for the alerts that the rules opened. left_out counts the rules that did not fit; narrow by name to see them."

	schemaListAlertRules = `{"type":"object","properties":{` +
		`"name":{"type":"string","minLength":1,"maxLength":200,"description":"Only rules whose name contains this, in any case."}},"additionalProperties":false}`
)

var errAlertRulesNotConfigured = errors.New("alert rules are not configured")

func init() { registerEntries((*Registry).alertRuleEntries) }

func (r *Registry) alertRuleEntries() []entry {
	return []entry{
		{Tool{Name: nameListAlertRules, Description: descListAlertRules, InputSchema: json.RawMessage(schemaListAlertRules), ReadOnly: true, MinRole: auth.RoleViewer}, r.listAlertRules},
	}
}

type alertRuleOut struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Kind        string          `json:"kind"`
	Source      json.RawMessage `json:"source"`
	Comparison  string          `json:"comparison"`
	Threshold   float64         `json:"threshold"`
	HoldSeconds int             `json:"hold_seconds"`
	Severity    string          `json:"severity,omitempty"`
	State       string          `json:"state"`
	Status      string          `json:"status"`
	Problem     string          `json:"problem,omitempty"`
}

type alertRuleListOut struct {
	AlertRules []alertRuleOut `json:"alert_rules"`
	LeftOut    int            `json:"left_out"`
}

func (r *Registry) listAlertRules(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.AlertRules == nil {
		return Result{}, errAlertRulesNotConfigured
	}
	var in struct {
		Name string `json:"name"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	rules, err := r.deps.AlertRules.List(ctx)
	if err != nil {
		return Result{}, err
	}
	rules = slices.DeleteFunc(rules, func(rule alertrules.Rule) bool {
		return !strings.Contains(strings.ToLower(rule.Name), strings.ToLower(in.Name))
	})
	found := make([]alertRuleOut, len(rules))
	for i, rule := range rules {
		found[i] = alertRuleOut{
			ID: rule.ID, Name: rule.Name, Kind: rule.Kind, Source: rule.Source,
			Comparison: rule.Condition.Comparison, Threshold: rule.Condition.Threshold, HoldSeconds: int(rule.Condition.Hold.Seconds()),
			Severity: rule.Severity, State: rule.State, Status: rule.Status, Problem: rule.Problem,
		}
	}
	kept, _ := fit(found, listBudget-jsonSize(alertRuleListOut{AlertRules: []alertRuleOut{}, LeftOut: len(found)}))
	return success("Listed "+plural(len(kept), "alert rule", "alert rules"), alertRuleListOut{AlertRules: kept, LeftOut: len(found) - len(kept)}), nil
}
