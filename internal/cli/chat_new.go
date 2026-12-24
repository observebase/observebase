package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

var chatSubjectKinds = []string{"home", "dashboard", "observation", "proposal", "agent"}

func parseChatSubject(raw string, needID bool) (kind string, id *string, err error) {
	kind, rawID, hasID := strings.Cut(raw, ":")
	if !containsString(chatSubjectKinds, kind) {
		return "", nil, usagef("the subject must be home or kind:id with kind %s", strings.Join(chatSubjectKinds[1:], ", "))
	}
	switch {
	case kind == "home" && hasID:
		return "", nil, usagef("the subject home takes no id")
	case kind == "home":
		return kind, nil, nil
	case !hasID && needID:
		return "", nil, usagef("the subject %s needs an id, as %s:<id>", kind, kind)
	case !hasID:
		return kind, nil, nil
	}
	parsed, err := parseID(rawID)
	if err != nil {
		return "", nil, err
	}
	return kind, &parsed, nil
}

func (a *app) chatsNewCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "new [subject]",
		Short: "Open a private chat about home, a dashboard, an observation, a proposal or a custom agent",
		Long:  "new opens an empty private chat and prints its id; ask in it with chats post <chat-id> <text>.\nThe subject is home, the default, or kind:id with kind dashboard, observation, proposal or agent, such as dashboard:<id>.\nA subject you cannot see is not found.",
		Args:  rangeArgs(0, 1, "at most one subject"),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := "home"
			if len(args) == 1 {
				raw = args[0]
			}
			kind, id, err := parseChatSubject(raw, true)
			if err != nil {
				return err
			}
			subject := map[string]any{"kind": kind}
			if id != nil {
				subject["id"] = *id
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.post(cmd.Context(), "chats", map[string]any{"subject": subject})
			if err != nil {
				return err
			}
			out := a.output()
			return render(out, data, func(chat chatRow) error {
				out.line("Opened chat %s", text(chat.ID))
				return nil
			})
		},
	}
}
