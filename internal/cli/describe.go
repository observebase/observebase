package cli

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

type describeOptions struct {
	dashboard   string
	observation string
	datasource  string
	budget      int
}

type cardRef struct {
	Kind     string  `json:"kind"`
	ID       string  `json:"id"`
	ParentID *string `json:"parent_id"`
}

type cardBody struct {
	cardRef
	Title string    `json:"title"`
	Text  string    `json:"text"`
	Links []cardRef `json:"links"`
	State *struct {
		Name           string   `json:"name"`
		AllowedActions []string `json:"allowed_actions"`
	} `json:"state"`
}

func (a *app) describeCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "describe <kind> <id> [--dashboard <id>] [--observation <id>] [--datasource <uid>] [--budget 2000]",
		Short: "Print the card of one dashboard, panel, observation, block, proposal, answer, saved search, knowledge entry, datasource, service or custom agent",
		Long: "describe prints an object's card: its title, a short text, the objects it links to and its state with the actions you may take.\n" +
			"kind is dashboard, panel, observation, block, proposal, answer, saved_search, knowledge, datasource, service, custom_agent, chat, thread or run; a datasource's id is its uid and a service's id is its name.\n" +
			"A panel needs --dashboard and a block --observation; a service may take --datasource, and is then found only if that datasource lists it.\n" +
			"An object you cannot read answers not found, the same as an unknown id.",
		Example: "  observebase describe dashboard 0190a5c0-0000-7000-8000-000000000001\n" +
			"  observebase describe panel latency --dashboard 0190a5c0-0000-7000-8000-000000000001 --budget 500",
		Args: exactArgs(2, "a kind and an id"),
		RunE: a.runDescribe,
	}
	flags := cmd.Flags()
	flags.StringVar(&a.describing.dashboard, "dashboard", "", "the dashboard id of a panel")
	flags.StringVar(&a.describing.observation, "observation", "", "the observation id of a block")
	flags.StringVar(&a.describing.datasource, "datasource", "", "the datasource uid of a service")
	flags.IntVar(&a.describing.budget, "budget", 0, "most bytes of title, text and links, 200 to 16000; default 2000")
	return cmd
}

func (o describeOptions) query(id string) (url.Values, error) {
	query := url.Values{"id": {id}}
	for name, value := range map[string]string{"dashboard_id": o.dashboard, "observation_id": o.observation} {
		id, err := optionalID(value)
		if err != nil {
			return nil, err
		}
		if id != "" {
			query.Set(name, id)
		}
	}
	if o.datasource != "" {
		query.Set("datasource_uid", o.datasource)
	}
	if o.budget != 0 {
		query.Set("budget", strconv.Itoa(o.budget))
	}
	return query, nil
}

func (a *app) runDescribe(cmd *cobra.Command, args []string) error {
	query, err := a.describing.query(args[1])
	if err != nil {
		return err
	}
	data, err := a.fetch(cmd.Context(), "objects/"+url.PathEscape(args[0])+"/card", query)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(card cardBody) error {
		title := card.Title
		if title == "" {
			title = "(no title)"
		}
		out.line("%s  %s", refText(card.cardRef), text(title))
		for line := range strings.SplitSeq(card.Text, "\n") {
			out.line("%s", text(line))
		}
		if card.State != nil {
			actions := "none"
			if len(card.State.AllowedActions) > 0 {
				actions = text(strings.Join(card.State.AllowedActions, ", "))
			}
			out.line("State: %s; you may: %s", text(card.State.Name), actions)
		}
		for _, link := range card.Links {
			out.line("Links to %s", refText(link))
		}
		return nil
	})
}

func refText(r cardRef) string {
	s := text(r.Kind) + " " + text(r.ID)
	if r.ParentID != nil {
		s += " in " + text(*r.ParentID)
	}
	return s
}
