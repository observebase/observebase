package cli

import (
	"net/http"
	"strconv"

	"github.com/spf13/cobra"
)

type mailServerOptions struct {
	host, security, username, from string
	port                           int
	passwordStdin, allowPrivate    bool
}

type mailServerView struct {
	Host         string  `json:"host"`
	Port         int     `json:"port"`
	Security     string  `json:"security"`
	Username     *string `json:"username"`
	PasswordSet  bool    `json:"password_set"`
	FromAddress  string  `json:"from_address"`
	AllowPrivate bool    `json:"allow_private"`
}

type mailServerState struct {
	MailServer *mailServerView `json:"mail_server"`
}

type notificationsOptions struct {
	user, group string
	page        pageOptions
}

type notificationList struct {
	Notifications []struct {
		User struct {
			Email string `json:"email"`
		} `json:"user"`
		Kind       string  `json:"kind"`
		State      string  `json:"state"`
		Attempts   int     `json:"attempts"`
		ErrorCode  *string `json:"error_code"`
		StatusCode *int    `json:"status_code"`
		CreatedAt  string  `json:"created_at"`
	} `json:"notifications"`
	NextCursor *string `json:"next_cursor"`
	TotalCount *int    `json:"total_count"`
}

type testNotificationResult struct {
	Count int `json:"count"`
}

func (a *app) mailServerCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mail-server",
		Short: "Set the SMTP server that sends the workspace's email",
		Long:  "mail-server manages the SMTP server that sends notifications to users.\nEvery verb needs an Admin key.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.mailServerShowCommand(), a.mailServerSetCommand(), a.mailServerDeleteCommand())
	return cmd
}

func (a *app) mailServerShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show the mail server, never its password",
		Args:  noArgs,
		RunE:  a.runMailServerShow,
	}
}

func (a *app) mailServerSetCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "set --host <domain> --from <address> [--port N] [--security starttls|tls|none] [--username <name> --password-stdin] [--allow-private]",
		Short:   "Set the mail server",
		Long:    "set replaces the whole mail server setting.\nThe host must already be on the outbound allowlist.\nLeave --password-stdin out to keep the stored password, which works only while the host, port, security, username and --allow-private stay the same.",
		Example: "  printf '%s' \"$PASSWORD\" | observebase mail-server set --host smtp.example.com --from alerts@example.com --username alerts --password-stdin",
		Args:    noArgs,
		RunE:    a.runMailServerSet,
	}
	flags := cmd.Flags()
	flags.StringVar(&a.mailServer.host, "host", "", "the mail server's domain name")
	flags.IntVar(&a.mailServer.port, "port", 587, "the mail server's port")
	flags.StringVar(&a.mailServer.security, "security", "starttls", "how the connection is encrypted: starttls, tls or none")
	flags.StringVar(&a.mailServer.username, "username", "", "the name to sign in with; leave it out for a server without a sign-in")
	flags.BoolVar(&a.mailServer.passwordStdin, "password-stdin", false, "read the password from standard input")
	flags.StringVar(&a.mailServer.from, "from", "", "the address the email comes from")
	flags.BoolVar(&a.mailServer.allowPrivate, "allow-private", false, "let the mail server be on a private network")
	return cmd
}

func (a *app) mailServerDeleteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "delete",
		Short: "Remove the mail server",
		Args:  noArgs,
		RunE:  a.runMailServerDelete,
	}
}

func (a *app) runMailServerShow(cmd *cobra.Command, _ []string) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.get(cmd.Context(), "mail-server", nil)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(state mailServerState) error {
		if state.MailServer == nil {
			out.notice("No mail server is set")
			return nil
		}
		printMailServer(out, *state.MailServer)
		return nil
	})
}

