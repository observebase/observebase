package cli

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

const msgNoManagement = "this server does not manage workspaces; workspaces, members, install-superusers list and audit --install need the Enterprise edition on the server"

const installSuperuserLong = "\nIt needs a Superuser signed in with observebase login --browser, or OBSERVEBASE_TOKEN set to such a user token; a service-account key never reaches it."

const installManagerLong = "\nIt needs a Superuser, or on a server with one workspace an Admin, signed in with observebase login --browser, or OBSERVEBASE_TOKEN set to such a user token; a service-account key never reaches it, and only a Superuser acts on another Superuser."

type workspacesOptions struct {
	name string
	role string
	yes  bool
	page pageOptions
}

type workspaceView struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	State       string `json:"state"`
	First       bool   `json:"first"`
	MemberCount int    `json:"member_count"`
	CreatedAt   string `json:"created_at"`
}

type workspaceList struct {
	Workspaces []workspaceView `json:"workspaces"`
}

type memberView struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Email            string `json:"email"`
	Role             string `json:"role"`
	RoleSource       string `json:"role_source"`
	RoleLocked       bool   `json:"role_locked"`
	State            string `json:"state"`
	InstallSuperuser bool   `json:"install_superuser"`
	JoinedAt         string `json:"joined_at"`
}

type memberList struct {
	Members    []memberView `json:"members"`
	NextCursor *string      `json:"next_cursor"`
	TotalCount *int         `json:"total_count"`
}

type installUserView struct {
	ID                     string  `json:"id"`
	Name                   string  `json:"name"`
	Email                  string  `json:"email"`
	State                  string  `json:"state"`
	InstallSuperuser       bool    `json:"install_superuser"`
	InstallSuperuserSource *string `json:"install_superuser_source"`
	WorkspaceCount         int     `json:"workspace_count"`
	CreatedAt              string  `json:"created_at"`
}

type installUserList struct {
	Users      []installUserView `json:"users"`
	NextCursor *string           `json:"next_cursor"`
	TotalCount *int              `json:"total_count"`
}

func (u installUserView) installSuperuser() string {
	if !u.InstallSuperuser {
		return "-"
	}
	if u.InstallSuperuserSource == nil {
		return "yes"
	}
	return text(*u.InstallSuperuserSource)
}

func (m memberView) role() string {
	if m.RoleLocked {
		return text(m.Role) + " (" + text(m.RoleSource) + ", locked)"
	}
	return text(m.Role) + " (" + text(m.RoleSource) + ")"
}

func (a *app) userCall(ctx context.Context, call func(context.Context, *client) ([]byte, error)) ([]byte, error) {
	c, err := a.newInstallClient()
	if err != nil {
		return nil, err
	}
	data, err := call(ctx, c)
	var api *apiError
	if errors.As(err, &api) && api.status == http.StatusNotFound && api.code == "not_found" && api.message == "not found" {
		return nil, errors.New(msgNoManagement)
	}
	return data, err
}

func (a *app) workspacesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "workspaces",
		Short: "List your workspaces, and list, create, rename, suspend, resume and delete the install's",
		Long:  "workspaces mine lists the workspaces you belong to.\nThe other commands manage the install's workspaces when the server runs the Enterprise edition." + installSuperuserLong,
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		a.workspacesMineCommand(),
		&cobra.Command{Use: "list", Short: "List every workspace, first created first", Args: noArgs, RunE: a.runWorkspacesList},
		a.workspacesCreateCommand(),
		&cobra.Command{Use: "rename <workspace-id> <name>", Short: "Rename a workspace", Args: exactArgs(2, "a workspace id and a name"), RunE: a.runWorkspacesRename},
		&cobra.Command{Use: "suspend <workspace-id>", Short: "Suspend a workspace, which refuses its members until it is resumed", Args: exactArgs(1, "one workspace id"), RunE: a.workspaceStateRun("suspended", "Suspended")},
		&cobra.Command{Use: "resume <workspace-id>", Short: "Resume a suspended workspace", Args: exactArgs(1, "one workspace id"), RunE: a.workspaceStateRun("active", "Resumed")},
		a.workspacesDeleteCommand(),
	)
	return cmd
}

func (a *app) workspacesCreateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "create <slug> --name <name>",
		Short:   "Create a workspace",
		Long:    "create adds an empty workspace; add its first Admin with observebase members set.\nThe slug is lowercase letters, digits and single hyphens, and stays reserved while a deleted workspace is purged.",
		Example: "  observebase workspaces create payments --name Payments",
		Args:    exactArgs(1, "one slug"),
		RunE:    a.runWorkspacesCreate,
	}
	cmd.Flags().StringVar(&a.workspaces.name, "name", "", "the name users see, 1 to 80 characters")
	return cmd
}

