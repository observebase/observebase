package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	maxCustomAgentPage  = 100
	maxInstructionBytes = 256 << 10
)

var customAgentStates = []string{"active", "paused", "paused_budget", "paused_admin", "stopped_lost_access", "unreachable"}

const customAgentStateList = "active, paused, paused_budget, paused_admin, stopped_lost_access or unreachable"

var agentKinds = []string{"builtin", "custom", "mcp", "service_account", "a2a"}

const agentKindList = "builtin, custom, mcp, service_account or a2a"

type customAgentListOptions struct {
	pageOptions
	kind  string
	owner string
	state string
	q     string
}

type customAgentFlags struct {
	name         string
	instructions string
	instrFile    string
	datasources  []string
	folders      []string
	tools        []string
	tellUsers    []string
	tellTeams    []string
	model        string
	effort       string
	budget       dollarLimit
	monthly      dollarLimit
	triggersFile string
	buildNew     bool
}

type customAgentRow struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	State       string  `json:"state"`
	StateReason *string `json:"state_reason"`
	Owner       struct {
		Name string `json:"name"`
	} `json:"owner"`
	Model         *string  `json:"model"`
	Effort        *string  `json:"effort"`
	CostCapUSD    *float64 `json:"cost_cap_usd"`
	MonthlyCapUSD *float64 `json:"monthly_cap_usd"`
	SpentUSD      float64  `json:"spent_this_month_usd"`
	ObservationID *string  `json:"observation_id"`
	UpdatedAt     string   `json:"updated_at"`
	Instructions  *string  `json:"instructions"`
	Datasources   []string `json:"datasource_uids"`
	Folders       []string `json:"folder_ids"`
	Tools         []string `json:"tools"`
	Runs          *[]struct {
		ID          string  `json:"id"`
		State       string  `json:"state"`
		CreatedAt   string  `json:"created_at"`
		FailureCode *string `json:"failure_code"`
	} `json:"runs"`
}

type agentListRow struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	State string `json:"state"`
	Owner *struct {
		Name string `json:"name"`
	} `json:"owner"`
	LastRun *struct {
		State     string `json:"state"`
		CreatedAt string `json:"created_at"`
	} `json:"last_run"`
	MonthCostUSD      *float64 `json:"month_cost_usd"`
	MonthUnpricedRuns int      `json:"month_unpriced_runs"`
}

type agentListBody struct {
	Agents     []agentListRow `json:"agents"`
	NextCursor *string        `json:"next_cursor"`
	TotalCount *int           `json:"total_count"`
}

type customAgentsMovedBody struct {
	Changed int `json:"changed"`
}

type customAgentStartedBody struct {
	RunID string `json:"run_id"`
	State string `json:"state"`
}

func (a *app) agentsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agents",
		Short: "List, save, change, pause, resume, run and delete custom agents",
		Long:  "agents manages the custom agents of the Agent Studio: standing instructions that the Observer follows when someone runs them.\nA custom agent has one observation, where its answers land, and runs only when you run it.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.agentsListCommand(), a.agentsGetCommand(), a.agentsCreateCommand(), a.agentsAddCommand(), a.agentsDraftCommand(), a.agentsUpdateCommand(), a.agentsMoveCommand("pause", "Pause an active custom agent", "pause stops Run now and ends any run already waiting for the agent.\nIt needs the owner or an Admin."),
		a.agentsMoveCommand("resume", "Resume a paused or stopped custom agent", "resume checks again that the owner can read the agent's scope.\nIt needs the owner as an Editor, or an Admin."), a.agentsRunCommand(), a.agentsDeleteCommand(), a.agentsTriggersCommand(), a.agentsWakesCommand(), a.agentsVersionsCommand(), a.agentsRunWaitCommand(),
		a.agentsMoveAllCommand("pause-all", "Pause every custom agent in the workspace", "pause-all moves every active and budget-paused custom agent to paused_admin, so only a user's run starts them until resume-all.\nIt needs the Admin role, and no agent or MCP tool can do it."),
		a.agentsMoveAllCommand("resume-all", "Resume every custom agent an Admin paused", "resume-all makes every paused_admin custom agent active again.\nIt needs the Admin role, and no agent or MCP tool can do it."))
	return cmd
}

