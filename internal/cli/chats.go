package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/observebase/observebase/internal/anchor"
)

const (
	maxChatPage        = 50
	maxChatMessagePage = 200
)

type chatMessagesBody struct {
	ChatID     string           `json:"chat_id"`
	Messages   []chatMessageRow `json:"messages"`
	NextCursor *string          `json:"next_cursor"`
	TotalCount *int             `json:"total_count"`
}

type chatMessageRow struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Body      string    `json:"body"`
	Actor     actorText `json:"actor"`
	CreatedAt string    `json:"created_at"`
	Run       *struct {
		ID    string `json:"id"`
		State string `json:"state"`
	} `json:"run"`
	Thread *struct {
		Replies    int     `json:"replies"`
		ResolvedAt *string `json:"resolved_at"`
	} `json:"thread"`
}

type chatTurnRow struct {
	ID      string         `json:"id"`
	State   string         `json:"state"`
	Prompt  string         `json:"prompt"`
	Anchor  *anchor.Anchor `json:"anchor"`
	BlockID *string        `json:"block_id"`
}

type chatRow struct {
	ID             string       `json:"id"`
	Title          string       `json:"title"`
	Visibility     string       `json:"visibility"`
	DashboardID    *string      `json:"dashboard_id"`
	DashboardTitle *string      `json:"dashboard_title"`
	ObservationID  *string      `json:"observation_id"`
	PinnedAt       *string      `json:"pinned_at"`
	LastTurnAt     string       `json:"last_turn_at"`
	Turns          int          `json:"turns"`
	LastTurn       *chatTurnRow `json:"last_turn"`
	Owner          chatOwnerRow `json:"owner"`
	ReadOnly       bool         `json:"read_only"`
}

type chatOwnerRow struct {
	Name string `json:"name"`
}

type chatListBody struct {
	Chats      []chatRow `json:"chats"`
	NextCursor *string   `json:"next_cursor"`
	TotalCount *int      `json:"total_count"`
}

type chatDetailBody struct {
	Chat  chatRow       `json:"chat"`
	Turns []chatTurnRow `json:"turns"`
}

type chatListOptions struct {
	scope       string
	query       string
	pinned      bool
	mine        bool
	dashboard   string
	observation string
	subject     string
	visibility  string
	agent       string
}

func (a *app) chatsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "chats",
		Short: "Open, list, read, pin and archive your chats with the agent",
		Long:  "chats works the chats you had with the built-in agent: each prompt you send is a turn of one.\nYou and Superusers can read your private chats, and nobody else sees them; a Superuser reads anyone's read only.\nobservebase --chat <id> asks the next turn of a chat, and chats scope sets what its later turns read.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.chatsListCommand(), a.chatsShowCommand(), a.chatsMessagesCommand(), a.chatsNewCommand(), a.chatsPostCommand(), a.chatsPinCommand(true), a.chatsPinCommand(false), a.chatsScopeCommand(), a.chatsArchiveCommand())
	return cmd
}

func (a *app) chatsListCommand() *cobra.Command {
	var opts chatListOptions
	var page pageOptions
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List your chats, pinned ones first, then the one most recently asked in",
		Long:  "list prints your chats, pinned ones first and then the one most recently asked in, with how many turns each has and the state of its last turn.\nShared chats you took part in, by writing in them, being mentioned in them or starting a run in them, are listed with your own; --visibility keeps one kind.\n--scope all orders everyone's chats by their last turn only.\nArchived chats are left out.",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := page.check(); err != nil {
				return err
			}
			query := page.query()
			if err := opts.apply(cmd, query); err != nil {
				return err
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.getPages(cmd.Context(), "chats", query, page.all)
			if err != nil {
				return err
			}
			out := a.output()
			return render(out, data, func(list chatListBody) error {
				rows := make([][]string, 0, len(list.Chats))
				for _, chat := range list.Chats {
					state := "-"
					if chat.LastTurn != nil {
						state = requestStateWord(chat.LastTurn.State)
					}
					row := []string{text(chat.ID)}
					if opts.everyone() {
						row = append(row, text(chat.Owner.Name))
					}
					rows = append(rows, append(row, pinnedWord(chat.PinnedAt), state, strconv.Itoa(chat.Turns), when(chat.LastTurnAt), chat.dashboardLabel(), firstLine(chat.Title)))
				}
				header := []string{"ID", "PINNED", "LAST TURN", "TURNS", "ASKED", "DASHBOARD", "TITLE"}
				if opts.everyone() {
					header = []string{"ID", "OWNER", "PINNED", "LAST TURN", "TURNS", "ASKED", "DASHBOARD", "TITLE"}
				}
				out.table(header, rows)
				page.footer(out, len(list.Chats), list.TotalCount, list.NextCursor)
				return nil
			})
		},
	}
	addNumberedPageFlags(cmd, &page, maxChatPage)
	flags := cmd.Flags()
	flags.StringVar(&opts.scope, "scope", "", "mine (default) or all, every user's chats, which needs a Superuser")
	flags.StringVar(&opts.query, "q", "", "keep chats whose title or any prompt contains this text")
	flags.BoolVar(&opts.pinned, "pinned", false, "keep only pinned chats, or only unpinned ones with --pinned=false")
	flags.StringVar(&opts.dashboard, "dashboard", "", "keep only the chats about this dashboard id")
	flags.StringVar(&opts.observation, "observation", "", "keep only the chats about this observation id")
	flags.StringVar(&opts.subject, "subject", "", "keep only the chats about home, or about kind:id with kind dashboard, observation, proposal or agent; leave the id out to keep every chat of the kind")
	flags.StringVar(&opts.visibility, "visibility", "", "keep only private or only shared chats")
	flags.BoolVar(&opts.mine, "mine", false, "keep only the chats you own or took part in, or only the others' with --mine=false, which needs --scope all")
	flags.StringVar(&opts.agent, "agent", "", "keep only the chats about this custom agent id or answered by it")
	return cmd
}

