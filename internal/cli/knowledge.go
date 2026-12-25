package cli

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

var knowledgeKinds = []string{"runbook", "lesson"}

type knowledgeRow struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Title      string    `json:"title"`
	Services   []string  `json:"services"`
	Version    int       `json:"version"`
	Author     actorText `json:"author"`
	ApprovedBy *string   `json:"approved_by"`
	SourcePath *string   `json:"source_path"`
	SourceGone bool      `json:"source_gone"`
	UpdatedAt  string    `json:"updated_at"`
	Body       string    `json:"body"`
}

type knowledgeListBody struct {
	Knowledge  []knowledgeRow `json:"knowledge"`
	NextCursor *string        `json:"next_cursor"`
}

type knowledgeProposalRow struct {
	ID             string        `json:"id"`
	Kind           string        `json:"kind"`
	KnowledgeID    *string       `json:"knowledge_id"`
	EntryKind      string        `json:"entry_kind"`
	Services       []string      `json:"services"`
	State          string        `json:"state"`
	Title          string        `json:"title"`
	Revision       int           `json:"revision"`
	BaseVersion    *int          `json:"base_version"`
	LatestVersion  *int          `json:"latest_version"`
	Summary        string        `json:"summary"`
	Actor          actorText     `json:"actor"`
	CloseReason    *string       `json:"close_reason"`
	AllowedActions []string      `json:"allowed_actions"`
	Entry          *knowledgeRow `json:"entry"`
	Changed        []string      `json:"changed"`
	Conflicts      []string      `json:"conflicts"`
}

type knowledgeProposalListBody struct {
	Proposals  []knowledgeProposalRow `json:"proposals"`
	NextCursor *string                `json:"next_cursor"`
}

func (a *app) knowledgeCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "knowledge",
		Short: "List and read runbooks and lessons, and the changes suggested to them",
		Long:  "knowledge reads the workspace's runbooks and lessons, which agents read at the start of a run.\nobservebase proposals merge or discard settles a suggested change.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.knowledgeListCommand(), a.knowledgeShowCommand(), a.knowledgeProposalsCommand())
	return cmd
}

func (a *app) knowledgeListCommand() *cobra.Command {
	var kind, service, words string
	var page pageOptions
	cmd := &cobra.Command{
		Use:   "list [--kind runbook|lesson] [--service <name>] [--search <words>]",
		Short: "List runbooks and lessons, last changed first",
		Long:  "list prints the runbooks and lessons, last changed first.\n--search keeps the entries that hold every word in their title, services or text.",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := page.check(); err != nil {
				return err
			}
			if kind != "" && !slices.Contains(knowledgeKinds, kind) {
				return usagef("--kind must be one of %s", strings.Join(knowledgeKinds, ", "))
			}
			query := page.query()
			for key, value := range map[string]string{"kind": kind, "service": service, "q": words} {
				if value != "" {
					query.Set(key, value)
				}
			}
			return a.knowledgePages(cmd, "knowledge", query, page.all, printKnowledgeList)
		},
	}
	addPageFlags(cmd, &page, maxKnowledgePage)
	cmd.Flags().StringVar(&kind, "kind", "", "only runbook or lesson")
	cmd.Flags().StringVar(&service, "service", "", "only entries about this service")
	cmd.Flags().StringVar(&words, "search", "", "only entries that hold these words")
	return cmd
}

func (a *app) knowledgePages(cmd *cobra.Command, path string, query url.Values, all bool, show func(*output, []byte) error) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.getPages(cmd.Context(), path, query, all)
	if err != nil {
		return err
	}
	out := a.output()
	if a.json {
		out.body(data)
		return nil
	}
	return show(out, data)
}

func printKnowledgeList(out *output, data []byte) error {
	page, err := decode[knowledgeListBody](data)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(page.Knowledge))
	for _, k := range page.Knowledge {
		rows = append(rows, []string{text(k.ID), text(k.Kind), when(k.UpdatedAt), servicesText(k.Services), text(k.Title)})
	}
	out.table([]string{"ID", "KIND", "UPDATED", "SERVICES", "TITLE"}, rows)
	pageFooter(out, len(page.Knowledge), nil, page.NextCursor)
	return nil
}

func servicesText(services []string) string {
	if len(services) == 0 {
		return "-"
	}
	return text(strings.Join(services, ", "))
}

