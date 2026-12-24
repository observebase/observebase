package cli

import (
	"strconv"

	"github.com/spf13/cobra"
)

const maxRunWaitHours = 168

func (a *app) agentsRunWaitCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "run-wait <agent-id> <hours>",
		Short:   "Set how long a run waits for an outside agent to take it",
		Long:    "run-wait sets how many hours, 1 to 168, a run assigned to the agent waits for it, for the runs that already wait too.\nYou set it for an agent you connected, and an Admin for a service account or an A2A agent.\nIt acts with your own sign-in from observebase login --browser --write, never with the saved service-account key.",
		Example: "  observebase agents run-wait <agent-id> 48",
		Args:    exactArgs(2, "an agent id and a number of hours"),
		RunE:    a.runAgentsRunWait,
	}
}

func (a *app) runAgentsRunWait(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	hours, err := strconv.Atoi(args[1])
	if err != nil || hours < 1 || hours > maxRunWaitHours {
		return usagef("the wait must be 1 to %d hours, not %q", maxRunWaitHours, text(args[1]))
	}
	c, err := a.newUserClient()
	if err != nil {
		return err
	}
	if _, err := c.patch(cmd.Context(), "agents/"+id, map[string]int{"run_wait_hours": hours}); err != nil {
		return err
	}
	if !a.json {
		a.output().confirm("Runs wait up to %d %s for agent %s", hours, plural(hours, "hour", "hours"), id)
	}
	return nil
}
