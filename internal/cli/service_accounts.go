package cli

import "github.com/spf13/cobra"

const serviceAccountsLong = "\nIt never prints a key. Only an Admin may read service accounts, and creating them and their keys stays in the web app." + personalLong

type serviceAccountView struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Description   string  `json:"description"`
	Role          string  `json:"role"`
	CreatedAt     string  `json:"created_at"`
	Provisioned   bool    `json:"provisioned"`
	TakesRuns     bool    `json:"takes_runs"`
	TakesA2ATasks bool    `json:"takes_a2a_tasks"`
	Presence      string  `json:"presence"`
	LastSeenAt    *string `json:"last_seen_at"`
}

func (s serviceAccountView) lastSeen() string {
	if s.LastSeenAt == nil {
		return "-"
	}
	return when(*s.LastSeenAt)
}

type serviceAccountList struct {
	Items      []serviceAccountView `json:"items"`
	NextCursor *string              `json:"next_cursor"`
	TotalCount *int                 `json:"total_count"`
}

func (a *app) serviceAccountsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service-accounts",
		Short: "List and show the workspace's service accounts",
		Long:  "service-accounts reads the workspace's service accounts." + serviceAccountsLong,
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List service accounts with their role and what they take",
		Long:  "list shows every service account with its role, whether it takes runs and A2A tasks, and when it last asked for work." + serviceAccountsLong,
		Args:  noArgs,
		RunE:  a.runServiceAccountsList,
	}
	addNumberedPageFlags(list, &a.serviceAccounts, maxListPage)
	cmd.AddCommand(list, &cobra.Command{
		Use:   "show <service-account-id>",
		Short: "Show one service account",
		Long:  "show prints one service account." + serviceAccountsLong,
		Args:  exactArgs(1, "one service account id"),
		RunE:  a.runServiceAccountsShow,
	})
	return cmd
}

func (a *app) runServiceAccountsList(cmd *cobra.Command, _ []string) error {
	if err := a.serviceAccounts.check(); err != nil {
		return err
	}
	c, err := a.newUserClient()
	if err != nil {
		return err
	}
	data, err := c.getPages(cmd.Context(), "service-accounts", a.serviceAccounts.query(), a.serviceAccounts.all)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page serviceAccountList) error {
		if len(page.Items) == 0 {
			out.notice("No service accounts")
			return nil
		}
		rows := make([][]string, 0, len(page.Items))
		for _, s := range page.Items {
			rows = append(rows, []string{text(s.ID), text(s.Name), text(s.Role), yesNo(s.TakesRuns), yesNo(s.TakesA2ATasks), text(s.Presence), s.lastSeen()})
		}
		out.table([]string{"ID", "NAME", "ROLE", "TAKES RUNS", "TAKES A2A TASKS", "PRESENCE", "LAST SEEN"}, rows)
		a.serviceAccounts.footer(out, len(page.Items), page.TotalCount, page.NextCursor)
		return nil
	})
}

func (a *app) runServiceAccountsShow(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	c, err := a.newUserClient()
	if err != nil {
		return err
	}
	data, err := c.get(cmd.Context(), "service-accounts/"+id, nil)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(s serviceAccountView) error {
		out.fields([][2]string{
			{"ID", text(s.ID)},
			{"Name", text(s.Name)},
			{"Description", orDash(&s.Description)},
			{"Role", text(s.Role)},
			{"Takes runs", yesNo(s.TakesRuns)},
			{"Takes A2A tasks", yesNo(s.TakesA2ATasks)},
			{"From the server's file", yesNo(s.Provisioned)},
			{"Presence", text(s.Presence)},
			{"Last seen", s.lastSeen()},
			{"Created", when(s.CreatedAt)},
		})
		return nil
	})
}
