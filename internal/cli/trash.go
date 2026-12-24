package cli

import (
	"net/url"
	"strconv"

	"github.com/spf13/cobra"
)

type trashListOptions struct {
	pageOptions
	kind string
}

type trashRow struct {
	Kind          string  `json:"kind"`
	ID            string  `json:"id"`
	Title         string  `json:"title"`
	ObservationID *string `json:"observation_id"`
	Revision      *int    `json:"revision"`
	Folder        struct {
		Title string `json:"title"`
	} `json:"folder"`
	DeletedAt string `json:"deleted_at"`
	DeletedBy struct {
		Label string `json:"label"`
	} `json:"deleted_by"`
	PurgeAt string `json:"purge_at"`
}

type trashListBody struct {
	Items      []trashRow `json:"items"`
	NextCursor *string    `json:"next_cursor"`
	TotalCount *int       `json:"total_count"`
}

func (a *app) trashCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "trash",
		Short: "List, restore and delete for good the dashboards, observations and RCA revisions in the trash",
		Long:  "trash manages what was deleted: a deleted dashboard, observation or RCA revision stays in the trash until the workspace's trash_retention passes, and then the server deletes it for good.\nYou see and restore what you could delete.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.trashListCommand(), a.trashRestoreCommand(), a.trashDeleteCommand())
	return cmd
}

func trashKind(value string) (string, error) {
	switch value {
	case "dashboard", "observation", "rca":
		return value, nil
	}
	return "", usagef("the kind must be dashboard, observation or rca, not %q", text(value))
}

func (a *app) trashListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list [--kind dashboard|observation|rca]",
		Short: "List the trash you can restore, most recently deleted first",
		Args:  noArgs,
		RunE:  a.runTrashList,
	}
	addNumberedPageFlags(cmd, &a.trashList.pageOptions, maxTrashPage)
	cmd.Flags().StringVar(&a.trashList.kind, "kind", "", "only items of this kind: dashboard, observation or rca")
	return cmd
}

func (o trashListOptions) query() (url.Values, error) {
	query := o.pageOptions.query()
	if o.kind != "" {
		kind, err := trashKind(o.kind)
		if err != nil {
			return nil, err
		}
		query.Set("kind", kind)
	}
	return query, nil
}

func (a *app) runTrashList(cmd *cobra.Command, _ []string) error {
	if err := a.trashList.check(); err != nil {
		return err
	}
	query, err := a.trashList.query()
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.getPages(cmd.Context(), "trash", query, a.trashList.all)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page trashListBody) error {
		rows := make([][]string, 0, len(page.Items))
		for _, item := range page.Items {
			rows = append(rows, []string{text(item.Kind), text(item.ID), text(trashSubject(item)), text(item.Folder.Title), text(item.DeletedBy.Label), when(item.DeletedAt), when(item.PurgeAt)})
		}
		out.table([]string{"KIND", "ID", "TITLE", "FOLDER", "DELETED BY", "DELETED", "GONE FOR GOOD"}, rows)
		a.trashList.footer(out, len(page.Items), page.TotalCount, page.NextCursor)
		return nil
	})
}

func trashSubject(item trashRow) string {
	if item.ObservationID == nil || item.Revision == nil {
		return item.Title
	}
	return item.Title + " (observation " + *item.ObservationID + ", revision " + strconv.Itoa(*item.Revision) + ")"
}

func (a *app) trashRestoreCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "restore dashboard|observation <id> | restore rca <observation-id> <revision>",
		Short: "Restore a dashboard, observation or RCA revision from the trash",
		Long:  "restore puts the item back where it was, with everything that belonged to it.\nIt needs what deleting it needs: Edit on the folder for a dashboard or an RCA revision, and Manage on the folder, or Edit for its author, for an observation.",
		Args:  rangeArgs(2, 3, "a kind and an id, or rca, an observation id and a revision"),
		RunE:  a.runTrashRestore,
	}
}

func (a *app) runTrashRestore(cmd *cobra.Command, args []string) error {
	kind, err := trashKind(args[0])
	if err != nil {
		return err
	}
	if (kind == "rca") != (len(args) == 3) {
		return usagef("restore takes dashboard|observation <id>, or rca <observation-id> <revision>")
	}
	id, err := parseID(args[1])
	if err != nil {
		return err
	}
	path := kind + "s/" + id + "/restore"
	if kind == "rca" {
		revision, err := strconv.Atoi(args[2])
		if err != nil || revision < 1 {
			return usagef("the revision must be a positive whole number, not %q", text(args[2]))
		}
		path = "observations/" + id + "/rcas/" + strconv.Itoa(revision) + "/restore"
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.post(cmd.Context(), path, struct{}{})
	if err != nil {
		return err
	}
	if a.json {
		a.output().body(data)
		return nil
	}
	a.output().confirm("Restored %s %s", kind, text(id))
	return nil
}

func (a *app) trashDeleteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "delete dashboard|observation|rca <id>",
		Short: "Delete an item in the trash for good",
		Long:  "delete removes the item and everything that belonged to it now, instead of when the trash retention passes; it cannot be undone.\nTake the id from trash list.",
		Args:  exactArgs(2, "a kind and an id"),
		RunE:  a.runTrashDelete,
	}
}

func (a *app) runTrashDelete(cmd *cobra.Command, args []string) error {
	kind, err := trashKind(args[0])
	if err != nil {
		return err
	}
	id, err := parseID(args[1])
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	if _, err := c.delete(cmd.Context(), "trash/"+kind+"/"+id); err != nil {
		return err
	}
	if !a.json {
		a.output().confirm("Deleted %s %s for good", kind, text(id))
	}
	return nil
}
