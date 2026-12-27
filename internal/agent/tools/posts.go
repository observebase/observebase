package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db"
)

const (
	namePostMessage = "post_message"

	descPostMessage = "Post a message in a chat, at its top level or in one of its threads. In one of your private chats it is a new turn its responder answers: kind ask (the default) or investigate, and run says what started. In a dashboard's, observation's or proposal's shared chat everyone who can read it sees it, and an agent answers only when you mention it and to is agent, as in open_thread; without thread_id it starts a thread, with one it replies there. Name the chat with chat_id from list_chats, or the thread with thread_id, the id of its root message from read_chat or of any message of it. Mentions, to and client_id work as in open_thread. To ask a custom agent, post in your own chat with it, from open_chat: that agent answers there as you, and no other agent does. A custom agent's shared chat holds its runs and is read only; to answer an A2A agent that waits in one of them, post in your chat with it with that run's thread_id."

	schemaPostMessage = `{"type":"object","properties":{` +
		`"chat_id":{"type":"string","format":"uuid","description":"The chat to post in, from list_chats or read_chat; may be left out when thread_id is given."},` +
		`"thread_id":{"type":"string","format":"uuid","description":"The root message of the thread to post in, from read_chat, or any message of it; leave it out to post at the chat's top level."},` +
		`"body":{"type":"string","minLength":1,"maxLength":4000,"description":"The message, plain text. Mention users as @[Name](user:<uuid>)."},` +
		`"kind":{"type":"string","enum":["ask","investigate"],"description":"In a private chat, the run the message starts; default ask. Refused in a shared chat."},` +
		propCommentBlockID + `,` +
		`"reply_to_id":{"type":"string","format":"uuid","description":"In a shared chat's thread, a message of that thread the post answers."},` +
		propCommentTo + `,` + propCommentClientID + `},"required":["body"],"additionalProperties":false}`
)

func init() { registerEntries((*Registry).postEntries) }

func (r *Registry) postEntries() []entry {
	return []entry{
		{Tool{Name: namePostMessage, Description: descPostMessage, InputSchema: json.RawMessage(schemaPostMessage), MinRole: auth.RoleViewer}, r.postMessage},
	}
}

type postMessageInput struct {
	ChatID    string  `json:"chat_id"`
	ThreadID  string  `json:"thread_id"`
	Body      string  `json:"body"`
	Kind      *string `json:"kind"`
	BlockID   *string `json:"block_id"`
	ReplyToID *string `json:"reply_to_id"`
	To        string  `json:"to"`
	ClientID  *string `json:"client_id"`
}

func (r *Registry) postMessage(ctx context.Context, input json.RawMessage) (Result, error) {
	principal, res, ok, err := r.commentWriter(ctx)
	if err != nil || !ok {
		return res, err
	}
	var in postMessageInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	if r.deps.Asks == nil {
		return Result{}, errCommentsNotConfigured
	}
	post := conversations.PostInput{Body: in.Body, Kind: in.Kind, BlockID: in.BlockID, ReplyToID: in.ReplyToID}
	if in.ChatID == "" && in.ThreadID == "" {
		return invalid("chat_id or thread_id is required"), nil
	}
	if in.ChatID != "" {
		if post.ChatID, err = db.ParseUUID(in.ChatID); err != nil {
			return invalid("chat_id must be a UUID"), nil
		}
	}
	if in.ThreadID != "" {
		if post.ThreadID, err = db.ParseUUID(in.ThreadID); err != nil {
			return invalid("thread_id must be a UUID"), nil
		}
	}
	if post.To, post.ClientID, err = deliveryOf(in.To, in.ClientID); err != nil {
		return commentFailure(err)
	}
	posted, err := r.deps.Asks.Post(ctx, principal, post)
	var start *conversations.StartFailure
	switch {
	case errors.As(err, &start):
		r.recordRefusedStart(ctx, start.Err)
		return runFailure(ctx, start.Err)
	case err != nil:
		return commentFailure(err)
	}
	step := "Posted a message"
	if posted.Run != nil {
		step = "Posted a message and started run " + posted.Run.ID
	}
	return success(step, conversations.NewPostedJSON(posted)), nil
}
