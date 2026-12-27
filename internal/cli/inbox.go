package cli

import (
	"cmp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

const maxInboxPage = 100

var (
	inboxViews   = []string{"for_you", "proposals", "mentions", "everything"}
	inboxFilters = []string{"open", "unread", "done"}
)

type inboxOptions struct {
	pageOptions
	view   string
	filter string
}

type inboxBody struct {
	Items []struct {
		State  string    `json:"state"`
		Reason *string   `json:"reason"`
		Type   string    `json:"type"`
		Actor  actorText `json:"actor"`
		Target struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		} `json:"target"`
		TargetTitle *string `json:"target_title"`
		Excerpt     *string `json:"excerpt"`
		Question    *string `json:"question"`
		CreatedAt   string  `json:"created_at"`
	} `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

func (a *app) inboxCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "inbox",
		Short:   "List what asks something of you, newest first",
		Long:    "inbox lists your own inbox from the last 30 days: mentions, replies, proposals, failed runs, questions from agents and access requests." + personalLong,
		Example: "  observebase inbox\n  observebase inbox --view mentions --filter unread",
		Args:    noArgs,
		RunE:    a.runInbox,
	}
	addPageFlags(cmd, &a.inbox.pageOptions, maxInboxPage)
	cmd.Flags().StringVar(&a.inbox.view, "view", "for_you", "what to list: "+strings.Join(inboxViews, ", "))
	cmd.Flags().StringVar(&a.inbox.filter, "filter", "open", "which items: "+strings.Join(inboxFilters, ", "))
	return cmd
}

func (a *app) runInbox(cmd *cobra.Command, _ []string) error {
	opts := a.inbox
	if err := opts.check(); err != nil {
		return err
	}
	if !slices.Contains(inboxViews, opts.view) {
		return usagef("--view must be %s, not %q", strings.Join(inboxViews, ", "), text(opts.view))
	}
	if !slices.Contains(inboxFilters, opts.filter) {
		return usagef("--filter must be %s, not %q", strings.Join(inboxFilters, ", "), text(opts.filter))
	}
	c, err := a.newUserClient()
	if err != nil {
		return err
	}
	query := opts.query()
	query.Set("view", opts.view)
	query.Set("filter", opts.filter)
	data, err := c.getPages(cmd.Context(), "inbox", query, opts.all)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page inboxBody) error {
		if len(page.Items) == 0 {
			out.notice("Nothing in your inbox")
			return nil
		}
		rows := make([][]string, 0, len(page.Items))
		for _, i := range page.Items {
			said := cmp.Or(orEmpty(i.Excerpt), orEmpty(i.Question))
			rows = append(rows, []string{when(i.CreatedAt), text(i.State), text(cmp.Or(orEmpty(i.Reason), i.Type)), text(i.Actor.String()), orDash(i.TargetTitle), text(i.Target.Kind + "/" + i.Target.ID), orDash(&said)})
		}
		out.table([]string{"WHEN", "STATE", "REASON", "FROM", "ABOUT", "TARGET", "TEXT"}, rows)
		pageFooter(out, len(page.Items), nil, page.NextCursor)
		return nil
	})
}
