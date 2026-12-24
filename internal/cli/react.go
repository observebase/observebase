package cli

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

type reactionActor struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type reaction struct {
	Emoji  string          `json:"emoji"`
	Count  int             `json:"count"`
	Mine   bool            `json:"mine"`
	Actors []reactionActor `json:"actors"`
}

type messageReactions struct {
	MessageID string     `json:"message_id"`
	Reactions []reaction `json:"reactions"`
}

func (a *app) reactCommand() *cobra.Command {
	var remove bool
	cmd := &cobra.Command{
		Use:     "react <message-id> <emoji>",
		Short:   "React to a message with an emoji, or remove your reaction",
		Long:    "react adds your reaction to a message you can read, a comment in a thread or a turn of a chat, and prints the message's reactions.\nA service-account key reacts as its agent. Reacting twice with the same emoji changes nothing, and --remove takes your reaction away.\nA reaction is one emoji, and a message has at most 20 different ones.",
		Example: "  observebase react <message-id> 👀\n  observebase react <message-id> 👀 --remove",
		Args:    exactArgs(2, "a message id and one emoji"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			emoji := strings.TrimSpace(args[1])
			if emoji == "" {
				return usagef("react needs an emoji")
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := toggleReaction(cmd.Context(), c, id, emoji, remove)
			if err != nil {
				return err
			}
			out := a.output()
			return render(out, data, func(got messageReactions) error {
				if remove {
					out.confirm("Removed %s from message %s", text(emoji), text(got.MessageID))
				} else {
					out.confirm("Reacted %s to message %s", text(emoji), text(got.MessageID))
				}
				if summary := reactionSummary(got.Reactions); summary != "" {
					out.line("%s", text(summary))
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&remove, "remove", false, "remove your reaction instead of adding it")
	return cmd
}

func toggleReaction(ctx context.Context, c *client, id, emoji string, remove bool) ([]byte, error) {
	path := "messages/" + id + "/reactions/" + url.PathEscape(emoji)
	if remove {
		return c.delete(ctx, path)
	}
	return c.do(ctx, http.MethodPut, path, nil, nil)
}

func reactionSummary(list []reaction) string {
	parts := make([]string, 0, len(list))
	for _, r := range list {
		parts = append(parts, r.Emoji+" "+strconv.Itoa(r.Count))
	}
	return strings.Join(parts, ", ")
}
