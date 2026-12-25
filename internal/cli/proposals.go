package cli

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

var (
	proposalStates = []string{"open", "merged", "discarded", "all"}
	choiceKinds    = []string{"panel", "variable", "setting", "field"}
	choiceSides    = []string{"ours", "theirs"}
)

type proposalRow struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Title  string `json:"title"`
	Author struct {
		Name string `json:"name"`
	} `json:"author"`
	OriginClient   *string  `json:"origin_client"`
	DashboardID    string   `json:"dashboard_id"`
	Revision       int      `json:"revision"`
	BaseVersion    int      `json:"base_version"`
	LatestVersion  int      `json:"latest_version"`
	Summary        string   `json:"summary"`
	MergedVersion  *int     `json:"merged_version"`
	CloseReason    *string  `json:"close_reason"`
	Behind         bool     `json:"behind"`
	AllowedActions []string `json:"allowed_actions"`
	Warning        string   `json:"warning"`
}

type proposalDetail struct {
	proposalRow
	Changes []struct {
		Kind   string `json:"kind"`
		ID     string `json:"id"`
		Change string `json:"change"`
	} `json:"changes"`
	Conflicts []struct {
		Kind    string `json:"kind"`
		ID      string `json:"id"`
		Message string `json:"message"`
	} `json:"conflicts"`
	TargetVersion *int `json:"target_version"`
	PanelCounts   *struct {
		Added   int `json:"added"`
		Changed int `json:"changed"`
		Removed int `json:"removed"`
		Moved   int `json:"moved"`
	} `json:"panel_counts"`
	PanelChanges []panelChange    `json:"panel_changes"`
	WaitingFor   *proposalWaiting `json:"waiting_for"`
}

type proposalWaiting struct {
	Kind string `json:"kind"`
	User *struct {
		Name string `json:"name"`
	} `json:"user"`
}

func (w proposalWaiting) String() string {
	switch {
	case w.User != nil && w.Kind == "requester":
		return text(w.User.Name) + ", who asked for it"
	case w.User != nil:
		return text(w.User.Name) + ", who can edit the dashboard"
	}
	return "an editor of the dashboard"
}

type panelChange struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Fields   []string `json:"fields"`
	Comments *int     `json:"comments"`
}

type proposalListBody struct {
	Proposals  []proposalRow `json:"proposals"`
	NextCursor *string       `json:"next_cursor"`
}

type proposalDiscardBody struct {
	Reason string `json:"reason,omitempty"`
}

type mergeChoice struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Take string `json:"take"`
}

func droppedUnits(choices []mergeChoice) string {
	var units []string
	for _, c := range choices {
		if c.Take == "ours" {
			units = append(units, c.Kind+" "+strconv.Quote(c.ID))
		}
	}
	return strings.Join(units, ", ")
}

type proposalMergeBody struct {
	Revision int           `json:"revision"`
	Choices  []mergeChoice `json:"choices,omitempty"`
}

func (a *app) proposalsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "proposals",
		Short: "List, read, merge and discard proposed changes to dashboards and knowledge",
		Long:  "proposals works the changes waiting to be merged into a dashboard: a save by someone who cannot edit it or whose connection is in propose mode ends in one, and so does a revise run of a service account, of a connection in propose mode or of a health repair, and a draft that someone who may only propose saves.\nA user who can edit merges a proposal into the dashboard as a new version, or discards it.\nshow, merge and discard also take a change suggested to a runbook or a lesson, from observebase knowledge proposals.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.proposalsListCommand(), a.proposalsShowCommand(), a.proposalsMergeCommand(), a.proposalsDiscardCommand())
	return cmd
}

func (a *app) proposalsListCommand() *cobra.Command {
	var state string
	var page pageOptions
	cmd := &cobra.Command{
		Use:   "list <dashboard-id> [--state open|merged|discarded|all]",
		Short: "List the proposals on a dashboard, newest first",
		Long:  "list prints the open proposals of a dashboard, newest first, with their state, revision and whether the dashboard has moved on since they were based on it.\n--state merged, discarded or all shows the closed ones as well.",
		Args:  exactArgs(1, "one dashboard id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			if err := page.check(); err != nil {
				return err
			}
			query := page.query()
			if state != "" {
				if !slices.Contains(proposalStates, state) {
					return usagef("--state must be one of %s", strings.Join(proposalStates, ", "))
				}
				query.Set("state", state)
			}
			return a.proposalsList(cmd, id, query, page.all)
		},
	}
	addPageFlags(cmd, &page, maxProposalPage)
	cmd.Flags().StringVar(&state, "state", "", "open, merged, discarded or all; default open")
	return cmd
}

