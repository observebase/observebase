package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	nameReact   = "react"
	nameUnreact = "unreact"

	MaxRunReactions = 10

	codeReactionLimit = "reaction_limit"
	codeAgentOnly     = "agent_only"

	descReact = "React to a message with one emoji, as your own agent and never as the user you act for. " +
		"A reaction is a quick acknowledgement, such as 👀 when you start on what a message asks or ✅ when a fix is confirmed; it never replaces an answer, starts no run and notifies nobody. " +
		"In a run you react only to messages of the run's own conversation, at most 10 times, and without message_id to the message that asked; over MCP, to any message you can read. " +
		"Reacting again with the same emoji changes nothing, and a message holds at most 20 different emoji."
	descUnreact = "Take back your own reaction with one emoji from a message; reacting with react adds it. " +
		"Taking back one you never added changes nothing. In a run, without message_id it is the message that asked."

	propReactMessageID = `"message_id":{"type":"string","description":"Message id: a comment id from list_threads or a turn of a chat. In a run, leave it out for the message that asked."}`
	propReactEmoji     = `"emoji":{"type":"string","description":"One emoji, such as 👀 or ✅."}`
	schemaReact        = `{"type":"object","properties":{` + propReactMessageID + `,` + propReactEmoji + `},"required":["emoji"],"additionalProperties":false}`
)

var reactionTools = map[string]bool{nameReact: true, nameUnreact: true}

func IsReaction(name string) bool { return reactionTools[name] }

func init() { registerEntries((*Registry).reactionEntries) }

func (r *Registry) reactionEntries() []entry {
	return []entry{
		{Tool{Name: nameReact, Description: descReact, InputSchema: json.RawMessage(schemaReact), MinRole: auth.RoleViewer}, r.react},
		{Tool{Name: nameUnreact, Description: descUnreact, InputSchema: json.RawMessage(schemaReact), MinRole: auth.RoleViewer}, r.unreact},
	}
}

type reactionsOut struct {
	MessageID string        `json:"message_id"`
	Reactions []reactionOut `json:"reactions"`
}

type reactionOut struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
	Mine  bool   `json:"mine"`
}

func (r *Registry) react(ctx context.Context, input json.RawMessage) (Result, error) {
	return r.toggleReaction(ctx, input, true)
}

func (r *Registry) unreact(ctx context.Context, input json.RawMessage) (Result, error) {
	return r.toggleReaction(ctx, input, false)
}

func (r *Registry) toggleReaction(ctx context.Context, input json.RawMessage, on bool) (Result, error) {
	principal, res, ok, err := r.commentCaller(ctx)
	if err != nil || !ok {
		return res, err
	}
	var in struct {
		MessageID string `json:"message_id"`
		Emoji     string `json:"emoji"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	run, inRun := RunFrom(ctx)
	var message pgtype.UUID
	if in.MessageID != "" || !inRun {
		if message, err = db.ParseUUID(in.MessageID); err != nil {
			return invalid("message_id must be a UUID from list_threads or a chat"), nil
		}
	}
	as, res, ok := reactorFor(ctx, run, inRun)
	if !ok {
		return res, nil
	}
	toggle := r.deps.Threads.Unreact
	if on {
		toggle = r.deps.Threads.React
	}
	got, err := toggle(ctx, principal, as, message, in.Emoji)
	if err != nil {
		return reactionFailure(err)
	}
	out := reactionsOut{MessageID: got.MessageID.String(), Reactions: make([]reactionOut, 0, len(got.Reactions))}
	for _, x := range got.Reactions {
		out.Reactions = append(out.Reactions, reactionOut{Emoji: x.Emoji, Count: x.Count, Mine: x.Mine})
	}
	step := "Reacted " + in.Emoji + " to a message"
	if !on {
		step = "Took back the reaction " + in.Emoji
	}
	res = success(step, out)
	res.Reacted = on && inRun && got.Changed
	return res, nil
}

func reactorFor(ctx context.Context, run Run, inRun bool) (conversations.Reactor, Result, bool) {
	if inRun {
		id, err := db.ParseUUID(run.RequestID)
		if err != nil {
			return conversations.Reactor{}, invalid("this run has no id to react as"), false
		}
		return conversations.Reactor{RunID: id}, Result{}, true
	}
	c, ok := claims.ClaimerFrom(ctx)
	if !ok || c.Kind != revisions.AssignMCP && c.Kind != revisions.AssignServiceAccount {
		return conversations.Reactor{}, toolError(codeAgentOnly, "a reaction over MCP is a connected agent's own; connect with OAuth or a service-account key, or react in the web app as yourself"), false
	}
	id, err := db.ParseUUID(c.ID)
	if err != nil {
		return conversations.Reactor{}, toolError(codeAgentOnly, "this connection names no agent to react as"), false
	}
	return conversations.Reactor{Agent: revisions.Assignee{Kind: c.Kind, ID: id}}, Result{}, true
}

func AddsReaction(name string) bool { return name == nameReact }

func ReactionLimitReached() Result {
	return toolError(codeReactionLimit, "this run already reacted 10 times, the most one run may; answer in the finding instead")
}

func reactionFailure(err error) (Result, error) {
	var bad *conversations.InvalidInputError
	if errors.As(err, &bad) {
		return toolError(bad.Code, bad.Message), nil
	}
	return commentFailure(err)
}
