package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	nameListChats    = "list_chats"
	nameGetChat      = "get_chat"
	nameOpenChat     = "open_chat"
	nameSetChatState = "set_chat_state"
	nameReadChat     = "read_chat"

	defaultListChats = 20
	maxListChats     = 50

	descListChats = "List your chats with the built-in agent, pinned ones first and then the one most recently asked in, 20 per page by default; scope all orders them by last turn only. A chat is the run of requests one user sent about one thing; a private one is read by its owner and Superusers, nobody else. scope all lists every user's chats, Superusers only. Your own private chats come with the shared chats you took part in, by writing in them, being mentioned in them or starting a run in them; visibility says which each is. A chat with a custom agent is listed once its owner has written in it. Keep chats about a dashboard_id or an observation_id, about a subject of home or kind:id (kind dashboard, observation, proposal or agent), private or shared ones, only yours or only others' with mine, those of a custom_agent, pinned or unpinned ones, or those whose title or any prompt contains q. Each has its id, title, visibility, subject, owner, read_only, dashboard_id, dashboard_title (null when you cannot see that dashboard), observation_id, pinned_at, created_at, last_turn_at, how many turns it has and its last turn. Read one with get_chat{chat_next_turn}. Page with next_cursor; total_count is how many match, whatever the page."
	descGetChat   = "Read one of your chats, or as a Superuser anyone's read only, with its turns, oldest first, each the run it started as get_run returns it without steps. Another user's private chat for anyone but a Superuser, an archived chat (unless it is your own with a custom agent) or an unknown id answers not_found. When the turns do not all fit, truncated is true and next_offset reads the rest."

	descReadChat = "Read one of your chats, or as a Superuser anyone's read only, as messages, newest first, 50 per page by default. A thread's replies are left out; each message's thread gives how many there are, when the last came, whether it was resolved and its digest. run is the run that wrote the message, else the latest run it started. A chat with a custom agent also lists the agent's own runs, marked automated; result_hidden means you cannot read that run. Page back with next_cursor; total_count counts every top-level message, on the first page only, and is null on later ones. Another user's private chat for anyone but a Superuser, an archived chat (unless it is your own with a custom agent) or an unknown id answers not_found."

	descOpenChat = "Open a private chat about a subject: home, a dashboard, an observation, a proposal or a custom agent, with the id of the dashboard, observation, proposal or custom agent. The built-in agent answers in it, and each call opens a new chat. You have one chat with each custom agent: a call returns that chat, or opens it, and the custom agent answers in it. An archived one stays archived until you write in it. Ask in it with post_message and this chat's id as chat_id. A subject you cannot see answers not_found. Returns the chat as get_chat does."

	descSetChatState = "Pin, archive, mark read or mute one of your chats for yourself; send at least one of pinned, archived, read and muted, each true or false, and a field left out stays as it is. Pinned keeps it at the top of list_chats, archived takes it out of your lists (for a private chat every request in it too, and archived false brings it back), read marks it read now or unread, and muted dims it in the web app without changing the inbox. You may change a private chat you own, and a shared chat you took part in. A Superuser who can read someone else's private chat gets chat_read_only, anyone else and an unknown id not_found. A service-account key may only pin or archive a private chat it owns; read, muted and a shared chat answer user_session_required. Returns the chat id with pinned_at, archived_at, read_at and muted as they are for you."

	schemaSetChatState = `{"type":"object","properties":{` +
		`"id":{"type":"string","format":"uuid","description":"The chat id, from list_chats."},` +
		`"pinned":{"type":"boolean","description":"true pins the chat, false unpins it."},` +
		`"archived":{"type":"boolean","description":"true archives the chat, false brings it back."},` +
		`"read":{"type":"boolean","description":"true marks the chat read now, false marks it unread."},` +
		`"muted":{"type":"boolean","description":"true mutes the chat, false unmutes it."}},"required":["id"],"additionalProperties":false}`

	schemaOpenChat = `{"type":"object","properties":{` +
		`"subject":{"type":"object","properties":{` +
		`"kind":{"type":"string","enum":["home","dashboard","observation","proposal","agent"],"description":"What the chat is about; home is about no object."},` +
		`"id":{"type":"string","format":"uuid","description":"The dashboard, observation, proposal or custom agent; not for home."}},"required":["kind"],"additionalProperties":false},` +
		`"visibility":{"type":"string","enum":["private"],"description":"private, the default: a dashboard's, observation's or proposal's shared chat already exists."}},"required":["subject"],"additionalProperties":false}`

	schemaListChats = `{"type":"object","properties":{` +
		`"scope":{"type":"string","enum":["mine","all"],"description":"mine, the default, or all for every user's chats, which needs a Superuser."},` +
		`"dashboard_id":{"type":"string","format":"uuid","description":"Only chats about this dashboard, from list_dashboards."},` +
		`"observation_id":{"type":"string","format":"uuid","description":"Only chats about this observation."},` +
		`"subject":{"type":"string","description":"Only chats about home, or about kind:id such as dashboard:<uuid>, with kind dashboard, observation, proposal or agent; the id may be left out to keep every chat of that kind."},` +
		`"visibility":{"type":"string","enum":["private","shared"],"description":"Only private chats or only shared ones."},` +
		`"mine":{"type":"boolean","description":"true keeps only chats you own or took part in, false only the others', which needs scope all."},` +
		`"custom_agent":{"type":"string","format":"uuid","description":"Only chats about this custom agent or answered by it, from list_custom_agents."},` +
		`"pinned":{"type":"boolean","description":"true keeps only pinned chats, false only unpinned ones."},` +
		`"q":{"type":"string","minLength":1,"maxLength":200,"description":"Only chats whose title or any prompt contains this text, ignoring case."},` +
		`"limit":{"type":"integer","minimum":1,"maximum":50,"description":"Chats per page. Default 20."},` +
		`"cursor":{"type":"string","description":"next_cursor from the previous page."}},"additionalProperties":false}`
	schemaGetChat = `{"type":"object","properties":{` +
		`"id":{"type":"string","format":"uuid","description":"The chat id, from list_chats or the chat_id of a run."},` +
		`"offset":{"type":"integer","minimum":0,"description":"How many turns to skip, the next_offset of the previous call. Default 0."}},"required":["id"],"additionalProperties":false}`
	schemaReadChat = `{"type":"object","properties":{` +
		`"id":{"type":"string","format":"uuid","description":"The chat id, from list_chats or the chat_id of a run."},` +
		`"limit":{"type":"integer","minimum":1,"maximum":200,"description":"Messages per page. Default 50."},` +
		`"cursor":{"type":"string","description":"next_cursor from the previous page."}},"required":["id"],"additionalProperties":false}`
)

