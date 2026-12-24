package cli

import (
	"errors"
	"net/url"
	"slices"
	"strconv"

	"github.com/spf13/cobra"
)

const (
	maxHealthLimit = 100
	maxRepairIDs   = 50
)

var errNothingQueued = errors.New("no repair was queued")

type healthOptions struct {
	pageOptions
	folder string
	kind   string
}

type healthFolder struct {
	Title string `json:"title"`
}

type healthProblem struct {
	Kind       string  `json:"kind"`
	PanelID    *string `json:"panel_id"`
	PanelTitle *string `json:"panel_title"`
	Variable   *string `json:"variable"`
}

type healthRepair struct {
	Outcome string  `json:"outcome"`
	Version *int    `json:"version"`
	Error   *string `json:"error"`
}

type healthDashboard struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Folder    healthFolder    `json:"folder"`
	State     string          `json:"state"`
	CheckedAt *string         `json:"checked_at"`
	Problems  []healthProblem `json:"problems"`
	Repair    *healthRepair   `json:"repair"`
}

type healthJob struct {
	LastStartedAt  *string `json:"last_started_at"`
	LastFinishedAt *string `json:"last_finished_at"`
	LastOutcome    *string `json:"last_outcome"`
	Running        bool    `json:"running"`
}

type healthList struct {
	Dashboards []healthDashboard `json:"dashboards"`
	NextCursor *string           `json:"next_cursor"`
	Job        healthJob         `json:"job"`
}

type repairOutcome struct {
	Queued []struct {
		DashboardID string `json:"dashboard_id"`
		RequestID   string `json:"request_id"`
	} `json:"queued"`
	Skipped []struct {
		DashboardID string `json:"dashboard_id"`
		Reason      string `json:"reason"`
	} `json:"skipped"`
}

func (a *app) healthCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "health",
		Short: "List dashboards with health problems, and repair them",
		Long: "health lists the dashboards with problems in the folders you can see: panels whose queries failed or returned no data at the last daily check, variables that failed, duplicate titles in a folder and dashboards nobody opened in 90 days.\n" +
			"It exits 0 whatever it finds.",
		Example: "  observebase health\n" +
			"  observebase health --kind no_data --folder <folder-id>\n" +
			"  observebase health repair <dashboard-id> <dashboard-id>\n" +
			"  observebase health run",
		Args: noArgs,
		RunE: a.runHealth,
	}
	cmd.Flags().StringVar(&a.health.folder, "folder", "", "only dashboards in this folder id")
	cmd.Flags().StringVar(&a.health.kind, "kind", "", "only this kind of problem: no_data, query_failed, variable_failed, duplicate_title or unopened")
	addPageFlags(cmd, &a.health.pageOptions, maxHealthLimit)
	cmd.AddCommand(a.healthRepairCommand(), a.healthRunCommand())
	return cmd
}

func (o healthOptions) query() (url.Values, error) {
	if err := o.check(); err != nil {
		return nil, err
	}
	query := o.pageOptions.query()
	if o.folder != "" {
		id, err := parseID(o.folder)
		if err != nil {
			return nil, err
		}
		query.Set("folder_id", id)
	}
	if o.kind != "" {
		query.Set("kind", o.kind)
	}
	return query, nil
}

func (a *app) runHealth(cmd *cobra.Command, _ []string) error {
	query, err := a.health.query()
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.getPages(cmd.Context(), "dashboard-health", query, a.health.all)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(list healthList) error {
		if len(list.Dashboards) == 0 {
			out.line("No dashboard has a health problem.")
		} else {
			out.table([]string{"ID", "DASHBOARD", "FOLDER", "STATE", "KIND", "PANEL OR VARIABLE", "CHECKED", "REPAIR"}, healthRows(list.Dashboards))
			if note := recheckNote(list.Dashboards); note != "" {
				out.line("%s", note)
			}
		}
		out.line("%s", jobLine(list.Job))
		pageFooter(out, len(list.Dashboards), nil, list.NextCursor)
		return nil
	})
}

func healthRows(dashboards []healthDashboard) [][]string {
	var rows [][]string
	for _, d := range dashboards {
		checked := "-"
		if d.CheckedAt != nil {
			checked = when(*d.CheckedAt)
		}
		repair := repairState(d.Repair)
		if len(d.Problems) == 0 {
			rows = append(rows, []string{text(d.ID), text(d.Title), text(d.Folder.Title), text(d.State), "-", "-", checked, repair})
		}
		for _, p := range d.Problems {
			rows = append(rows, []string{text(d.ID), text(d.Title), text(d.Folder.Title), text(d.State), text(p.Kind), problemTarget(p), checked, repair})
		}
	}
	return rows
}