func (a *app) agentsListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list [--q <text>] [--kind " + agentKindList + "] [--owner <id>] [--state active|paused|paused_budget|paused_admin|stopped_lost_access|unreachable]",
		Short: "List every agent you can see: Observer, saved, connected and A2A agents and service accounts",
		Long:  "list shows one row per agent with its kind, owner, state, last run and this month's cost.\nA cost of `unknown` means finished runs exist and none has a recorded cost; the count of runs without one follows it.",
		Args:  noArgs,
		RunE:  a.runAgentsList,
	}
	addNumberedPageFlags(cmd, &a.agentList.pageOptions, maxCustomAgentPage)
	cmd.Flags().StringVar(&a.agentList.kind, "kind", "", "only agents of this kind: "+agentKindList)
	cmd.Flags().StringVar(&a.agentList.owner, "owner", "", "only agents this user or service account owns, by id")
	cmd.Flags().StringVar(&a.agentList.state, "state", "", "only agents in this state: "+customAgentStateList)
	cmd.Flags().StringVar(&a.agentList.q, "q", "", "only agents whose name contains this text, ignoring case")
	return cmd
}

func (o *customAgentListOptions) listQuery() (url.Values, error) {
	if err := o.check(); err != nil {
		return nil, err
	}
	query := o.query()
	if o.q != "" {
		query.Set("q", o.q)
	}
	if kind := o.kind; kind != "" {
		if !containsString(agentKinds, kind) {
			return nil, usagef("--kind must be %s, not %q", agentKindList, text(kind))
		}
		query.Set("kind", kind)
	}
	if owner := o.owner; owner != "" {
		id, err := parseID(owner)
		if err != nil {
			return nil, err
		}
		query.Set("owner", id)
	}
	if state := o.state; state != "" {
		if !containsString(customAgentStates, state) {
			return nil, usagef("--state must be %s, not %q", customAgentStateList, text(state))
		}
		query.Set("state", state)
	}
	return query, nil
}

func (a *app) runAgentsList(cmd *cobra.Command, _ []string) error {
	query, err := a.agentList.listQuery()
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.getPages(cmd.Context(), "agents", query, a.agentList.all)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page agentListBody) error {
		rows := make([][]string, 0, len(page.Agents))
		for _, g := range page.Agents {
			owner, last := "-", "-"
			if g.Owner != nil {
				owner = text(g.Owner.Name)
			}
			if g.LastRun != nil {
				last = g.LastRun.State + " " + when(g.LastRun.CreatedAt)
			}
			rows = append(rows, []string{text(g.ID), g.Kind, text(g.Name), owner, g.State, last, monthCost(g)})
		}
		out.table([]string{"ID", "KIND", "NAME", "OWNER", "STATE", "LAST RUN", "MONTH COST"}, rows)
		a.agentList.footer(out, len(page.Agents), page.TotalCount, page.NextCursor)
		return nil
	})
}

func monthCost(g agentListRow) string {
	cost := "unknown"
	if g.MonthCostUSD != nil {
		cost = money(g.MonthCostUSD)
	}
	if g.MonthUnpricedRuns > 0 {
		return fmt.Sprintf("%s (%d without a cost)", cost, g.MonthUnpricedRuns)
	}
	return cost
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func (a *app) agentsGetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "get <custom-agent-id>",
		Short: "Show one custom agent with its last runs",
		Long:  "get prints the agent's owner, state, scope, tools, model and budget, its observation and, for the owner and Admins, its last runs.\nSomeone who cannot read the agent's observation gets only its name, state and owner.",
		Args:  exactArgs(1, "one custom agent id"),
		RunE:  a.runAgentsGet,
	}
}

func (a *app) runAgentsGet(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.get(cmd.Context(), "custom-agents/"+id, nil)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(s customAgentRow) error {
		out.line("%s  %s  %s%s", text(s.ID), text(s.Name), text(s.State), reasonSuffix(s.StateReason))
		out.line("owner: %s", text(s.Owner.Name))
		if s.Instructions == nil {
			return nil
		}
		out.line("instructions: %s", text(*s.Instructions))
		out.line("datasources: %s", listOrAll(s.Datasources))
		out.line("folders: %s", listOrAll(s.Folders))
		out.line("tools: %s", listOrNone(s.Tools))
		out.line("model: %s  effort: %s  budget per run: %s  budget per month: %s  spent this month: $%.2f", orDash(s.Model), orDash(s.Effort), limitText(s.CostCapUSD), limitText(s.MonthlyCapUSD), s.SpentUSD)
		out.line("observation: %s", orDash(s.ObservationID))
		if s.Runs != nil {
			rows := make([][]string, 0, len(*s.Runs))
			for _, r := range *s.Runs {
				rows = append(rows, []string{text(r.ID), text(r.State), when(r.CreatedAt), orDash(r.FailureCode)})
			}
			out.table([]string{"RUN", "STATE", "STARTED", "FAILURE"}, rows)
		}
		return nil
	})
}

