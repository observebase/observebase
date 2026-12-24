package cli

import (
	"github.com/spf13/cobra"
)

type cliSessionList struct {
	Sessions []struct {
		ID        string  `json:"id"`
		Label     *string `json:"label"`
		Access    string  `json:"access"`
		CreatedAt string  `json:"created_at"`
		ExpiresAt string  `json:"expires_at"`
		Current   bool    `json:"current"`
	} `json:"sessions"`
}

func (a *app) sessionsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sessions",
		Short: "List where you are signed in to the CLI as a user",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List your live CLI sign-ins, newest first",
		Long:  "list shows each machine signed in with observebase login --browser as you, and marks this one.\nIt never prints a token, and it reads with your user sign-in; a service-account key has no sessions.\nobservebase logout ends the one of this machine.",
		Args:  noArgs,
		RunE:  a.runSessionsList,
	})
	return cmd
}

func (a *app) runSessionsList(cmd *cobra.Command, _ []string) error {
	c, err := a.newInstallClient()
	if err != nil {
		return err
	}
	data, err := c.get(cmd.Context(), "me/cli-sessions", nil)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(list cliSessionList) error {
		rows := make([][]string, 0, len(list.Sessions))
		for _, s := range list.Sessions {
			current := "-"
			if s.Current {
				current = "this one"
			}
			rows = append(rows, []string{text(s.ID), orDash(s.Label), text(s.Access), when(s.CreatedAt), when(s.ExpiresAt), current})
		}
		out.table([]string{"ID", "MACHINE", "ACCESS", "SIGNED IN", "EXPIRES", "CURRENT"}, rows)
		return nil
	})
}
