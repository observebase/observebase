package cli

import (
	"github.com/spf13/cobra"
)

type listedAlert struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	State     string  `json:"state"`
	Severity  *string `json:"severity"`
	Service   *string `json:"service"`
	StartedAt string  `json:"started_at"`
}

type alertListBody struct {
	Alerts     []listedAlert `json:"alerts"`
	NextCursor *string       `json:"next_cursor"`
}

const alertTitleColumn = 60

func (a *app) alertsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "alerts",
		Short: "List the alerts other tools sent",
		Long:  "alerts lists the alerts that tools such as Alertmanager sent to the workspace.\nobservebase describe alert <id> shows one with its labels.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.alertsListCommand())
	return cmd
}

func (a *app) alertsListCommand() *cobra.Command {
	var state, severity, service string
	var page pageOptions
	cmd := &cobra.Command{
		Use:   "list [--state firing|resolved] [--severity <severity>] [--service <service>]",
		Short: "List alerts, the latest to fire first",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := page.check(); err != nil {
				return err
			}
			query := page.query()
			for name, value := range map[string]string{"state": state, "severity": severity, "service": service} {
				if value != "" {
					query.Set(name, value)
				}
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.getPages(cmd.Context(), "alerts", query, page.all)
			if err != nil {
				return err
			}
			out := a.output()
			return render(out, data, func(listed alertListBody) error {
				rows := make([][]string, 0, len(listed.Alerts))
				for _, n := range listed.Alerts {
					rows = append(rows, []string{text(n.ID), when(n.StartedAt), text(n.State), orDash(n.Severity), orDash(n.Service), truncate(text(n.Title), alertTitleColumn)})
				}
				out.table([]string{"ID", "FIRED", "STATE", "SEVERITY", "SERVICE", "TITLE"}, rows)
				pageFooter(out, len(listed.Alerts), nil, listed.NextCursor)
				return nil
			})
		},
	}
	addPageFlags(cmd, &page, maxAlertPage)
	cmd.Flags().StringVar(&state, "state", "", "only firing or only resolved alerts")
	cmd.Flags().StringVar(&severity, "severity", "", "only alerts with this severity label")
	cmd.Flags().StringVar(&service, "service", "", "only alerts of this service")
	return cmd
}
