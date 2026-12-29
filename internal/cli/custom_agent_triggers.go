package cli

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/observebase/observebase/internal/cronspec"
)

const maxWakePage = 100

type triggerFlags struct {
	kind             string
	agentDatasources []string
	budget           float64
	window           string
	eventTypes       []string
	dashboard        string
	folder           string
	observation      string
	alertRule        string
	datasource       string
	signal           string
	service          string
	comparison       string
	threshold        float64
	hold             int
	interval         int
	cron             string
	timeZone         string
	cooldown         int
	state            string
	pageOptions      pageOptions
	wakesTrigger     string
}

type triggerRow struct {
	ID              string `json:"id"`
	Kind            string `json:"kind"`
	State           string `json:"state"`
	CooldownSeconds int    `json:"cooldown_seconds"`
	Event           *struct {
		Types []string `json:"types"`
	} `json:"event"`
	Rule *struct {
		Signal     string  `json:"signal"`
		Service    string  `json:"service"`
		Comparison string  `json:"comparison"`
		Threshold  float64 `json:"threshold"`
	} `json:"rule"`
	Schedule   *scheduleRow `json:"schedule"`
	RuleStatus *struct {
		State string `json:"state"`
	} `json:"rule_status"`
	LastFiring *wakeRow `json:"last_firing"`
}

type scheduleRow struct {
	Cron            string `json:"cron"`
	TimeZone        string `json:"time_zone"`
	IntervalSeconds int    `json:"interval_seconds"`
}

func (s scheduleRow) words(unit string) string {
	if s.Cron != "" {
		return cronspec.Words(s.Cron, s.TimeZone)
	}
	return "every " + strconv.Itoa(s.IntervalSeconds) + unit
}

type wakeRow struct {
	ID         string  `json:"id"`
	TriggerID  string  `json:"trigger_id"`
	FiredAt    string  `json:"fired_at"`
	Outcome    string  `json:"outcome"`
	ReasonText *string `json:"reason_text"`
	Summary    string  `json:"summary"`
	RunID      *string `json:"run_id"`
}

type triggerListBody struct {
	Triggers []triggerRow `json:"triggers"`
}

type wakeListBody struct {
	Wakes      []wakeRow `json:"wakes"`
	NextCursor *string   `json:"next_cursor"`
}

type backtestBody struct {
	Kind          string   `json:"kind"`
	From          string   `json:"from"`
	Matching      int      `json:"matching"`
	WouldWake     int      `json:"would_wake"`
	Truncated     bool     `json:"truncated"`
	NoData        bool     `json:"no_data"`
	EstimatedUSD  *float64 `json:"estimated_spend_usd"`
	UpperBoundUSD *float64 `json:"upper_bound_spend_usd"`
}

func (a *app) agentsTriggersCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "triggers",
		Short: "List, add, change, backtest and delete the triggers that wake a custom agent",
		Long:  "triggers manages what wakes a custom agent: an event in the activity log, a rule on one service's signal, or a schedule.\nA wake runs the agent as its owner, like run, and is refused with a reason when the agent is paused, over budget or stopped.\nOn a server with a real model provider a new trigger starts paused until you set it active.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.triggersListCommand(), a.triggersWriteCommand("create"), a.triggersWriteCommand("update"), a.triggersWriteCommand("backtest"), a.triggersDeleteCommand())
	return cmd
}

func addTriggerFlags(cmd *cobra.Command, f *triggerFlags, kindRequired bool) {
	flags := cmd.Flags()
	if kindRequired {
		flags.StringVar(&f.kind, "kind", "", "event, rule or schedule")
	}
	flags.StringSliceVar(&f.eventTypes, "event-type", nil, "event trigger: an activity event type such as dashboard.version_created, comma separated or repeated")
	flags.StringVar(&f.dashboard, "dashboard", "", "event trigger: only events on this dashboard id")
	flags.StringVar(&f.folder, "folder", "", "event trigger: only events in this folder id")
	flags.StringVar(&f.observation, "observation", "", "event trigger: only events on this observation id")
	flags.StringVar(&f.alertRule, "alert-rule", "", "event trigger: only alerts of this alert rule id")
	flags.StringVar(&f.datasource, "datasource", "", "rule trigger: the Prometheus datasource uid holding span metrics")
	flags.StringVar(&f.signal, "signal", "", "rule trigger: error_rate, p95_latency_ms or request_rate")
	flags.StringVar(&f.service, "service", "", "rule trigger: the service name")
	flags.StringVar(&f.comparison, "comparison", "", "rule trigger: above or below")
	flags.Float64Var(&f.threshold, "threshold", 0, "rule trigger: the value to compare against")
	flags.IntVar(&f.hold, "hold", 0, "rule trigger: seconds the signal must stay past the threshold, default 0")
	flags.StringVar(&f.cron, "cron", "", "schedule trigger: when to run, as five fields (minute, hour, day of month, month, day of week) or @hourly, @daily, @weekly or @monthly")
	flags.StringVar(&f.timeZone, "time-zone", "", "schedule trigger: the IANA time zone of --cron, such as Asia/Kolkata")
	flags.IntVar(&f.interval, "interval", 0, "rule or schedule trigger: seconds between reads or runs, at least 60")
	flags.IntVar(&f.cooldown, "cooldown", 0, "seconds of quiet after a wake, default 1800 (none for a schedule)")
	flags.StringVar(&f.state, "state", "", "active or paused")
}

