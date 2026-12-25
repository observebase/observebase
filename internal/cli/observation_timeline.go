package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

type timelineEntry struct {
	Kind    string     `json:"kind"`
	At      string     `json:"at"`
	Text    string     `json:"text"`
	Outcome *string    `json:"outcome"`
	Actor   *actorText `json:"actor"`
}

type timelineBody struct {
	Entries    []timelineEntry `json:"entries"`
	NextCursor *string         `json:"next_cursor"`
}

const (
	timelineTextColumn = 80
)

func (a *app) observationTimelineCommand() *cobra.Command {
	var page pageOptions
	cmd := &cobra.Command{
		Use:   "timeline <observation-id>",
		Short: "Show what happened around an observation, the latest first",
		Long:  "timeline lists when the alerts of an observation fired and resolved, its verdicts, recovery checks, deploys, findings and messages, and when it was resolved or reopened.",
		Args:  exactArgs(1, "one observation id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			if err := page.check(); err != nil {
				return err
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.getPages(cmd.Context(), "observations/"+id+"/timeline", page.query(), page.all)
			if err != nil {
				return err
			}
			out := a.output()
			return render(out, data, func(listed timelineBody) error {
				rows := make([][]string, 0, len(listed.Entries))
				for _, e := range listed.Entries {
					who := "-"
					if e.Actor != nil {
						who = text(e.Actor.String())
					}
					rows = append(rows, []string{when(e.At), text(strings.ReplaceAll(e.Kind, "_", " ")), orDash(e.Outcome), who, truncate(text(e.Text), timelineTextColumn)})
				}
				out.table([]string{"TIME", "WHAT", "OUTCOME", "BY", "TEXT"}, rows)
				pageFooter(out, len(listed.Entries), nil, listed.NextCursor)
				return nil
			})
		},
	}
	addPageFlags(cmd, &page, maxTimelinePage)
	return cmd
}