func pinnedWord(pinnedAt *string) string {
	if pinnedAt == nil {
		return "-"
	}
	return "yes"
}

func (c chatRow) dashboardLabel() string {
	if c.DashboardTitle != nil && *c.DashboardTitle != "" {
		return orDash(c.DashboardTitle)
	}
	return orDash(c.DashboardID)
}

func (o chatListOptions) everyone() bool {
	return o.scope == "all"
}

func (o chatListOptions) apply(cmd *cobra.Command, query url.Values) error {
	if o.scope != "" {
		if !slices.Contains(requestScopes, o.scope) {
			return usagef("--scope must be one of %s", strings.Join(requestScopes, ", "))
		}
		query.Set("scope", o.scope)
	}
	if o.query != "" {
		query.Set("q", o.query)
	}
	if cmd.Flags().Changed("pinned") {
		query.Set("pinned", strconv.FormatBool(o.pinned))
	}
	if cmd.Flags().Changed("mine") {
		query.Set("mine", strconv.FormatBool(o.mine))
	}
	if o.subject != "" {
		if _, _, err := parseChatSubject(o.subject, false); err != nil {
			return err
		}
		query.Set("subject", o.subject)
	}
	if o.visibility != "" {
		if o.visibility != "private" && o.visibility != "shared" {
			return usagef("--visibility must be private or shared")
		}
		query.Set("visibility", o.visibility)
	}
	for field, raw := range map[string]string{"dashboard_id": o.dashboard, "observation_id": o.observation, "custom_agent": o.agent} {
		if raw == "" {
			continue
		}
		id, err := parseID(raw)
		if err != nil {
			return err
		}
		query.Set(field, id)
	}
	return nil
}

func (a *app) chatsShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show <chat-id>",
		Short: "Print one of your chats, or as a Superuser anyone's, with every turn, oldest first",
		Long:  "show prints one of your chats and its turns, oldest first, each with its run id, state and prompt.\nA Superuser may show anyone's chat, read only, and the read is recorded in the audit trail.\nobservebase status <run-id> prints one turn in full.",
		Args:  exactArgs(1, "one chat id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			data, err := a.fetch(cmd.Context(), "chats/"+id, nil)
			if err != nil {
				return err
			}
			out := a.output()
			return render(out, data, func(detail chatDetailBody) error {
				out.fields([][2]string{
					{"Chat", text(detail.Chat.ID)},
					{"Owner", text(detail.Chat.Owner.Name)},
					{"Title", firstLine(detail.Chat.Title)},
					{"Dashboard", orDash(detail.Chat.DashboardID)},
					{"Dashboard title", orDash(detail.Chat.DashboardTitle)},
					{"Observation", orDash(detail.Chat.ObservationID)},
					{"Pinned", orDash(detail.Chat.PinnedAt)},
				})
				rows := make([][]string, 0, len(detail.Turns))
				for _, turn := range detail.Turns {
					rows = append(rows, []string{text(turn.ID), requestStateWord(turn.State), firstLine(turn.Prompt)})
				}
				out.line("")
				out.table([]string{"RUN", "STATE", "PROMPT"}, rows)
				for _, turn := range detail.Turns {
					switch {
					case turn.Anchor != nil:
						out.line("Run %s points at %s", text(turn.ID), anchorText(turn.Anchor))
					case turn.BlockID != nil:
						out.line("Run %s is about block %s", text(turn.ID), text(*turn.BlockID))
					}
				}
				return nil
			})
		},
	}
}