func listOrAll(list []string) string {
	if len(list) == 0 {
		return "everything the owner can read"
	}
	return text(strings.Join(list, ", "))
}

func listOrNone(list []string) string {
	if len(list) == 0 {
		return "none besides save_answer, note_hypotheses, list_more_tools, react, unreact and whats_changed"
	}
	return text(strings.Join(list, ", "))
}

func tellTeamIsTellUserGroup(_ *pflag.FlagSet, name string) pflag.NormalizedName {
	if name == "tell-team" {
		name = "tell-user-group"
	}
	return pflag.NormalizedName(name)
}

func addAgentFlags(cmd *cobra.Command, f *customAgentFlags, replacing bool) {
	flags := cmd.Flags()
	verb := "the"
	if replacing {
		verb = "replaces all the"
	}
	flags.StringVar(&f.name, "name", "", "the name, 1 to 120 characters, unique ignoring case")
	flags.StringVar(&f.instructions, "instructions", "", "what to watch and what is worth reporting")
	flags.StringVar(&f.instrFile, "instructions-file", "", "read the instructions from this file, or - for standard input")
	flags.StringSliceVar(&f.datasources, "datasource", nil, verb+" datasource uids a run may read, comma separated or repeated; none for all the owner can read")
	flags.StringSliceVar(&f.folders, "folder", nil, verb+" folder ids a run may read, comma separated or repeated")
	flags.StringSliceVar(&f.tools, "tool", nil, verb+" tools a run may call besides save_answer, note_hypotheses, list_more_tools, react, unreact and whats_changed")
	flags.StringSliceVar(&f.tellUsers, "tell-user", nil, verb+" user ids the answers are for")
	flags.SetNormalizeFunc(tellTeamIsTellUserGroup)
	flags.StringSliceVar(&f.tellTeams, "tell-user-group", nil, verb+" user group ids the answers are for")
	flags.StringVar(&f.model, "model", "", "the model its runs use (observebase models lists them); empty clears it on update")
	flags.StringVar(&f.effort, "effort", "", "the effort its runs use; empty clears it on update")
	flags.Var(&f.budget, "budget", "the most one run may cost in US dollars; empty for no limit, the default")
	flags.Var(&f.monthly, "monthly-budget", "what its runs may cost in a calendar month (UTC) in US dollars; default 50, empty for no budget; once it is spent the agent starts no run until the month turns or you raise it")
}

func (a *app) readInstructions(cmd *cobra.Command, f customAgentFlags) (*string, error) {
	changed := cmd.Flags().Changed("instructions")
	if changed && f.instrFile != "" {
		return nil, usagef("--instructions and --instructions-file exclude each other")
	}
	if f.instrFile == "" {
		if !changed {
			return nil, nil
		}
		return &f.instructions, nil
	}
	var raw []byte
	var err error
	if f.instrFile == "-" {
		raw, err = io.ReadAll(io.LimitReader(a.std.In, maxInstructionBytes+1))
		if err == nil && len(raw) > maxInstructionBytes {
			err = fmt.Errorf("more than %d bytes", maxInstructionBytes)
		}
	} else {
		raw, err = os.ReadFile(f.instrFile)
	}
	if err != nil {
		return nil, usagef("cannot read the instructions: %v", err)
	}
	text := strings.TrimSpace(string(raw))
	return &text, nil
}