func (a *app) workspacesDeleteCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete <workspace-id> --yes",
		Short: "Delete a workspace with everything saved in it",
		Long:  "delete marks the workspace deleting: its members are refused at once and the server then purges its dashboards, observations, agents and every other row.\nThe first workspace cannot be deleted. It needs --yes, because nothing brings a deleted workspace back.",
		Args:  exactArgs(1, "one workspace id"),
		RunE:  a.runWorkspacesDelete,
	}
	cmd.Flags().BoolVar(&a.workspaces.yes, "yes", false, "confirm that everything saved in the workspace is deleted for everyone")
	return cmd
}

func (a *app) runWorkspacesList(cmd *cobra.Command, _ []string) error {
	data, err := a.userCall(cmd.Context(), func(ctx context.Context, c *client) ([]byte, error) {
		return c.getEveryPage(ctx, "workspaces")
	})
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page workspaceList) error {
		rows := make([][]string, 0, len(page.Workspaces))
		for _, w := range page.Workspaces {
			rows = append(rows, []string{text(w.ID), text(w.Slug), text(w.Name), text(w.State), strconv.Itoa(w.MemberCount), when(w.CreatedAt)})
		}
		out.table([]string{"ID", "SLUG", "NAME", "STATE", "MEMBERS", "CREATED"}, rows)
		return nil
	})
}

func (a *app) runWorkspacesCreate(cmd *cobra.Command, args []string) error {
	name := strings.TrimSpace(a.workspaces.name)
	if name == "" {
		return usagef("pass --name")
	}
	data, err := a.userCall(cmd.Context(), func(ctx context.Context, c *client) ([]byte, error) {
		return c.post(ctx, "workspaces", map[string]string{"slug": args[0], "name": name})
	})
	if err != nil {
		return err
	}
	return a.showWorkspace(data, "Created")
}

func (a *app) runWorkspacesRename(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	return a.updateWorkspace(cmd.Context(), id, map[string]string{"name": strings.TrimSpace(args[1])}, "Renamed")
}

func (a *app) workspaceStateRun(state, verb string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		id, err := parseID(args[0])
		if err != nil {
			return err
		}
		return a.updateWorkspace(cmd.Context(), id, map[string]string{"state": state}, verb)
	}
}

func (a *app) updateWorkspace(ctx context.Context, id string, change map[string]string, verb string) error {
	data, err := a.userCall(ctx, func(ctx context.Context, c *client) ([]byte, error) {
		return c.patch(ctx, "workspaces/"+id, change)
	})
	if err != nil {
		return err
	}
	return a.showWorkspace(data, verb)
}

func (a *app) runWorkspacesDelete(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	if !a.workspaces.yes {
		return usagef("deleting workspace %s removes everything saved in it for everyone and cannot be undone; rerun with --yes", id)
	}
	data, err := a.userCall(cmd.Context(), func(ctx context.Context, c *client) ([]byte, error) {
		return c.delete(ctx, "workspaces/"+id)
	})
	if err != nil {
		return err
	}
	return a.showWorkspace(data, "Deleting")
}

func (a *app) showWorkspace(data []byte, verb string) error {
	out := a.output()
	return render(out, data, func(w workspaceView) error {
		out.confirm("%s workspace %s (%s), now %s", verb, text(w.Slug), text(w.ID), text(w.State))
		return nil
	})
}

func (a *app) membersCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "members",
		Short: "List a workspace's members, and add, change or remove them",
		Long:  "members manages who belongs to a workspace and with which role, when the server runs the Enterprise edition.\nA role from OBSERVEBASE_ADMIN_EMAILS, the first sign-in or a group mapping is locked, since the next sign-in would set it again." + installSuperuserLong,
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	list := &cobra.Command{Use: "list <workspace-id>", Short: "List a workspace's members, earliest first", Args: exactArgs(1, "one workspace id"), RunE: a.runMembersList}
	addNumberedPageFlags(list, &a.workspaces.page, maxUsersPage)
	set := &cobra.Command{
		Use:     "set <workspace-id> <user-id> --role <role>",
		Short:   "Add a user to a workspace, or change their role in it",
		Long:    "set adds a user who has signed in once, or changes their role; find their id with observebase install-superusers list.",
		Example: "  observebase members set <workspace-id> <user-id> --role admin",
		Args:    exactArgs(2, "a workspace id and a user id"),
		RunE:    a.runMembersSet,
	}
	set.Flags().StringVar(&a.workspaces.role, "role", "", "the role in the workspace: "+strings.Join(inviteRoles, ", "))
	remove := &cobra.Command{
		Use:   "remove <workspace-id> <user-id>",
		Short: "Remove a user from a workspace",
		Long:  "remove ends the membership with the user's user groups and folder grants in the workspace, and disconnects the agents they connected to it.\nTheir saved work stays in the workspace, and a folder that listed only them becomes Admins only.",
		Args:  exactArgs(2, "a workspace id and a user id"),
		RunE:  a.runMembersRemove,
	}
	cmd.AddCommand(list, set, remove)
	return cmd
}