func (a *app) proposalsList(cmd *cobra.Command, dashboardID string, query url.Values, all bool) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.getPages(cmd.Context(), "dashboards/"+dashboardID+"/proposals", query, all)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(page proposalListBody) error {
		rows := make([][]string, 0, len(page.Proposals))
		for _, p := range page.Proposals {
			rows = append(rows, []string{text(p.ID), text(p.State), strconv.Itoa(p.Revision), behindText(p.Behind), text(p.Title)})
		}
		out.table([]string{"ID", "STATE", "REVISION", "BEHIND", "TITLE"}, rows)
		pageFooter(out, len(page.Proposals), nil, page.NextCursor)
		return nil
	})
}

func behindText(behind bool) string {
	if behind {
		return "behind main"
	}
	return "-"
}

func (a *app) proposalsShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show <proposal-id>",
		Short: "Show a proposal with its changes and conflicts",
		Long:  "show prints a proposal's summary, what it adds, changes, removes or moves compared with the version it is based on, the conflicts a merge onto the latest version would hit, and the actions you may take now.\nA merge needs the revision shown here.",
		Args:  exactArgs(1, "one proposal id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			return a.observationCall(cmd, http.MethodGet, "proposals/"+id, nil, func(out *output, data []byte) error {
				head, err := decode[struct {
					Kind string `json:"kind"`
				}](data)
				if err != nil {
					return err
				}
				if head.Kind == "knowledge" {
					suggested, err := decode[knowledgeProposalRow](data)
					if err != nil {
						return err
					}
					printKnowledgeProposal(out, suggested)
					return nil
				}
				shown, err := decode[proposalDetail](data)
				if err != nil {
					return err
				}
				printProposal(out, shown)
				return nil
			})
		},
	}
}

func printProposal(out *output, p proposalDetail) {
	base := "version " + strconv.Itoa(p.BaseVersion)
	if p.Behind {
		base += " (latest " + strconv.Itoa(p.LatestVersion) + ", behind main)"
	}
	pairs := [][2]string{
		{"Title", text(p.Title)},
		{"ID", text(p.ID)},
		{"Dashboard", text(p.DashboardID)},
		{"State", text(p.State)},
		{"Revision", strconv.Itoa(p.Revision)},
		{"Based on", base},
	}
	if p.State == "open" && p.TargetVersion != nil {
		pairs = append(pairs, [2]string{"Merges as", "version " + strconv.Itoa(*p.TargetVersion)})
	}
	if c := p.PanelCounts; c != nil {
		pairs = append(pairs, [2]string{"Panels", strconv.Itoa(c.Added) + " added, " + strconv.Itoa(c.Changed) + " changed, " + strconv.Itoa(c.Removed) + " removed, " + strconv.Itoa(c.Moved) + " moved"})
	}
	pairs = append(pairs, [2]string{"Author", text(p.Author.Name)})
	if w := p.WaitingFor; w != nil {
		pairs = append(pairs, [2]string{"Waiting for", w.String()})
	}
	if p.OriginClient != nil {
		pairs = append(pairs, [2]string{"Via", text(*p.OriginClient)})
	}
	pairs = append(pairs, [2]string{"Summary", text(p.Summary)})
	if p.MergedVersion != nil {
		pairs = append(pairs, [2]string{"Merged as", "version " + strconv.Itoa(*p.MergedVersion)})
	}
	if p.CloseReason != nil {
		pairs = append(pairs, [2]string{"Discarded because", text(*p.CloseReason)})
	}
	out.fields(pairs)
	printProposalChanges(out, p)
	if len(p.Conflicts) > 0 {
		out.line("")
		out.line("Conflicts")
		for _, c := range p.Conflicts {
			out.line("  %s %s: %s", text(c.Kind), text(c.ID), text(c.Message))
		}
	}
	allowed := "-"
	if len(p.AllowedActions) > 0 {
		allowed = text(strings.Join(p.AllowedActions, ", "))
	}
	out.line("")
	out.line("Allowed actions: %s", allowed)
}

func printProposalChanges(out *output, p proposalDetail) {
	if len(p.Changes) == 0 {
		return
	}
	out.line("")
	out.line("Changes")
	panels := make(map[string]panelChange, len(p.PanelChanges))
	for _, c := range p.PanelChanges {
		panels[c.ID] = c
	}
	for _, c := range p.Changes {
		detail := ""
		if pc, ok := panels[c.ID]; ok && c.Kind == "panel" {
			detail = panelDetail(pc)
		}
		out.line("  %s %s %s%s", text(c.Change), text(c.Kind), text(c.ID), detail)
	}
}