func (f customAgentFlags) payload(cmd *cobra.Command, instructions *string) map[string]any {
	payload := map[string]any{}
	if cmd.Flags().Changed("name") {
		payload["name"] = f.name
	}
	if instructions != nil {
		payload["instructions"] = *instructions
	}
	for flag, field := range map[string]string{"datasource": "datasource_uids", "folder": "folder_ids", "tool": "tools", "tell-user": "tell_user_ids", "tell-user-group": "tell_team_ids"} {
		if cmd.Flags().Changed(flag) {
			payload[field] = f.sliceOf(flag)
		}
	}
	if cmd.Flags().Changed("model") {
		payload["model"] = f.model
	}
	if cmd.Flags().Changed("effort") {
		payload["effort"] = f.effort
	}
	if cmd.Flags().Changed("budget") {
		payload["cost_cap_usd"] = f.budget.usd
	}
	if cmd.Flags().Changed("monthly-budget") {
		payload["monthly_cap_usd"] = f.monthly.usd
	}
	return payload
}

type dollarLimit struct{ usd *float64 }

func (l *dollarLimit) Set(raw string) error {
	if strings.TrimSpace(raw) == "" {
		l.usd = nil
		return nil
	}
	usd, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return errors.New("must be a number of US dollars, or empty for no limit")
	}
	l.usd = &usd
	return nil
}

func (l *dollarLimit) String() string {
	if l.usd == nil {
		return ""
	}
	return strconv.FormatFloat(*l.usd, 'g', -1, 64)
}

func (*dollarLimit) Type() string { return "dollars" }

func limitText(usd *float64) string {
	if usd == nil {
		return "no limit"
	}
	return fmt.Sprintf("$%.2f", *usd)
}

func (f customAgentFlags) sliceOf(flag string) []string {
	var list []string
	switch flag {
	case "datasource":
		list = f.datasources
	case "folder":
		list = f.folders
	case "tool":
		list = f.tools
	case "tell-user":
		list = f.tellUsers
	default:
		list = f.tellTeams
	}
	if list == nil {
		return []string{}
	}
	return list
}

func (a *app) agentsCreateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create --name <name> (--instructions <text> | --instructions-file <path>) [flags]",
		Short: "Save an agent that runs when you ask or when its triggers fire",
		Long:  "create saves an agent owned by whoever signs in, which is the service account behind the key.\nIt makes the agent's one observation, named after the agent, where its answers land.\nWith no --datasource or --folder a run may read everything the owner can read, and a run may call only the tools given with --tool besides save_answer, note_hypotheses, list_more_tools, react, unreact and whats_changed.\nIt needs the Editor role.",
		Example: "  observebase agents create --name \"Checkout watcher\" --instructions \"Watch checkout for error spikes and report what changed\" --datasource loki --tool query_range --tool log_patterns --budget 2\n" +
			"  observebase agents create --name Nightly --instructions-file instructions.md --model anthropic/claude-sonnet-5-5 --effort high\n" +
			"  observebase agents create --name Checkout --instructions-file instructions.md --triggers-file triggers.json",
		Args: noArgs,
		RunE: a.runAgentsCreate,
	}
	addAgentFlags(cmd, &a.agentSave, false)
	cmd.Flags().StringVar(&a.agentSave.triggersFile, "triggers-file", "", "read the agent's triggers from this JSON file, a list of trigger bodies as in observebase agents triggers create; they are saved with the agent or not at all")
	cmd.Flags().BoolVar(&a.agentSave.buildNew, "build-new", false, "record that the agent was built although a custom agent already watches the same rule, as a draft made with --build-new says")
	return cmd
}

func readTriggers(path string) ([]map[string]any, error) {
	raw, err := readUserFile(path)
	if err != nil {
		return nil, err
	}
	var triggers []map[string]any
	if err := json.Unmarshal(raw, &triggers); err != nil {
		return nil, usagef("--triggers-file must hold a JSON list of trigger bodies: %v", err)
	}
	return triggers, nil
}

func (a *app) runAgentsCreate(cmd *cobra.Command, _ []string) error {
	instructions, err := a.readInstructions(cmd, a.agentSave)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.agentSave.name) == "" {
		return usagef("--name <name> is required")
	}
	if instructions == nil {
		return usagef("--instructions <text> or --instructions-file <path> is required")
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	payload := a.agentSave.payload(cmd, instructions)
	if a.agentSave.triggersFile != "" {
		if payload["triggers"], err = readTriggers(a.agentSave.triggersFile); err != nil {
			return err
		}
	}
	if a.agentSave.buildNew {
		payload["build_new"] = true
	}
	data, err := c.post(cmd.Context(), "custom-agents", payload)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(saved customAgentRow) error {
		out.notice("Custom agent %s", text(saved.ID))
		out.line("%s", text(saved.Name))
		return nil
	})
}