func (f triggerFlags) payload(cmd *cobra.Command, withKind bool) map[string]any {
	flags := cmd.Flags()
	payload := map[string]any{}
	if withKind {
		payload["kind"] = f.kind
	}
	if event := f.event(cmd); event != nil {
		payload["event"] = event
	}
	if f.ruleGiven(cmd) {
		rule := map[string]any{"datasource_uid": f.datasource, "signal": f.signal, "service": f.service, "comparison": f.comparison, "threshold": f.threshold, "hold_seconds": f.hold}
		if flags.Changed("interval") {
			rule["interval_seconds"] = f.interval
		}
		payload["rule"] = rule
	} else if schedule := f.schedule(cmd); len(schedule) > 0 {
		payload["schedule"] = schedule
	}
	if flags.Changed("cooldown") {
		payload["cooldown_seconds"] = f.cooldown
	}
	if flags.Changed("state") {
		payload["state"] = f.state
	}
	return payload
}

func (f triggerFlags) schedule(cmd *cobra.Command) map[string]any {
	schedule := map[string]any{}
	for flag, field := range map[string]struct {
		name  string
		value any
	}{"cron": {"cron", f.cron}, "time-zone": {"time_zone", f.timeZone}, "interval": {"interval_seconds", f.interval}} {
		if cmd.Flags().Changed(flag) {
			schedule[field.name] = field.value
		}
	}
	return schedule
}

func (f triggerFlags) event(cmd *cobra.Command) map[string]any {
	event := map[string]any{}
	for flag, scope := range map[string]struct{ field, id string }{
		"dashboard": {"dashboard_id", f.dashboard}, "folder": {"folder_id", f.folder},
		"observation": {"observation_id", f.observation}, "alert-rule": {"alert_rule_id", f.alertRule},
	} {
		if cmd.Flags().Changed(flag) {
			event[scope.field] = nullIfEmpty(scope.id)
		}
	}
	if len(event) == 0 && !cmd.Flags().Changed("event-type") {
		return nil
	}
	event["types"] = append([]string{}, f.eventTypes...)
	return event
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (f triggerFlags) ruleGiven(cmd *cobra.Command) bool {
	for _, flag := range []string{"datasource", "signal", "service", "comparison", "threshold", "hold"} {
		if cmd.Flags().Changed(flag) {
			return true
		}
	}
	return f.kind == "rule"
}

func (a *app) triggersListCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "list <custom-agent-id>",
		Short: "List the triggers of a custom agent with their last firing",
		Args:  exactArgs(1, "one custom agent id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.get(cmd.Context(), "custom-agents/"+id+"/triggers", nil)
			if err != nil {
				return err
			}
			out := a.output()
			return render(out, data, func(body triggerListBody) error {
				rows := make([][]string, 0, len(body.Triggers))
				for _, t := range body.Triggers {
					rows = append(rows, []string{text(t.ID), text(t.Kind), text(t.State), describeTrigger(t), lastFiring(t.LastFiring)})
				}
				out.table([]string{"ID", "KIND", "STATE", "WHEN", "LAST FIRING"}, rows)
				return nil
			})
		},
	}
}

func describeTrigger(t triggerRow) string {
	switch {
	case t.Event != nil:
		return text(strings.Join(t.Event.Types, ", "))
	case t.Rule != nil:
		status := "-"
		if t.RuleStatus != nil {
			status = t.RuleStatus.State
		}
		return text(fmt.Sprintf("%s for %s %s %g (%s)", t.Rule.Signal, t.Rule.Service, t.Rule.Comparison, t.Rule.Threshold, status))
	case t.Schedule != nil:
		return text(t.Schedule.words("s"))
	}
	return "-"
}

func lastFiring(w *wakeRow) string {
	if w == nil {
		return "-"
	}
	if w.Outcome == "woke" {
		return "woke " + when(w.FiredAt)
	}
	return text("refused " + when(w.FiredAt) + ": " + orReason(w.ReasonText))
}

func orReason(r *string) string {
	if r == nil {
		return "-"
	}
	return *r
}