func init() { registerEntries((*Registry).chatEntries) }

func (r *Registry) chatEntries() []entry {
	return []entry{
		{Tool{Name: nameListChats, Description: descListChats, InputSchema: json.RawMessage(schemaListChats), ReadOnly: true, MinRole: auth.RoleViewer}, r.listChats},
		{Tool{Name: nameGetChat, Description: descGetChat, InputSchema: json.RawMessage(schemaGetChat), ReadOnly: true, MinRole: auth.RoleViewer}, r.getChat},
		{Tool{Name: nameOpenChat, Description: descOpenChat, InputSchema: json.RawMessage(schemaOpenChat), MinRole: auth.RoleViewer}, r.openChat},
		{Tool{Name: nameSetChatState, Description: descSetChatState, InputSchema: json.RawMessage(schemaSetChatState), MinRole: auth.RoleViewer}, r.setChatState},
		{Tool{Name: nameReadChat, Description: descReadChat, InputSchema: json.RawMessage(schemaReadChat), ReadOnly: true, MinRole: auth.RoleViewer}, r.readChat},
	}
}

type listChatsInput struct {
	Scope         string  `json:"scope"`
	DashboardID   string  `json:"dashboard_id"`
	ObservationID string  `json:"observation_id"`
	Subject       string  `json:"subject"`
	Visibility    string  `json:"visibility"`
	Mine          *bool   `json:"mine"`
	CustomAgent   string  `json:"custom_agent"`
	Pinned        *bool   `json:"pinned"`
	Q             *string `json:"q"`
	Limit         *int    `json:"limit"`
	Cursor        string  `json:"cursor"`
}

