package cli

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

var inviteRoles = []string{"admin", "editor", "commenter", "viewer"}

type usersOptions struct {
	role string
	yes  bool
	page pageOptions
}

type inviteView struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	InvitedBy string `json:"invited_by"`
	CreatedAt string `json:"created_at"`
	SignInURL string `json:"sign_in_url"`
}

type userView struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Email         string  `json:"email"`
	Role          string  `json:"role"`
	LastSeenAt    string  `json:"last_seen_at"`
	DeactivatedAt *string `json:"deactivated_at"`
}

type userList struct {
	Users      []userView `json:"users"`
	NextCursor *string    `json:"next_cursor"`
	TotalCount *int       `json:"total_count"`
}

func (p userView) status() string {
	if p.DeactivatedAt != nil {
		return "deactivated"
	}
	return "active"
}

type inviteList struct {
	Invites    []inviteView `json:"invites"`
	NextCursor *string      `json:"next_cursor"`
	TotalCount *int         `json:"total_count"`
}

func (a *app) usersCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "users",
		Short: "List and invite users, and deactivate, reactivate, sign out or remove them",
		Long: "users lists everyone who has signed in, invites users by email and lists pending invites, with an Admin key.\n" +
			"deactivate, reactivate, sign-out and remove need a Superuser, or on a server with one workspace an Admin, signed in with observebase login --browser, or OBSERVEBASE_TOKEN set to such a user token; a service-account key never reaches them.\n" +
			"Changing a user's role and removing them from one workspace are done by an Admin in the web app.",
		Args: groupArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.usersListCommand(), a.usersInviteCommand(), a.usersInvitesCommand(), a.usersUninviteCommand(),
		a.usersDeactivateCommand(), a.usersReactivateCommand(), a.usersSignOutCommand(), a.usersRemoveCommand())
	return cmd
}

func (a *app) usersListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List everyone who has signed in, newest first",
		Args:  noArgs,
		RunE:  a.runUsersList,
	}
	addNumberedPageFlags(cmd, &a.users.page, maxUsersPage)
	return cmd
}

func (a *app) usersInviteCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "invite <email> --role <role>",
		Short:   "Invite an email with a role, or change the role of a pending invite",
		Long:    "invite records a pending invite and prints the sign-in link to send; no email is sent.\nThe role applies when that email first signs in through the identity provider with a verified email.\nThe invite lets nobody in that the sign-in rules refuse, and inviting the same email again changes only its role.",
		Example: "  observebase users invite new@example.com --role viewer",
		Args:    exactArgs(1, "one email address"),
		RunE:    a.runUsersInvite,
	}
	cmd.Flags().StringVar(&a.users.role, "role", "", "the role to give at first sign-in: "+strings.Join(inviteRoles, ", "))
	return cmd
}

func (a *app) usersInvitesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "invites",
		Short: "List pending invites, newest first",
		Args:  noArgs,
		RunE:  a.runUsersInvites,
	}
	addNumberedPageFlags(cmd, &a.users.page, maxUsersPage)
	return cmd
}

func (a *app) usersUninviteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "uninvite <invite id>",
		Short: "Withdraw a pending invite",
		Args:  exactArgs(1, "an invite id"),
		RunE:  a.runUsersUninvite,
	}
}

func (a *app) runUsersInvite(cmd *cobra.Command, args []string) error {
	role := strings.ToLower(strings.TrimSpace(a.users.role))
	if !slices.Contains(inviteRoles, role) {
		return usagef("pass --role %s", strings.Join(inviteRoles, ", "))
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.post(cmd.Context(), "invites", map[string]any{"email": args[0], "role": role})
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(invite inviteView) error {
		out.confirm("Invited %s as %s", text(invite.Email), text(invite.Role))
		out.fields([][2]string{
			{"ID", text(invite.ID)},
			{"Sign-in link", text(invite.SignInURL)},
		})
		return nil
	})
}

func (a *app) runUsersList(cmd *cobra.Command, _ []string) error {
	if err := a.users.page.check(); err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.getPages(cmd.Context(), "users", a.users.page.query(), a.users.page.all)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page userList) error {
		if len(page.Users) == 0 {
			out.notice("Nobody has signed in yet")
			return nil
		}
		rows := make([][]string, 0, len(page.Users))
		for _, p := range page.Users {
			rows = append(rows, []string{text(p.ID), text(p.Name), text(p.Email), text(p.Role), p.status(), when(p.LastSeenAt)})
		}
		out.table([]string{"ID", "NAME", "EMAIL", "ROLE", "STATUS", "LAST ACTIVE"}, rows)
		a.users.page.footer(out, len(page.Users), page.TotalCount, page.NextCursor)
		return nil
	})
}