func (a *app) chatsMessagesCommand() *cobra.Command {
	var page pageOptions
	cmd := &cobra.Command{
		Use:   "messages <chat-id>",
		Short: "Print one of your chats as messages, newest first",
		Long:  "messages prints the messages of one of your chats, newest first, each with who wrote it, the run it wrote or started and how many replies its thread has.\nA thread's replies are left out.\nA Superuser may read anyone's chat, read only, and the read is recorded in the audit trail.",
		Args:  exactArgs(1, "one chat id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := page.check(); err != nil {
				return err
			}
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.getPages(cmd.Context(), "chats/"+id+"/messages", page.query(), page.all)
			if err != nil {
				return err
			}
			out := a.output()
			return render(out, data, func(list chatMessagesBody) error {
				rows := make([][]string, 0, len(list.Messages))
				for _, m := range list.Messages {
					run, state, replies := "-", "-", "-"
					if m.Run != nil {
						run, state = text(m.Run.ID), requestStateWord(m.Run.State)
					}
					if m.Thread != nil {
						replies = strconv.Itoa(m.Thread.Replies)
						if m.Thread.ResolvedAt != nil {
							replies += " resolved"
						}
					}
					rows = append(rows, []string{text(m.ID), when(m.CreatedAt), text(m.Actor.String()), run, state, replies, firstLine(m.Body)})
				}
				out.table([]string{"MESSAGE", "SENT", "FROM", "RUN", "STATE", "REPLIES", "BODY"}, rows)
				pageFooter(out, len(list.Messages), list.TotalCount, list.NextCursor)
				return nil
			})
		},
	}
	addPageFlags(cmd, &page, maxChatMessagePage)
	return cmd
}

func (a *app) chatsPinCommand(pin bool) *cobra.Command {
	use, short, long, done := "pin", "Pin one of your chats to the top of chats list", "pin keeps one of your chats at the top of chats list, as Pin does on the Chats page.\nPinning a pinned chat changes nothing.\nThe id must be a chat id from chats list; any other run id is refused.\nOnly the user who started the chat can pin it.", "Pinned"
	if !pin {
		use, short, long, done = "unpin", "Unpin one of your chats", "unpin returns one of your chats to its place by date in chats list.\nUnpinning an unpinned chat changes nothing.\nThe id must be a chat id from chats list; any other run id is refused.\nOnly the user who started the chat can unpin it.", "Unpinned"
	}
	return &cobra.Command{
		Use:   use + " <chat-id>",
		Short: short,
		Long:  long,
		Args:  exactArgs(1, "one chat id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			body, err := json.Marshal(map[string]bool{"pinned": pin})
			if err != nil {
				return fmt.Errorf("encode the request: %w", err)
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.do(cmd.Context(), http.MethodPut, "chats/"+id+"/state", nil, body)
			if err != nil {
				return notAChat(err, id)
			}
			out := a.output()
			if a.json {
				out.body(data)
				return nil
			}
			out.confirm("%s chat %s", done, id)
			return nil
		},
	}
}

func notAChat(err error, id string) error {
	var api *apiError
	if errors.As(err, &api) && api.status == http.StatusNotFound {
		return fmt.Errorf("%s is not one of your chats; use an id from observebase chats list, the first run of a chat", id)
	}
	return err
}

func (a *app) chatsArchiveCommand() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "archive <chat-id> --yes",
		Short: "Archive one of your chats and its turns so they leave your lists",
		Long:  "archive removes one of your chats, and every run in it, from chats list and runs list.\nThe runs stay readable with observebase status, and the dashboards and observations they made are kept.\nOnly the owner of a chat can archive it; a Superuser who can read it gets chat_read_only.\nA private chat with an agent comes back to the lists when you write in it. Nothing brings any other archived chat back, so archive needs --yes.",
		Args:  exactArgs(1, "one chat id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			if !yes {
				return usagef("archiving chat %s removes it and every run in it from your lists, and only a private chat with an agent comes back, when you write in it; rerun with --yes", id)
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.do(cmd.Context(), http.MethodPost, "chats/"+id+"/archive", nil, nil)
			if err != nil {
				return err
			}
			out := a.output()
			if a.json {
				out.body(data)
				return nil
			}
			out.confirm("Archived chat %s", id)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm that the chat and its runs leave your lists")
	return cmd
}