func (a *app) triggersWriteCommand(verb string) *cobra.Command {
	args := exactArgs(1, "one custom agent id")
	use := verb + " <custom-agent-id> --kind event|rule|schedule [flags]"
	short := "Add a trigger to a custom agent"
	long := "create adds a trigger that wakes the agent as its owner.\nAn event trigger needs --event-type, a rule needs --datasource, --signal, --service, --comparison and --threshold, and a schedule needs --cron with --time-zone, or --interval.\nUse backtest first to see how often it would have woken the agent over the last 7 days.\nIt needs the owner as an Editor, or an Admin."
	example := "  observebase agents triggers create <id> --kind rule --datasource prom --signal error_rate --service checkout --comparison above --threshold 5 --hold 300\n  observebase agents triggers create <id> --kind event --event-type dashboard.version_created --folder <folder-id>\n  observebase agents triggers create <id> --kind schedule --cron '0 2 * * *' --time-zone Asia/Kolkata"
	switch verb {
	case "update":
		args = exactArgs(2, "a custom agent id and a trigger id")
		use = "update <custom-agent-id> <trigger-id> [flags]"
		short = "Change, pause or resume a trigger"
		long = "update changes only what you give: a filter replaces that whole filter, --cooldown the quiet time and --state active or paused.\nA changed filter or a resume restarts the trigger.\nIt needs the owner as an Editor, or an Admin."
		example = "  observebase agents triggers update <id> <trigger-id> --state active"
	case "backtest":
		short = "Replay a draft trigger over a past window"
		long = "backtest takes the same flags as create and saves nothing.\nIt replays the last 7 days, or the --window you give, from 1h to 30d.\nIt prints how many times the trigger would have woken the agent and the model spend that would have cost, as an estimate from the agent's past runs and as an upper bound from its per-run budget."
		example = "  observebase agents triggers backtest <id> --kind rule --datasource prom --signal error_rate --service checkout --comparison above --threshold 5"
	}
	if verb == "backtest" {
		args = rangeArgs(0, 1, "one custom agent id, or none for an agent that is not saved yet")
		use = "backtest [custom-agent-id] --kind event|rule|schedule [flags]"
		long += "\nWithout an id it tests a trigger for an agent that is not saved yet, as you: give the datasources that agent would read with --agent-datasource and its per-run budget with --budget.\nThat form has no estimate, since the agent has no runs, only the upper bound."
		example += "\n  observebase agents triggers backtest --agent-datasource prom --budget 2 --kind rule --datasource prom --signal error_rate --service checkout --comparison above --threshold 5"
	}
	cmd := &cobra.Command{Use: use, Short: short, Long: long, Example: example, Args: args}
	addTriggerFlags(cmd, &a.triggerFlags, verb != "update")
	if verb == "backtest" {
		cmd.Flags().StringSliceVar(&a.triggerFlags.agentDatasources, "agent-datasource", nil, "without an id: a datasource uid the unsaved agent would read, comma separated or repeated")
		cmd.Flags().Float64Var(&a.triggerFlags.budget, "budget", 0, "without an id: the unsaved agent's budget per run in US dollars, for the upper bound")
		cmd.Flags().StringVar(&a.triggerFlags.window, "window", "", "how far back to replay, such as 24h, 7d or 30d; default 7d")
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error { return a.runTriggersWrite(cmd, args, verb) }
	return cmd
}

func (a *app) runTriggersWrite(cmd *cobra.Command, args []string, verb string) error {
	if verb == "backtest" && len(args) == 0 {
		return a.runDraftBacktest(cmd)
	}
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	path := "custom-agents/" + id + "/triggers"
	payload := a.triggerFlags.payload(cmd, verb != "update")
	if verb != "update" && a.triggerFlags.kind == "" {
		return usagef("--kind event, rule or schedule is required")
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	out := a.output()
	switch verb {
	case "backtest":
		query, err := a.triggerFlags.windowQuery()
		if err != nil {
			return err
		}
		data, err := c.postWithQuery(cmd.Context(), path+"/backtest", query, payload)
		if err != nil {
			return err
		}
		return render(out, data, printBacktest(out))
	case "update":
		if len(payload) == 0 {
			return usagef("give at least one thing to change, such as --state, --cooldown or a filter flag")
		}
		trigger, err := parseID(args[1])
		if err != nil {
			return err
		}
		data, err := c.patch(cmd.Context(), path+"/"+trigger, payload)
		if err != nil {
			return err
		}
		a.reportCustomAgent(data, "Updated trigger %s", trigger)
		return nil
	}
	data, err := c.post(cmd.Context(), path, payload)
	if err != nil {
		return err
	}
	return render(out, data, func(t triggerRow) error {
		out.notice("Added trigger %s", text(t.ID))
		out.line("%s  %s", text(t.ID), text(t.State))
		return nil
	})
}

func truncatedNote(truncated bool) string {
	if truncated {
		return " (counted up to the first 1000 events)"
	}
	return ""
}

func money(v *float64) string {
	if v == nil {
		return "unknown, the agent has no priced run yet"
	}
	return fmt.Sprintf("$%.2f", *v)
}

func (a *app) triggersDeleteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <custom-agent-id> <trigger-id>",
		Short: "Delete a trigger and its wake history",
		Long:  "delete removes the trigger.\nIt needs the owner as an Editor, or an Admin.",
		Args:  exactArgs(2, "a custom agent id and a trigger id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			trigger, err := parseID(args[1])
			if err != nil {
				return err
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			if _, err := c.delete(cmd.Context(), "custom-agents/"+id+"/triggers/"+trigger); err != nil {
				return err
			}
			if !a.json {
				a.output().confirm("Deleted trigger %s", text(trigger))
			}
			return nil
		},
	}
}

func (a *app) agentsWakesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "wakes <custom-agent-id> [--trigger <trigger-id>]",
		Short: "List when triggers woke a custom agent and when a wake was refused",
		Long:  "wakes lists the agent's trigger firings, newest first.\nA refused wake shows why: the agent was paused, over budget or stopped, a cooldown or duplicate held it back, or the hop limit of 3 was reached.",
		Args:  exactArgs(1, "one custom agent id"),
		RunE:  a.runAgentsWakes,
	}
	addPageFlags(cmd, &a.triggerFlags.pageOptions, maxWakePage)
	cmd.Flags().StringVar(&a.triggerFlags.wakesTrigger, "trigger", "", "only the wakes of this trigger id")
	return cmd
}

