package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

type chatPosted struct {
	ChatID     string      `json:"chat_id"`
	MessageID  string      `json:"message_id"`
	ThreadID   *string     `json:"thread_id"`
	Run        *startedRun `json:"run"`
	RunRefusal *runRefusal `json:"run_refusal"`
}

type chatPostFlags struct {
	thread, kind, to, block, replyTo string
}

func (a *app) chatsPostCommand() *cobra.Command {
	var f chatPostFlags
	cmd := &cobra.Command{
		Use:   "post [flags] <chat-id> <text...>",
		Short: "Post a message in a chat, at its top level or in one of its threads",
		Long: "Everything after the id is the message, flag-like words included, so flags such as --json, -q, --thread or --kind must come before the id.\n" +
			"In one of your private chats the message is a new turn its responder answers; --kind investigate starts an investigation instead of an ask.\n" +
			"In a dashboard's, observation's or proposal's shared chat it starts a thread, or replies in the one --thread names, and asks an agent when the text mentions one or with --to agent, as threads reply does.\n" +
			"--thread takes the id of a thread's root message, from chats messages, or of any message of the thread.",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) < 1 {
				return usagef("%s takes a chat id and the message text", cmd.CommandPath())
			}
			body := strings.TrimSpace(strings.Join(args[1:], " "))
			if body == "-h" || body == "--help" {
				return cmd.Help()
			}
			chatID, err := parseID(args[0])
			if err != nil {
				return err
			}
			if body == "" {
				return usagef("post needs text")
			}
			payload, err := f.payload(body)
			if err != nil {
				return err
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			if err := c.addOwnTimeZone(cmd.Context(), payload, chatID); err != nil {
				return err
			}
			data, err := c.post(cmd.Context(), "chats/"+chatID+"/messages", payload)
			if err != nil {
				return err
			}
			out := a.output()
			if a.json {
				out.body(data)
				return nil
			}
			return printChatPosted(out, data)
		},
	}
	cmd.Flags().SetInterspersed(false)
	cmd.Flags().StringVar(&f.thread, "thread", "", "the root message of the thread to post in, or any message of it")
	cmd.Flags().StringVar(&f.kind, "kind", "", "in a private chat, ask (the default) or investigate")
	cmd.Flags().StringVar(&f.to, "to", "", "in a shared chat, agent to ask an agent or everyone for a plain message")
	cmd.Flags().StringVar(&f.block, "block", "", "in an observation's shared chat, the block the message is about")
	cmd.Flags().StringVar(&f.replyTo, "reply-to", "", "in a shared chat's thread, the message the post answers")
	return cmd
}

func (f chatPostFlags) payload(body string) (map[string]any, error) {
	payload := map[string]any{"body": body}
	for key, value := range map[string]string{"thread_id": f.thread, "block_id": f.block, "reply_to_id": f.replyTo} {
		if value == "" {
			continue
		}
		id, err := parseID(value)
		if err != nil {
			return nil, err
		}
		payload[key] = id
	}
	if f.kind != "" {
		payload["kind"] = f.kind
	}
	if f.to != "" {
		payload["to"] = f.to
	}
	return payload, nil
}

func printChatPosted(out *output, data []byte) error {
	posted, err := decode[chatPosted](data)
	if err != nil {
		return err
	}
	if posted.ThreadID != nil {
		out.line("Posted %s in thread %s of chat %s", text(posted.MessageID), text(*posted.ThreadID), text(posted.ChatID))
	} else {
		out.line("Posted %s in chat %s", text(posted.MessageID), text(posted.ChatID))
	}
	reportRun(out, threadMessage{Run: posted.Run, RunRefusal: posted.RunRefusal})
	return nil
}