func (a *app) agentsUpdateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update <custom-agent-id> [flags]",
		Short: "Change a custom agent",
		Long:  "update changes only the fields whose flags you give.\nA list flag replaces the whole list, so repeat the entries to keep, and --model \"\" or --effort \"\" clears that choice.\n--budget \"\" or --monthly-budget \"\" removes that limit.\nThe scope, tools and model are checked again against the owner.\nIt needs the owner as an Editor, or an Admin.",
		Example: "  observebase agents update <id> --tool query_range --tool list_dashboards\n" +
			"  observebase agents update <id> --budget 5 --model \"\"",
		Args: exactArgs(1, "one custom agent id"),
		RunE: a.runAgentsUpdate,
	}
	addAgentFlags(cmd, &a.agentUpdate, true)
	return cmd
}

func (a *app) runAgentsUpdate(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	instructions, err := a.readInstructions(cmd, a.agentUpdate)
	if err != nil {
		return err
	}
	payload := a.agentUpdate.payload(cmd, instructions)
	if len(payload) == 0 {
		return usagef("give at least one field to change, such as --name, --instructions, --tool, --budget or --monthly-budget")
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.patch(cmd.Context(), "custom-agents/"+id, payload)
	if err != nil {
		return err
	}
	a.reportCustomAgent(data, "Updated custom agent %s", id)
	return nil
}

func (a *app) reportCustomAgent(data []byte, format, id string) {
	out := a.output()
	if a.json {
		out.body(data)
		return
	}
	out.confirm(format, text(id))
}

func (a *app) agentsMoveCommand(verb, short, long string) *cobra.Command {
	return &cobra.Command{
		Use:   verb + " <custom-agent-id>",
		Short: short,
		Long:  long,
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
			data, err := c.post(cmd.Context(), "custom-agents/"+id+"/"+verb, struct{}{})
			if err != nil {
				return err
			}
			a.reportCustomAgent(data, fmt.Sprintf("%s custom agent %%s", pastTense(verb)), id)
			return nil
		},
	}
}

func (a *app) agentsMoveAllCommand(verb, short, long string) *cobra.Command {
	return &cobra.Command{
		Use:   verb,
		Short: short,
		Long:  long,
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.post(cmd.Context(), "custom-agents/"+verb, struct{}{})
			if err != nil {
				return err
			}
			out := a.output()
			return render(out, data, func(moved customAgentsMovedBody) error {
				out.line("%d custom agents changed", moved.Changed)
				return nil
			})
		},
	}
}

func pastTense(verb string) string {
	return strings.ToUpper(verb[:1]) + verb[1:] + "d"
}

func (a *app) agentsRunCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "run <custom-agent-id>",
		Short: "Run a custom agent now",
		Long:  "run starts an investigation as the agent's owner with its instructions, scope, tool list, model and effort, and prints the run's id.\nFollow it with observebase status <run-id>; its answer lands in the agent's observation.\nIt needs the owner as an Editor, or an Admin, and the agent active.",
		Args:  exactArgs(1, "one custom agent id"),
		RunE:  a.runAgentsRun,
	}
}

func (a *app) runAgentsRun(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.post(cmd.Context(), "custom-agents/"+id+"/run", struct{}{})
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(started customAgentStartedBody) error {
		out.notice("Started run %s", text(started.RunID))
		out.line("%s", text(started.RunID))
		return nil
	})
}

func (a *app) agentsDeleteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <custom-agent-id>",
		Short: "Delete a custom agent",
		Long:  "delete removes the custom agent from every list and stops it, and keeps its observation, answers, runs, chat and replies, read only.\nIts name is free again for a new agent.\nIt needs the owner or an Admin.",
		Args:  exactArgs(1, "one custom agent id"),
		RunE:  a.runAgentsDelete,
	}
}

func (a *app) runAgentsDelete(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	if _, err := c.delete(cmd.Context(), "custom-agents/"+id); err != nil {
		return err
	}
	if !a.json {
		a.output().confirm("Deleted custom agent %s", text(id))
	}
	return nil
}

func reasonSuffix(reason *string) string {
	if reason == nil {
		return ""
	}
	return " (" + text(*reason) + ")"
}