func (in listChatsInput) parse() (revisions.ChatFilter, int, Result, bool) {
	filter := revisions.ChatFilter{Pinned: in.Pinned, Mine: in.Mine, Everyone: revisions.ListScope(in.Scope) == revisions.ScopeAll}
	switch revisions.ListScope(in.Scope) {
	case "", revisions.ScopeMine, revisions.ScopeAll:
	default:
		return filter, 0, invalid("scope must be mine or all"), false
	}
	if in.Q != nil {
		q, err := revisions.CheckQuery(*in.Q)
		if err != nil {
			return filter, 0, invalid("%s", err.Error()), false
		}
		filter.Query = q
	}
	if in.DashboardID != "" {
		id, res, ok := parseDashboardID(in.DashboardID)
		if !ok {
			return filter, 0, res, false
		}
		filter.DashboardID = id
	}
	if in.ObservationID != "" {
		id, err := db.ParseUUID(in.ObservationID)
		if err != nil {
			return filter, 0, invalid("observation_id must be a UUID"), false
		}
		filter.ObservationID = id
	}
	if in.Subject != "" {
		subject, err := revisions.ParseChatSubject(in.Subject)
		if err != nil {
			return filter, 0, invalid("%s", err.Error()), false
		}
		filter.Subject = &subject
	}
	switch in.Visibility {
	case "", revisions.ChatPrivate, revisions.ChatShared:
		filter.Visibility = in.Visibility
	default:
		return filter, 0, invalid("visibility must be private or shared"), false
	}
	if in.CustomAgent != "" {
		id, err := db.ParseUUID(in.CustomAgent)
		if err != nil {
			return filter, 0, invalid("custom_agent must be a UUID"), false
		}
		filter.CustomAgent = id
	}
	limit, res, ok := boundedInt(in.Limit, defaultListChats, 1, maxListChats, "limit")
	if !ok {
		return filter, 0, res, false
	}
	res, ok = checkLength("cursor", in.Cursor, maxNameBytes)
	return filter, limit, res, ok
}

type chatListOut struct {
	Chats      []json.RawMessage `json:"chats"`
	NextCursor *string           `json:"next_cursor"`
	TotalCount int               `json:"total_count"`
}

