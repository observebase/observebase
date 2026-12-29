package cli

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

type draftFlags struct {
	previousFile string
	buildNew     bool
}

type draftTriggerRow struct {
	Kind string `json:"kind"`
	Rule *struct {
		Signal     string  `json:"signal"`
		Service    string  `json:"service"`
		Comparison string  `json:"comparison"`
		Threshold  float64 `json:"threshold"`
	} `json:"rule"`
	Event *struct {
		Types []string `json:"types"`
	} `json:"event"`
	Schedule *scheduleRow `json:"schedule"`
}

type draftBody struct {
	Draft *struct {
		Number         int               `json:"number"`
		Name           string            `json:"name"`
		Instructions   string            `json:"instructions"`
		DatasourceUIDs []string          `json:"datasource_uids"`
		Tools          []string          `json:"tools"`
		Triggers       []draftTriggerRow `json:"triggers"`
		CostCapUSD     *float64          `json:"cost_cap_usd"`
		MonthlyCapUSD  *float64          `json:"monthly_cap_usd"`
		Changed        []string          `json:"changed"`
		LeftOut        []string          `json:"left_out"`
	} `json:"draft"`
	Existing []struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		State string `json:"state"`
	} `json:"existing"`
}

func (a *app) agentsDraftCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "draft <request> [--previous-file <path>] [--build-new]",
		Short: "Draft a custom agent from a plain request, saving nothing",
		Long: "draft asks the server's model for an agent: a name, instructions, the datasources and tools you can use, triggers as real rules and both budgets.\n" +
			"Nothing is saved and nothing runs; with --json the draft holds the fields to save with create.\n" +
			"--previous-file takes a draft printed before (or the whole --json answer) and reads the request as a change to it.\n" +
			"When a custom agent you can view already has the same rule on the same datasources, draft lists it instead; --build-new drafts a new one anyway, which is recorded.\n" +
			"It needs the Editor role and makes at most two model calls.",
		Example: "  observebase agents draft \"tell me when checkout error rate passes 2%\"\n" +
			"  observebase --json agents draft \"raise it to 3%\" --previous-file draft.json",
		Args: exactArgs(1, "the request"),
		RunE: a.runAgentsDraft,
	}
	cmd.Flags().StringVar(&a.agentDraft.previousFile, "previous-file", "", "a draft to change, as printed by --json")
	cmd.Flags().BoolVar(&a.agentDraft.buildNew, "build-new", false, "draft a new agent even when one already watches the same rule; the draft then carries build_new, which create records")
	return cmd
}

func (a *app) runAgentsDraft(cmd *cobra.Command, args []string) error {
	if strings.TrimSpace(args[0]) == "" {
		return usagef("the request must not be empty")
	}
	payload := map[string]any{"request": args[0]}
	if a.agentDraft.previousFile != "" {
		previous, err := readPreviousDraft(a.agentDraft.previousFile)
		if err != nil {
			return err
		}
		payload["previous"] = previous
	}
	if a.agentDraft.buildNew {
		payload["build_new"] = true
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	if err := c.addOwnTimeZone(cmd.Context(), payload, ""); err != nil {
		return err
	}
	job, err := draft(cmd.Context(), c, "custom-agents/draft", payload)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, job.Agent, func(b draftBody) error {
		if b.Draft == nil {
			out.line("Custom agents that already watch this (use --build-new to draft another):")
			for _, e := range b.Existing {
				out.line("%s  %s  %s", text(e.ID), text(e.Name), text(e.State))
			}
			return nil
		}
		d := b.Draft
		out.line("Draft %d: %s", d.Number, text(d.Name))
		out.line("reads: %s", joinOrNone(d.DatasourceUIDs))
		for _, t := range d.Triggers {
			out.line("wakes on: %s", text(describeDraftTrigger(t)))
		}
		out.line("budget per run: %s  budget per month: %s", limitText(d.CostCapUSD), limitText(d.MonthlyCapUSD))
		if len(d.Changed) > 0 {
			out.line("changed: %s", strings.Join(d.Changed, ", "))
		}
		for _, left := range d.LeftOut {
			out.line("left out: %s", text(left))
		}
		return nil
	})
}

func readPreviousDraft(path string) (json.RawMessage, error) {
	raw, err := readUserFile(path)
	if err != nil {
		return nil, err
	}
	var whole map[string]json.RawMessage
	if err := json.Unmarshal(raw, &whole); err != nil {
		return nil, usagef("--previous-file must hold a draft as JSON: %v", err)
	}
	draft, answered := whole["draft"]
	switch {
	case !answered:
		return raw, nil
	case string(draft) == "null":
		return nil, usagef("--previous-file holds an answer with no draft, because custom agents already watch this; draft again with --build-new to get one")
	}
	return draft, nil
}

func joinOrNone(items []string) string {
	if len(items) == 0 {
		return "everything you can read"
	}
	return text(strings.Join(items, ", "))
}

func describeDraftTrigger(t draftTriggerRow) string {
	switch {
	case t.Rule != nil:
		return t.Rule.Service + " " + t.Rule.Signal + " " + t.Rule.Comparison + " " + strconv.FormatFloat(t.Rule.Threshold, 'g', -1, 64)
	case t.Event != nil:
		return strings.Join(t.Event.Types, ", ")
	case t.Schedule != nil:
		return t.Schedule.words(" seconds")
	}
	return t.Kind
}
