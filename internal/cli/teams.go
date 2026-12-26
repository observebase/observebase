package cli

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

type teamMemberView struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type teamView struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Members []teamMemberView `json:"members"`
}

type teamList struct {
	Teams []teamView `json:"teams"`
}

func (a *app) teamsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "user-groups",
		Aliases: []string{"teams"},
		Short:   "Manage the user groups that folders are shared with",
		Long:    "user-groups lists, shows, creates, renames and deletes user groups and changes their members.\nFolder access given to a user group follows the group when it is renamed.\nEvery verb needs an Admin key.",
		Args:    groupArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		&cobra.Command{Use: "list", Short: "List the user groups and their members", Args: noArgs, RunE: a.runTeamsList},
		&cobra.Command{Use: "get <user group id>", Short: "Show a user group and its members", Args: exactArgs(1, "a user group id"), RunE: a.runTeamsGet},
		&cobra.Command{Use: "create <name>", Short: "Create a user group", Args: exactArgs(1, "a user group name"), RunE: a.runTeamsCreate},
		&cobra.Command{Use: "rename <user group id> <name>", Short: "Rename a user group", Args: exactArgs(2, "a user group id and a new name"), RunE: a.runTeamsRename},
		&cobra.Command{Use: "delete <user group id>", Short: "Delete a user group", Args: exactArgs(1, "a user group id"), RunE: a.runTeamsDelete},
		&cobra.Command{Use: "add <user group id> <user id>", Short: "Add a user to a user group", Args: exactArgs(2, "a user group id and a user id"), RunE: a.runTeamsMember(http.MethodPut, "Added to user group %s")},
		&cobra.Command{Use: "remove <user group id> <user id>", Short: "Remove a user from a user group", Args: exactArgs(2, "a user group id and a user id"), RunE: a.runTeamsMember(http.MethodDelete, "Removed from user group %s")},
	)
	return cmd
}

func memberNames(members []teamMemberView) string {
	names := make([]string, 0, len(members))
	for _, m := range members {
		name := m.Name
		if name == "" {
			name = m.Email
		}
		names = append(names, text(name))
	}
	return strings.Join(names, ", ")
}

func (a *app) runTeamsList(cmd *cobra.Command, _ []string) error {
	data, err := a.fetchEveryPage(cmd.Context(), "teams")
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(list teamList) error {
		if len(list.Teams) == 0 {
			out.notice("No user groups yet")
			return nil
		}
		rows := make([][]string, 0, len(list.Teams))
		for _, t := range list.Teams {
			rows = append(rows, []string{text(t.ID), text(t.Name), strconv.Itoa(len(t.Members)), memberNames(t.Members)})
		}
		out.table([]string{"ID", "NAME", "MEMBERS", "USERS"}, rows)
		return nil
	})
}

func (a *app) runTeamsCreate(cmd *cobra.Command, args []string) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.post(cmd.Context(), "teams", map[string]any{"name": args[0]})
	if err != nil {
		return err
	}
	return a.printTeam(data, "Created user group %s")
}

func (a *app) runTeamsGet(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.get(cmd.Context(), "teams/"+id, nil)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(team teamView) error {
		out.fields([][2]string{
			{"ID", text(team.ID)},
			{"Name", text(team.Name)},
			{"Members", memberNames(team.Members)},
		})
		return nil
	})
}

func (a *app) runTeamsRename(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.patch(cmd.Context(), "teams/"+id, map[string]any{"name": args[1]})
	if err != nil {
		return err
	}
	return a.printTeam(data, "Renamed user group to %s")
}

func (a *app) runTeamsDelete(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	if _, err := c.delete(cmd.Context(), "teams/"+id); err != nil {
		return err
	}
	if !a.json {
		a.output().confirm("Deleted user group %s", text(id))
	}
	return nil
}

func (a *app) runTeamsMember(method, done string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		teamID, err := parseID(args[0])
		if err != nil {
			return err
		}
		userID, err := parseID(args[1])
		if err != nil {
			return err
		}
		c, err := a.newClient()
		if err != nil {
			return err
		}
		data, err := c.do(cmd.Context(), method, "teams/"+teamID+"/members/"+userID, nil, nil)
		if err != nil {
			return err
		}
		return a.printTeam(data, done)
	}
}

func (a *app) printTeam(data []byte, format string) error {
	out := a.output()
	return render(out, data, func(team teamView) error {
		out.confirm(format, text(team.Name))
		out.fields([][2]string{
			{"ID", text(team.ID)},
			{"Members", memberNames(team.Members)},
		})
		return nil
	})
}