func (a *app) runAgentsWakes(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	if err := a.triggerFlags.pageOptions.check(); err != nil {
		return err
	}
	query := a.triggerFlags.pageOptions.query()
	if a.triggerFlags.wakesTrigger != "" {
		trigger, err := parseID(a.triggerFlags.wakesTrigger)
		if err != nil {
			return err
		}
		query.Set("trigger_id", trigger)
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.getPages(cmd.Context(), "custom-agents/"+id+"/wakes", query, a.triggerFlags.pageOptions.all)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page wakeListBody) error {
		rows := make([][]string, 0, len(page.Wakes))
		for _, w := range page.Wakes {
			rows = append(rows, []string{text(w.ID), text(w.TriggerID), when(w.FiredAt), text(w.Outcome), text(orReason(w.ReasonText)), text(w.Summary)})
		}
		out.table([]string{"ID", "TRIGGER", "WHEN", "OUTCOME", "REASON", "CAUSE"}, rows)
		pageFooter(out, len(page.Wakes), nil, page.NextCursor)
		return nil
	})
}

func printBacktest(out *output) func(backtestBody) error {
	return func(b backtestBody) error {
		if b.NoData {
			out.line("the datasource holds no span metrics for this rule")
			return nil
		}
		out.line("matched %d, would have woken the agent %d times since %s%s", b.Matching, b.WouldWake, when(b.From), truncatedNote(b.Truncated))
		out.line("estimated model spend: %s  upper bound: %s", money(b.EstimatedUSD), limitText(b.UpperBoundUSD))
		return nil
	}
}

func (a *app) runDraftBacktest(cmd *cobra.Command) error {
	if a.triggerFlags.kind == "" {
		return usagef("--kind event, rule or schedule is required")
	}
	body := map[string]any{"trigger": a.triggerFlags.payload(cmd, true)}
	if a.triggerFlags.agentDatasources != nil {
		body["datasource_uids"] = a.triggerFlags.agentDatasources
	}
	if cmd.Flags().Changed("budget") {
		body["cost_cap_usd"] = a.triggerFlags.budget
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	query, err := a.triggerFlags.windowQuery()
	if err != nil {
		return err
	}
	data, err := c.postWithQuery(cmd.Context(), "custom-agents/backtest", query, body)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, printBacktest(out))
}

func (f *triggerFlags) windowQuery() (url.Values, error) {
	if f.window == "" {
		return nil, nil
	}
	window, err := windowOf(f.window)
	if err != nil || window < time.Hour || window > 30*24*time.Hour {
		return nil, usagef("--window must be a duration from 1h to 30d, such as 24h, 7d or 30d")
	}
	return url.Values{"window_seconds": {strconv.Itoa(int(window.Seconds()))}}, nil
}

func windowOf(raw string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(raw, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n <= 0 || n > 30 {
			return 0, errors.New("not a number of days up to 30")
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return time.ParseDuration(raw)
}