func (r *Registry) listChats(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Runs == nil {
		return Result{}, errRunsNotConfigured
	}
	var in listChatsInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	filter, limit, res, ok := in.parse()
	if !ok {
		return res, nil
	}
	if res, refused := guardPrivateRead(ctx, ""); refused {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	for {
		raw, err := r.deps.Runs.Chats(ctx, principal, filter, httpapi.PageRequest{Limit: limit, Cursor: in.Cursor})
		if errors.Is(err, revisions.ErrInvalidCursor) {
			return invalid("cursor is not valid"), nil
		}
		if err != nil {
			return runFailure(ctx, err)
		}
		var out chatListOut
		if err := json.Unmarshal(raw, &out); err != nil {
			return Result{}, fmt.Errorf("decode chats: %w", err)
		}
		if out.Chats == nil {
			out.Chats = []json.RawMessage{}
		}
		kept, cut := fit(out.Chats, listBudget-jsonSize(chatListOut{Chats: []json.RawMessage{}, NextCursor: out.NextCursor, TotalCount: out.TotalCount}))
		if !cut || len(out.Chats) == 1 {
			return success("Listed "+plural(len(out.Chats), "chat", "chats"), out), nil
		}
		limit = max(len(kept), 1)
	}
}

type getChatInput struct {
	ID     string `json:"id"`
	Offset *int   `json:"offset"`
}

type chatOut struct {
	Chat  json.RawMessage   `json:"chat"`
	Turns []json.RawMessage `json:"turns"`
	truncation
}

func (r *Registry) getChat(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Runs == nil {
		return Result{}, errRunsNotConfigured
	}
	var in getChatInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, err := db.ParseUUID(in.ID)
	if err != nil {
		return invalid("id must be a UUID"), nil
	}
	offset := 0
	if in.Offset != nil {
		if *in.Offset < 0 {
			return invalid("offset must be 0 or more"), nil
		}
		offset = *in.Offset
	}
	if res, refused := guardPrivateRead(ctx, ""); refused {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	raw, err := r.deps.Runs.Chat(ctx, principal, id)
	if err != nil {
		r.recordRefusedRead(ctx, actionChatView, "chat", id.String(), err)
		return runFailure(ctx, err)
	}
	var out chatOut
	if err := json.Unmarshal(raw, &out); err != nil {
		return Result{}, fmt.Errorf("decode chat: %w", err)
	}
	if out.Turns == nil {
		out.Turns = []json.RawMessage{}
	}
	rest := out.Turns[min(offset, len(out.Turns)):]
	kept, _ := fit(rest, listBudget-len(out.Chat))
	if len(kept) == 0 && len(rest) > 0 {
		kept = rest[:1]
	}
	out.Turns = kept
	if len(kept) < len(rest) {
		next := offset + len(kept)
		out.truncation = truncation{Truncated: true, TruncatedBy: truncatedByBytes, NextOffset: &next}
	}
	return success("Read chat "+in.ID, out), nil
}

type readChatInput struct {
	ID     string `json:"id"`
	Limit  *int   `json:"limit"`
	Cursor string `json:"cursor"`
}

type chatMessagesOut struct {
	ChatID     string            `json:"chat_id"`
	ReadOnly   bool              `json:"read_only"`
	Messages   []json.RawMessage `json:"messages"`
	NextCursor *string           `json:"next_cursor"`
	TotalCount *int              `json:"total_count"`
}

func (r *Registry) readChat(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Threads == nil {
		return Result{}, errCommentsNotConfigured
	}
	var in readChatInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, err := db.ParseUUID(in.ID)
	if err != nil {
		return invalid("id must be a UUID"), nil
	}
	limit, res, ok := boundedInt(in.Limit, conversations.DefaultChatMessages, 1, conversations.MaxChatMessages, "limit")
	if !ok {
		return res, nil
	}
	if res, ok := checkLength("cursor", in.Cursor, maxNameBytes); !ok {
		return res, nil
	}
	if res, refused := guardPrivateRead(ctx, ""); refused {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	for {
		page, err := r.deps.Threads.ChatMessages(ctx, principal, id, limit, in.Cursor)
		switch {
		case errors.Is(err, conversations.ErrInvalidCursor):
			return invalid("cursor is not valid"), nil
		case err != nil:
			r.recordRefusedRead(ctx, actionChatView, "chat", id.String(), err)
			return runFailure(ctx, err)
		}
		raw, err := json.Marshal(conversations.NewChatMessagesJSON(page))
		if err != nil {
			return Result{}, fmt.Errorf("encode chat messages: %w", err)
		}
		var out chatMessagesOut
		if err := json.Unmarshal(raw, &out); err != nil {
			return Result{}, fmt.Errorf("decode chat messages: %w", err)
		}
		kept, cut := fit(out.Messages, listBudget-jsonSize(chatMessagesOut{ChatID: out.ChatID, Messages: []json.RawMessage{}, NextCursor: out.NextCursor, TotalCount: out.TotalCount}))
		if !cut || len(out.Messages) <= 1 {
			return success("Read "+plural(len(out.Messages), "message", "messages")+" of chat "+in.ID, out), nil
		}
		limit = max(len(kept), 1)
	}
}

type openChatSubject struct {
	Kind string  `json:"kind"`
	ID   *string `json:"id"`
}

type openChatInput struct {
	Subject    *openChatSubject `json:"subject"`
	Visibility string           `json:"visibility"`
}

func (in openChatInput) parse() (revisions.OpenChatInput, Result, bool) {
	if in.Subject == nil {
		return revisions.OpenChatInput{}, invalid("subject is required"), false
	}
	out := revisions.OpenChatInput{Subject: revisions.ChatSubject{Kind: in.Subject.Kind}, Visibility: in.Visibility}
	if in.Subject.ID != nil {
		id, err := db.ParseUUID(*in.Subject.ID)
		if err != nil {
			return out, invalid("subject id must be a UUID"), false
		}
		out.Subject.ID = id
	}
	return out, Result{}, true
}

func (r *Registry) openChat(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Runs == nil {
		return Result{}, errRunsNotConfigured
	}
	var in openChatInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	opening, res, ok := in.parse()
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	raw, created, err := r.deps.Runs.OpenChat(ctx, principal, opening)
	if err != nil {
		return runFailure(ctx, err)
	}
	if !created {
		return success("Returned your chat with the agent", raw), nil
	}
	return success("Opened a chat", raw), nil
}

type setChatStateInput struct {
	ID       string `json:"id"`
	Pinned   *bool  `json:"pinned"`
	Archived *bool  `json:"archived"`
	Read     *bool  `json:"read"`
	Muted    *bool  `json:"muted"`
}

func (in setChatStateInput) parse() (pgtype.UUID, revisions.ChatStateInput, Result, bool) {
	state := revisions.ChatStateInput{Pinned: in.Pinned, Archived: in.Archived, Read: in.Read, Muted: in.Muted}
	id, err := db.ParseUUID(in.ID)
	if err != nil {
		return pgtype.UUID{}, state, invalid("id must be a UUID"), false
	}
	if in.Pinned == nil && in.Archived == nil && in.Read == nil && in.Muted == nil {
		return pgtype.UUID{}, state, invalid("send pinned, archived, read or muted"), false
	}
	return id, state, Result{}, true
}

func (r *Registry) setChatState(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Runs == nil {
		return Result{}, errRunsNotConfigured
	}
	var in setChatStateInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, state, res, ok := in.parse()
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	raw, err := r.deps.Runs.SetChatState(ctx, principal, id, state)
	if err != nil {
		return runFailure(ctx, err)
	}
	return success("Set the state of chat "+in.ID, raw), nil
}