func (a *app) runMembersList(cmd *cobra.Command, args []string) error {
	if err := a.workspaces.page.check(); err != nil {
		return err
	}
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	data, err := a.userCall(cmd.Context(), func(ctx context.Context, c *client) ([]byte, error) {
		return c.getPages(ctx, "workspaces/"+id+"/members", a.workspaces.page.query(), a.workspaces.page.all)
	})
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page memberList) error {
		if len(page.Members) == 0 {
			out.notice("The workspace has no members")
			return nil
		}
		rows := make([][]string, 0, len(page.Members))
		for _, m := range page.Members {
			rows = append(rows, []string{text(m.ID), text(m.Name), text(m.Email), m.role(), text(m.State), when(m.JoinedAt)})
		}
		out.table([]string{"ID", "NAME", "EMAIL", "ROLE", "STATE", "JOINED"}, rows)
		a.workspaces.page.footer(out, len(page.Members), page.TotalCount, page.NextCursor)
		return nil
	})
}

func (a *app) runMembersSet(cmd *cobra.Command, args []string) error {
	role := strings.ToLower(strings.TrimSpace(a.workspaces.role))
	if !slices.Contains(inviteRoles, role) {
		return usagef("pass --role %s", strings.Join(inviteRoles, ", "))
	}
	path, err := memberPath(args)
	if err != nil {
		return err
	}
	data, err := a.userCall(cmd.Context(), func(ctx context.Context, c *client) ([]byte, error) {
		return c.send(ctx, http.MethodPut, path, map[string]string{"role": role})
	})
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(m memberView) error {
		out.confirm("%s is %s in workspace %s", text(m.Name), text(m.Role), text(args[0]))
		return nil
	})
}

func (a *app) runMembersRemove(cmd *cobra.Command, args []string) error {
	path, err := memberPath(args)
	if err != nil {
		return err
	}
	if _, err := a.userCall(cmd.Context(), func(ctx context.Context, c *client) ([]byte, error) {
		return c.delete(ctx, path)
	}); err != nil {
		return err
	}
	if !a.json {
		a.output().confirm("Removed %s from workspace %s", text(args[1]), text(args[0]))
	}
	return nil
}

func memberPath(args []string) (string, error) {
	workspaceID, err := parseID(args[0])
	if err != nil {
		return "", err
	}
	userID, err := parseID(args[1])
	if err != nil {
		return "", err
	}
	return "workspaces/" + workspaceID + "/members/" + userID, nil
}

func (a *app) installSuperusersCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "install-superusers",
		Short: "List the install's users, and grant or revoke Superuser",
		Long:  "install-superusers grants or revokes Superuser, and lists everyone who has signed in to the install when the server runs the Enterprise edition.\nA Superuser reaches everything on the server: every workspace, member or not, and other people's private chats, runs and My Dashboards." + installSuperuserLong,
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List everyone who has signed in to the install, and who is a Superuser",
		Long:  "list shows each user's id, for observebase members set, and where a Superuser grant comes from; only a manual one can be revoked.",
		Args:  noArgs,
		RunE:  a.runInstallSuperusersList,
	}
	addNumberedPageFlags(list, &a.workspaces.page, maxUsersPage)
	cmd.AddCommand(
		list,
		&cobra.Command{Use: "grant <user-id>", Short: "Make a user a Superuser", Args: exactArgs(1, "one user id"), RunE: a.installSuperuserRun(http.MethodPut, "%s is a Superuser")},
		&cobra.Command{Use: "revoke <user-id>", Short: "Stop a user being a Superuser", Args: exactArgs(1, "one user id"), RunE: a.installSuperuserRun(http.MethodDelete, "%s is not a Superuser")},
	)
	return cmd
}

func (a *app) runInstallSuperusersList(cmd *cobra.Command, _ []string) error {
	if err := a.workspaces.page.check(); err != nil {
		return err
	}
	data, err := a.userCall(cmd.Context(), func(ctx context.Context, c *client) ([]byte, error) {
		return c.getPages(ctx, "install/users", a.workspaces.page.query(), a.workspaces.page.all)
	})
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page installUserList) error {
		rows := make([][]string, 0, len(page.Users))
		for _, u := range page.Users {
			rows = append(rows, []string{text(u.ID), text(u.Name), text(u.Email), text(u.State), u.installSuperuser(), strconv.Itoa(u.WorkspaceCount), when(u.CreatedAt)})
		}
		out.table([]string{"ID", "NAME", "EMAIL", "STATE", "INSTALL ADMIN", "WORKSPACES", "FIRST SIGN-IN"}, rows)
		a.workspaces.page.footer(out, len(page.Users), page.TotalCount, page.NextCursor)
		return nil
	})
}

func (a *app) installSuperuserRun(method, done string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		id, err := parseID(args[0])
		if err != nil {
			return err
		}
		if _, err := a.userCall(cmd.Context(), func(ctx context.Context, c *client) ([]byte, error) {
			return c.do(ctx, method, "install-superusers/"+id, nil, nil)
		}); err != nil {
			return err
		}
		if !a.json {
			a.output().confirm(done, text(id))
		}
		return nil
	}
}