func (a *app) knowledgeShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show <knowledge-id>",
		Short: "Show one runbook or lesson",
		Long:  "show prints a runbook or a lesson with its text, who wrote and approved it, and the file it comes from.",
		Args:  exactArgs(1, "one knowledge id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			return a.observationCall(cmd, http.MethodGet, "knowledge/"+id, nil, func(out *output, data []byte) error {
				k, err := decode[knowledgeRow](data)
				if err != nil {
					return err
				}
				pairs := [][2]string{
					{"Title", text(k.Title)}, {"ID", text(k.ID)}, {"Kind", text(k.Kind)}, {"Version", strconv.Itoa(k.Version)},
					{"Services", servicesText(k.Services)}, {"Author", text(k.Author.String())}, {"Approved by", orDash(k.ApprovedBy)},
				}
				if k.SourcePath != nil {
					source := text(*k.SourcePath)
					if k.SourceGone {
						source += " (the file is gone)"
					}
					pairs = append(pairs, [2]string{"File", source})
				}
				out.fields(append(pairs, [2]string{"Updated", when(k.UpdatedAt)}))
				printKnowledgeText(out, k.Body)
				return nil
			})
		},
	}
}

func printKnowledgeText(out *output, body string) {
	out.line("")
	for line := range strings.SplitSeq(body, "\n") {
		out.line("%s", text(line))
	}
}

func (a *app) knowledgeProposalsCommand() *cobra.Command {
	var state, entry string
	var page pageOptions
	cmd := &cobra.Command{
		Use:   "proposals [--state open|merged|discarded|all] [--entry <knowledge-id>]",
		Short: "List suggested runbooks and lessons, newest first",
		Long:  "proposals prints the new entries and the changes that wait for a review, newest first.\nRead one with observebase proposals show, then merge or discard it.",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := page.check(); err != nil {
				return err
			}
			if state != "" && !slices.Contains(proposalStates, state) {
				return usagef("--state must be one of %s", strings.Join(proposalStates, ", "))
			}
			query := page.query()
			if state != "" {
				query.Set("state", state)
			}
			if entry != "" {
				id, err := parseID(entry)
				if err != nil {
					return err
				}
				query.Set("knowledge_id", id)
			}
			return a.knowledgePages(cmd, "knowledge/proposals", query, page.all, printKnowledgeProposals)
		},
	}
	addPageFlags(cmd, &page, maxProposalPage)
	cmd.Flags().StringVar(&state, "state", "", "open, merged, discarded or all; default open")
	cmd.Flags().StringVar(&entry, "entry", "", "only suggestions about this knowledge id")
	return cmd
}

func printKnowledgeProposals(out *output, data []byte) error {
	page, err := decode[knowledgeProposalListBody](data)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(page.Proposals))
	for _, p := range page.Proposals {
		rows = append(rows, []string{text(p.ID), text(p.State), strconv.Itoa(p.Revision), p.what(), text(p.Title)})
	}
	out.table([]string{"ID", "STATE", "REVISION", "SUGGESTS", "TITLE"}, rows)
	pageFooter(out, len(page.Proposals), nil, page.NextCursor)
	return nil
}

func (p knowledgeProposalRow) what() string {
	if p.BaseVersion == nil {
		return "new " + text(p.EntryKind)
	}
	return "change to a " + text(p.EntryKind)
}

func printKnowledgeProposal(out *output, p knowledgeProposalRow) {
	pairs := [][2]string{
		{"Title", text(p.Title)}, {"ID", text(p.ID)}, {"Suggests", p.what()}, {"Entry", orDash(p.KnowledgeID)}, {"State", text(p.State)},
		{"Revision", strconv.Itoa(p.Revision)}, {"Services", servicesText(p.Services)}, {"Author", text(p.Actor.String())},
	}
	if p.Summary != p.Title {
		pairs = append(pairs, [2]string{"Summary", text(p.Summary)})
	}
	if len(p.Changed) > 0 {
		pairs = append(pairs, [2]string{"Changes", text(strings.Join(p.Changed, ", "))})
	}
	if p.CloseReason != nil {
		pairs = append(pairs, [2]string{"Discarded because", text(*p.CloseReason)})
	}
	out.fields(pairs)
	if p.Entry != nil {
		printKnowledgeText(out, p.Entry.Body)
	}
	if len(p.Conflicts) > 0 {
		out.line("")
		out.line("Conflicts")
		for _, field := range p.Conflicts {
			out.line("  field %s: the entry changed too", text(field))
		}
	}
	allowed := "-"
	if len(p.AllowedActions) > 0 {
		allowed = text(strings.Join(p.AllowedActions, ", "))
	}
	out.line("")
	out.line("Allowed actions: %s", allowed)
}