func recheckNote(dashboards []healthDashboard) string {
	if !slices.ContainsFunc(dashboards, func(d healthDashboard) bool { return d.State == "outdated" }) {
		return ""
	}
	return "outdated: the dashboard changed since it was checked and a recheck is pending, so its query, variable and no_data problems belong to an earlier version and may be fixed."
}

func repairState(r *healthRepair) string {
	switch {
	case r == nil:
		return "-"
	case r.Outcome == "repaired" && r.Version != nil:
		return "repaired in version " + strconv.Itoa(*r.Version)
	case r.Outcome == "still_failing" && r.Version != nil:
		return "repair saved version " + strconv.Itoa(*r.Version) + ", still failing"
	case r.Outcome == "proposed":
		return "repair proposed, waiting to be merged"
	case r.Outcome == "failed" && r.Error != nil:
		return "repair failed: " + text(*r.Error)
	}
	return "repair " + text(r.Outcome)
}

func problemTarget(p healthProblem) string {
	switch {
	case p.Variable != nil && *p.Variable != "":
		return "$" + text(*p.Variable)
	case p.PanelTitle != nil && *p.PanelTitle != "" && p.PanelID != nil:
		return text(*p.PanelTitle) + " (" + text(*p.PanelID) + ")"
	}
	return orDash(p.PanelID)
}

func jobLine(j healthJob) string {
	switch {
	case j.Running:
		return "A health check is running now."
	case j.LastFinishedAt != nil:
		return "Last check finished " + when(*j.LastFinishedAt) + ": " + orDash(j.LastOutcome) + "."
	case j.LastStartedAt != nil:
		return "Last check started " + when(*j.LastStartedAt) + " and did not finish."
	}
	return "No health check has run yet."
}

func (a *app) healthRepairCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "repair <dashboard-id>...",
		Short: "Ask the agent to repair the failing panels of dashboards",
		Long: "repair queues one agent revision per dashboard that fixes the panels and variables the last health check found failing.\n" +
			"It prints queued or the reason each dashboard was skipped, and exits 1 when it queued none.",
		Example: "  observebase health repair <dashboard-id> <dashboard-id>",
		Args:    repairArgs,
		RunE:    a.runHealthRepair,
	}
}

func repairArgs(cmd *cobra.Command, args []string) error {
	if len(args) < 1 || len(args) > maxRepairIDs {
		return usagef("%s takes 1 to %d dashboard ids", cmd.CommandPath(), maxRepairIDs)
	}
	for _, arg := range args {
		if _, err := parseID(arg); err != nil {
			return err
		}
	}
	return nil
}

func (a *app) runHealthRepair(cmd *cobra.Command, args []string) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.post(cmd.Context(), "dashboard-health/repairs", map[string][]string{"dashboard_ids": args})
	if err != nil {
		return err
	}
	outcome, err := decode[repairOutcome](data)
	if err != nil {
		return err
	}
	out := a.output()
	if a.json {
		out.body(data)
	} else {
		out.table([]string{"DASHBOARD", "RESULT", "RUN"}, repairRows(args, outcome))
	}
	if len(outcome.Queued) == 0 {
		return errNothingQueued
	}
	return nil
}

func repairRows(ids []string, outcome repairOutcome) [][]string {
	results := map[string][2]string{}
	for _, q := range outcome.Queued {
		results[q.DashboardID] = [2]string{"queued", text(q.RequestID)}
	}
	for _, s := range outcome.Skipped {
		results[s.DashboardID] = [2]string{text(s.Reason), "-"}
	}
	var rows [][]string
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		result, ok := results[id]
		if !ok {
			result = [2]string{"-", "-"}
		}
		rows = append(rows, []string{text(id), result[0], result[1]})
	}
	return rows
}

func (a *app) healthRunCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: "Start a health check of every dashboard now (Admin)",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.newClient()
			if err != nil {
				return err
			}
			if _, err := c.post(cmd.Context(), "dashboard-health/run", struct{}{}); err != nil {
				return err
			}
			if !a.json {
				a.output().confirm("Started a health check; results appear as each dashboard is checked.")
			}
			return nil
		},
	}
}