func (a *app) runUsersInvites(cmd *cobra.Command, _ []string) error {
	if err := a.users.page.check(); err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.getPages(cmd.Context(), "invites", a.users.page.query(), a.users.page.all)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page inviteList) error {
		if len(page.Invites) == 0 {
			out.notice("No pending invites")
			return nil
		}
		rows := make([][]string, 0, len(page.Invites))
		for _, i := range page.Invites {
			rows = append(rows, []string{text(i.ID), text(i.Email), text(i.Role), text(i.InvitedBy), when(i.CreatedAt)})
		}
		out.table([]string{"ID", "EMAIL", "ROLE", "INVITED BY", "INVITED"}, rows)
		a.users.page.footer(out, len(page.Invites), page.TotalCount, page.NextCursor)
		return nil
	})
}

func (a *app) runUsersUninvite(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	if _, err := c.delete(cmd.Context(), "invites/"+id); err != nil {
		return err
	}
	if !a.json {
		a.output().confirm("Withdrew invite %s", text(id))
	}
	return nil
}

const removeUserKeeps = "Their agent runs, with their answers and cost, are kept, and so is what they made in shared folders. A folder that listed only them becomes Admins only."

func (a *app) usersDeactivateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "deactivate <user-id>",
		Short: "Stop a user signing in or acting, and keep what they made",
		Long: "deactivate ends every session of the user, the CLI's included, disconnects the agents they connected and refuses their next sign-in.\n" +
			"Their dashboards, observations, comments and folder grants stay, their queued agent runs fail, and the keys they created keep working.\n" +
			"You cannot deactivate yourself or the last active Admin." + installManagerLong,
		Args: exactArgs(1, "one user id"),
		RunE: a.userStateRun("deactivate", "Deactivated"),
	}
}

func (a *app) usersReactivateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "reactivate <user-id>",
		Short: "Let a deactivated user sign in again",
		Long:  "reactivate lets the user sign in again at once, with the role the rules give them; the agents they had connected stay disconnected." + installManagerLong,
		Args:  exactArgs(1, "one user id"),
		RunE:  a.userStateRun("reactivate", "Reactivated"),
	}
}

func (a *app) usersSignOutCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "sign-out <user-id>",
		Short: "Sign a user out everywhere and disconnect their agents",
		Long:  "sign-out ends every session of the user, the CLI's included, and disconnects every agent they connected; they can sign in and connect again at once." + installManagerLong,
		Args:  exactArgs(1, "one user id"),
		RunE:  a.runUsersSignOut,
	}
}

func (a *app) usersRemoveCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove <user-id> --yes",
		Short: "Remove a deactivated user and their My Dashboards",
		Long: "remove deletes a deactivated user with their My Dashboards folder and everything in it, their saved prompts, stars and folder grants.\n" +
			removeUserKeeps + "\n" +
			"Deactivate the user first; a new sign-in with the same account afterwards makes a new user.\n" +
			"It needs --yes, because nothing brings a removed user or their My Dashboards back." + installManagerLong,
		Args: exactArgs(1, "one user id"),
		RunE: a.runUsersRemove,
	}
	cmd.Flags().BoolVar(&a.users.yes, "yes", false, "confirm that the user and their My Dashboards are deleted")
	return cmd
}

func (a *app) installUserCall(ctx context.Context, method, path string) ([]byte, error) {
	c, err := a.newInstallClient()
	if err != nil {
		return nil, err
	}
	return c.do(ctx, method, path, nil, nil)
}

func (a *app) userStateRun(action, verb string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		id, err := parseID(args[0])
		if err != nil {
			return err
		}
		data, err := a.installUserCall(cmd.Context(), http.MethodPost, "users/"+id+"/"+action)
		if err != nil {
			return err
		}
		out := a.output()
		if len(data) == 0 {
			if !a.json {
				out.confirm("%s user %s", verb, text(id))
			}
			return nil
		}
		return render(out, data, func(u userView) error {
			out.confirm("%s %s (%s)", verb, text(u.Name), text(u.ID))
			return nil
		})
	}
}

func (a *app) runUsersSignOut(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	if _, err := a.installUserCall(cmd.Context(), http.MethodDelete, "users/"+id+"/sessions"); err != nil {
		return err
	}
	if !a.json {
		a.output().confirm("Signed user %s out everywhere", text(id))
	}
	return nil
}

func (a *app) runUsersRemove(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	if !a.users.yes {
		return usagef("removing user %s deletes them and their My Dashboards for good. %s Rerun with --yes", id, removeUserKeeps)
	}
	if _, err := a.installUserCall(cmd.Context(), http.MethodDelete, "users/"+id); err != nil {
		return err
	}
	if !a.json {
		a.output().confirm("Removed user %s and their My Dashboards. %s", text(id), removeUserKeeps)
	}
	return nil
}