func (a *app) runMailServerSet(cmd *cobra.Command, _ []string) error {
	opts := a.mailServer
	if opts.host == "" || opts.from == "" {
		return usagef("pass --host and --from")
	}
	if opts.passwordStdin && opts.username == "" {
		return usagef("--password-stdin needs --username")
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	body := map[string]any{"host": opts.host, "port": opts.port, "security": opts.security, "from_address": opts.from}
	if opts.username != "" {
		body["username"] = opts.username
	}
	if opts.allowPrivate {
		body["allow_private"] = true
	}
	if opts.passwordStdin {
		used := false
		if body["password"], err = a.readDatasourceSecret(cmd.Context(), "-", &used); err != nil {
			return err
		}
	}
	data, err := c.send(cmd.Context(), http.MethodPut, "mail-server", body)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(saved mailServerView) error {
		out.confirm("Set the mail server")
		printMailServer(out, saved)
		return nil
	})
}

func (a *app) runMailServerDelete(cmd *cobra.Command, _ []string) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	if _, err := c.delete(cmd.Context(), "mail-server"); err != nil {
		return err
	}
	if !a.json {
		a.output().confirm("Removed the mail server")
	}
	return nil
}

func printMailServer(out *output, m mailServerView) {
	password, private := "not set", "refused"
	if m.PasswordSet {
		password = "set"
	}
	if m.AllowPrivate {
		private = "allowed"
	}
	out.fields([][2]string{
		{"Host", text(m.Host)},
		{"Port", strconv.Itoa(m.Port)},
		{"Security", text(m.Security)},
		{"Username", orDash(m.Username)},
		{"Password", password},
		{"From", text(m.FromAddress)},
		{"Private address", private},
	})
}

func (a *app) notificationsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "notifications",
		Short: "See which notifications reached users, and send a test",
		Long:  "notifications shows the email sent to users.\nEvery verb needs an Admin key.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.notificationsListCommand(), a.notificationsTestCommand())
	return cmd
}

func (a *app) notificationsListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list [--limit N] [--page N | --cursor C | --all]",
		Short: "List the notifications, newest first",
		Long:  "list prints when each notification was made, who it is for, its state, the attempts and why the last one failed.\nThe server keeps a notification for 7 days after it is sent or failed.",
		Args:  noArgs,
		RunE:  a.runNotificationsList,
	}
	a.notifications.page.limit = defaultDeliveriesLimit
	addNumberedPageFlags(cmd, &a.notifications.page, maxDeliveriesLimit)
	return cmd
}

func (a *app) notificationsTestCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "test (--user <user id> | --user-group <user group id>)",
		Short: "Send a test notification to a user or a user group",
		Args:  noArgs,
		RunE:  a.runNotificationsTest,
	}
	cmd.Flags().StringVar(&a.notifications.user, "user", "", "the id of the user to notify")
	cmd.Flags().StringVar(&a.notifications.group, "user-group", "", "the id of the user group whose members to notify")
	return cmd
}

func (a *app) runNotificationsList(cmd *cobra.Command, _ []string) error {
	paging := a.notifications.page
	if err := paging.check(); err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.getPages(cmd.Context(), "notifications", paging.query(), paging.all)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page notificationList) error {
		if len(page.Notifications) == 0 {
			out.notice("No notifications yet")
			return nil
		}
		rows := make([][]string, 0, len(page.Notifications))
		for _, n := range page.Notifications {
			rows = append(rows, []string{when(n.CreatedAt), text(n.User.Email), text(n.Kind), text(n.State), strconv.Itoa(n.Attempts), statusCell(n.StatusCode), orDash(n.ErrorCode)})
		}
		out.table([]string{"WHEN", "USER", "KIND", "STATE", "ATTEMPTS", "STATUS", "ERROR"}, rows)
		paging.footer(out, len(page.Notifications), page.TotalCount, page.NextCursor)
		return nil
	})
}

func (a *app) runNotificationsTest(cmd *cobra.Command, _ []string) error {
	opts := a.notifications
	if (opts.user == "") == (opts.group == "") {
		return usagef("pass --user or --user-group")
	}
	field, raw := "user_id", opts.user
	if opts.group != "" {
		field, raw = "team_id", opts.group
	}
	id, err := parseID(raw)
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.post(cmd.Context(), "notifications/test", map[string]any{field: id})
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(sent testNotificationResult) error {
		out.confirm("Queued %d; see `observebase notifications list`", sent.Count)
		return nil
	})
}