func panelDetail(c panelChange) string {
	var b strings.Builder
	if c.Title != "" {
		b.WriteString(" " + strconv.Quote(text(c.Title)))
	}
	if len(c.Fields) > 0 {
		b.WriteString(" (" + text(strings.Join(c.Fields, ", ")) + ")")
	}
	if c.Comments != nil && *c.Comments > 0 {
		b.WriteString(", " + strconv.Itoa(*c.Comments) + " comments stay on older versions")
	}
	return b.String()
}

func (a *app) proposalsMergeCommand() *cobra.Command {
	var revision int
	var takes []string
	cmd := &cobra.Command{
		Use:   "merge <proposal-id> --revision <n> [--take <kind>:<id>=ours|theirs]...",
		Short: "Merge a proposal into its dashboard or knowledge entry",
		Long:  "merge saves the proposal as the next version of its dashboard; it needs Edit on the dashboard and a connection that is not in propose mode.\n--revision is the revision from observebase proposals show; a proposal that gained a newer revision answers proposal_changed.\nWhere the dashboard and the proposal changed the same unit, --take names the side to keep: ours keeps the dashboard's unit and theirs takes the proposal's, for example --take panel:p1=theirs.\nThe merge runs the queries of the panels it changes before it saves.\nA proposal on knowledge saves the runbook or the lesson; its conflicts are fields, for example --take field:body=theirs.",
		Args:  exactArgs(1, "one proposal id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			if revision < 1 {
				return usagef("--revision <n> is required, the revision from observebase proposals show")
			}
			choices := make([]mergeChoice, len(takes))
			for i, raw := range takes {
				if choices[i], err = parseTake(raw); err != nil {
					return err
				}
			}
			return a.observationCall(cmd, http.MethodPost, "proposals/"+id+"/merge", proposalMergeBody{Revision: revision, Choices: choices}, func(out *output, data []byte) error {
				merged, err := decode[proposalRow](data)
				if err != nil {
					return err
				}
				dropped := droppedUnits(choices)
				switch {
				case merged.Kind == "knowledge":
					out.confirm("Merged into the knowledge base")
				case merged.MergedVersion != nil:
					out.confirm("Merged as version %d", *merged.MergedVersion)
				case dropped != "":
					out.confirm("Merged without a new version")
				default:
					out.confirm("Already in the dashboard")
				}
				if dropped != "" {
					out.confirm("The proposed change to %s was dropped; %s keeps its own", dropped, keeperOf(merged.Kind))
				}
				out.warnOfEdit(merged.Warning)
				return nil
			})
		},
	}
	cmd.Flags().IntVar(&revision, "revision", 0, "the proposal's revision from observebase proposals show")
	cmd.Flags().StringArrayVar(&takes, "take", nil, "which side wins a conflict, <kind>:<id>=ours|theirs; repeat for each conflict")
	return cmd
}

func keeperOf(kind string) string {
	if kind == "knowledge" {
		return "the entry"
	}
	return "the dashboard"
}

func parseTake(raw string) (mergeChoice, error) {
	bad := usagef("--take %q is not <kind>:<id>=ours|theirs with kind %s", text(raw), strings.Join(choiceKinds, ", "))
	kind, rest, found := strings.Cut(raw, ":")
	if !found {
		return mergeChoice{}, bad
	}
	cut := strings.LastIndex(rest, "=")
	if cut < 1 {
		return mergeChoice{}, bad
	}
	id, take := rest[:cut], rest[cut+1:]
	if !slices.Contains(choiceKinds, kind) || !slices.Contains(choiceSides, take) {
		return mergeChoice{}, bad
	}
	return mergeChoice{Kind: kind, ID: id, Take: take}, nil
}

func (a *app) proposalsDiscardCommand() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "discard <proposal-id> [--reason <text>]",
		Short: "Close a proposal without saving it",
		Long:  "discard closes an open proposal without saving its change.\nIts author may, and so may someone who can edit the dashboard on a connection that is not in propose mode.\n--reason, at most 500 characters, says why; the proposal shows it and the activity log records it.",
		Args:  exactArgs(1, "one proposal id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			return a.observationCall(cmd, http.MethodPost, "proposals/"+id+"/discard", proposalDiscardBody{Reason: reason}, func(out *output, _ []byte) error {
				out.confirm("Discarded")
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why the proposal is discarded, up to 500 characters")
	return cmd
}
