package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
)

const (
	defaultChatLimit = 20
	maxTurnsRead     = 200
)

type chatTurnJSON struct {
	ID                   string         `json:"id"`
	State                State          `json:"state"`
	Prompt               string         `json:"prompt"`
	Investigation        bool           `json:"investigation"`
	SubjectObservationID *string        `json:"subject_observation_id"`
	Anchor               *anchor.Anchor `json:"anchor"`
	BlockID              *string        `json:"block_id"`
}

type chatSubjectJSON struct {
	Kind string  `json:"kind"`
	ID   *string `json:"id"`
}

type chatJSON struct {
	ID             string            `json:"id"`
	Title          string            `json:"title"`
	Visibility     string            `json:"visibility"`
	Subject        chatSubjectJSON   `json:"subject"`
	SubjectTitle   *string           `json:"subject_title"`
	DashboardID    *string           `json:"dashboard_id"`
	DashboardTitle *string           `json:"dashboard_title"`
	ObservationID  *string           `json:"observation_id"`
	PinnedAt       *string           `json:"pinned_at"`
	CreatedAt      string            `json:"created_at"`
	LastTurnAt     string            `json:"last_turn_at"`
	Turns          int               `json:"turns"`
	LastTurn       *chatTurnJSON     `json:"last_turn"`
	Owner          chatOwnerJSON     `json:"owner"`
	ReadOnly       bool              `json:"read_only"`
	Archived       bool              `json:"archived"`
	Scope          *scopeJSON        `json:"scope"`
	QueuedTurn     *queuedTurnJSON   `json:"queued_turn"`
	Threads        chatThreadsJSON   `json:"threads"`
	Participants   []participantJSON `json:"participants"`

	ContextDropped int `json:"context_dropped,omitempty"`
}

type chatThreadsJSON struct {
	Total    int `json:"total"`
	Running  int `json:"running"`
	Open     int `json:"open"`
	Resolved int `json:"resolved"`
}

type participantJSON struct {
	Kind      string  `json:"kind"`
	ID        *string `json:"id"`
	Name      string  `json:"name"`
	AgentKind *string `json:"agent_kind"`
	Client    *string `json:"client"`
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func newParticipantsJSON(in []ChatParticipant) []participantJSON {
	out := make([]participantJSON, len(in))
	for i, p := range in {
		out[i] = participantJSON{Kind: p.Kind, ID: optionalUUID(p.ID), Name: p.Name, AgentKind: nonEmpty(p.AgentKind), Client: nonEmpty(p.Client)}
	}
	return out
}

type chatStateJSON struct {
	ID         string  `json:"id"`
	PinnedAt   *string `json:"pinned_at"`
	ArchivedAt *string `json:"archived_at"`
	ReadAt     *string `json:"read_at"`
	Muted      bool    `json:"muted"`
}

type chatStateRequest struct {
	Pinned   *bool `json:"pinned"`
	Archived *bool `json:"archived"`
	Read     *bool `json:"read"`
	Muted    *bool `json:"muted"`
}

type queuedTurnJSON struct {
	ThreadID  *string         `json:"thread_id"`
	Prompt    string          `json:"prompt"`
	Kind      string          `json:"kind"`
	State     QueuedTurnState `json:"state"`
	Context   []contextJSON   `json:"context"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
}

func newQueuedTurnJSON(q *QueuedTurn) *queuedTurnJSON {
	return &queuedTurnJSON{ThreadID: optionalUUID(q.ThreadID), Prompt: q.Prompt, Kind: q.Kind, State: q.State, Context: newContextJSON(q.Context), CreatedAt: httpapi.FormatTime(q.CreatedAt), UpdatedAt: httpapi.FormatTime(q.UpdatedAt)}
}

func (q *QueuedTurn) JSON() any {
	return newQueuedTurnJSON(q)
}

type chatOwnerJSON struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type chatListJSON struct {
	Chats []chatJSON `json:"chats"`
	httpapi.Page
}

type chatDetailJSON struct {
	Chat  chatJSON           `json:"chat"`
	Turns []agentRequestJSON `json:"turns"`
}

func newChatJSON(c Chat) chatJSON {
	out := chatJSON{
		ID:             c.ID.String(),
		Title:          c.Title,
		Visibility:     c.Visibility,
		Subject:        chatSubjectJSON{Kind: c.Subject.Kind, ID: optionalUUID(c.Subject.ID)},
		SubjectTitle:   c.SubjectTitle,
		DashboardID:    optionalUUID(c.DashboardID),
		DashboardTitle: c.DashboardTitle,
		ObservationID:  optionalUUID(c.ObservationID),
		PinnedAt:       httpapi.FormatOptionalTime(c.PinnedAt),
		CreatedAt:      httpapi.FormatTime(c.CreatedAt),
		LastTurnAt:     httpapi.FormatTime(c.LastTurnAt),
		Turns:          c.Turns,
		Owner:          chatOwnerJSON{Kind: c.Owner.Kind, Name: c.Owner.Name},
		ReadOnly:       c.ReadOnly,
		Archived:       c.Archived,
		Scope:          chatScopeJSON(c.Scope),
		Threads:        chatThreadsJSON(c.Threads),
		Participants:   newParticipantsJSON(c.Participants),
	}
	if c.QueuedTurn != nil {
		out.QueuedTurn = newQueuedTurnJSON(c.QueuedTurn)
	}
	if c.LastTurn != nil {
		out.LastTurn = &chatTurnJSON{ID: c.LastTurn.ID.String(), State: c.LastTurn.State, Prompt: c.LastTurn.Prompt, Investigation: c.LastTurn.Investigation, SubjectObservationID: optionalUUID(c.LastTurn.Subject), Anchor: c.LastTurn.Anchor, BlockID: c.LastTurn.BlockID}
	}
	return out
}

func (r *RunDesk) shownChat(ctx context.Context, caller auth.Principal, c Chat) (chatJSON, error) {
	out := newChatJSON(c)
	observations := r.newObservationChecks(caller)
	var err error
	if out.ObservationID, err = observations.shown(ctx, out.ObservationID, c.ObservationID); err != nil {
		return chatJSON{}, err
	}
	if out.LastTurn != nil {
		if out.LastTurn.SubjectObservationID, err = observations.shown(ctx, out.LastTurn.SubjectObservationID, c.LastTurn.Subject); err != nil {
			return chatJSON{}, err
		}
	}
	return out, nil
}

func (r *RunDesk) Chats(ctx context.Context, caller auth.Principal, filter ChatFilter, page httpapi.PageRequest) (json.RawMessage, error) {
	listing, err := r.service.Chats(ctx, caller, filter, page)
	if err != nil {
		return nil, err
	}
	body := chatListJSON{Chats: make([]chatJSON, len(listing.Chats)), Page: httpapi.NewPage(listing.NextCursor, listing.Total)}
	for i, c := range listing.Chats {
		if body.Chats[i], err = r.shownChat(ctx, caller, c); err != nil {
			return nil, err
		}
	}
	return marshalChat(body)
}

func (r *RunDesk) Chat(ctx context.Context, caller auth.Principal, id pgtype.UUID) (json.RawMessage, error) {
	return r.chatWithTurns(ctx, caller, id, everyTurn)
}

func (r *RunDesk) chatWithTurns(ctx context.Context, caller auth.Principal, id pgtype.UUID, newest int) (json.RawMessage, error) {
	chat, turns, err := r.service.ChatWithTurns(ctx, caller, id, newest)
	if err != nil {
		return nil, err
	}
	shown, err := r.shownChat(ctx, caller, chat)
	if err != nil {
		return nil, err
	}
	rendered, err := r.renderAll(ctx, turns, caller, chat.ReadOnly)
	if err != nil {
		return nil, err
	}
	return marshalChat(chatDetailJSON{Chat: shown, Turns: rendered})
}

func (r *RunDesk) OpenChat(ctx context.Context, caller auth.Principal, in OpenChatInput) (chat json.RawMessage, created bool, err error) {
	opened, created, err := r.service.OpenChat(ctx, caller, in)
	if err != nil {
		return nil, false, err
	}
	shown, err := r.shownChat(ctx, caller, opened)
	if err != nil {
		return nil, false, err
	}
	chat, err = marshalChat(shown)
	return chat, created, err
}

func (r *RunDesk) SetChatState(ctx context.Context, caller auth.Principal, id pgtype.UUID, in ChatStateInput) (json.RawMessage, error) {
	state, err := r.service.SetChatState(ctx, caller, id, in)
	if err != nil {
		return nil, err
	}
	return marshalChat(chatStateJSON{
		ID: state.ID.String(), PinnedAt: httpapi.FormatOptionalTime(state.PinnedAt), ArchivedAt: httpapi.FormatOptionalTime(state.ArchivedAt), ReadAt: httpapi.FormatOptionalTime(state.ReadAt), Muted: state.Muted,
	})
}

func (r *RunDesk) SetChatScope(ctx context.Context, caller auth.Principal, id pgtype.UUID, in ScopeInput) (json.RawMessage, error) {
	if err := r.service.SetChatScope(ctx, caller, id, in); err != nil {
		return nil, err
	}
	chat, err := r.service.Chat(ctx, caller, id)
	if err != nil {
		return nil, err
	}
	shown, err := r.shownChat(ctx, caller, chat)
	if err != nil {
		return nil, err
	}
	return marshalChat(shown)
}

func (r *RunDesk) QueueTurn(ctx context.Context, caller auth.Principal, id pgtype.UUID, in QueueTurnInput) (json.RawMessage, error) {
	dropped, err := r.service.QueueTurn(ctx, caller, id, in)
	if err != nil {
		return nil, err
	}
	chat, err := r.service.Chat(ctx, caller, id)
	if err != nil {
		return nil, err
	}
	shown, err := r.shownChat(ctx, caller, chat)
	if err != nil {
		return nil, err
	}
	shown.ContextDropped = dropped
	if in.ThreadID != nil {
		if shown.QueuedTurn, err = r.threadQueuedTurn(ctx, id, *in.ThreadID); err != nil {
			return nil, err
		}
	}
	return marshalChat(shown)
}

func (r *RunDesk) threadQueuedTurn(ctx context.Context, chat pgtype.UUID, thread string) (*queuedTurnJSON, error) {
	id, err := db.ParseUUID(thread)
	if err != nil {
		return nil, fmt.Errorf("thread id: %w", err)
	}
	queued, err := r.service.queuedTurnIn(ctx, chat, id)
	if err != nil || queued == nil {
		return nil, err
	}
	return newQueuedTurnJSON(queued), nil
}

func (r *RunDesk) RemoveQueuedTurn(ctx context.Context, caller auth.Principal, id pgtype.UUID, threadID *string) error {
	return r.service.RemoveQueuedTurn(ctx, caller, id, threadID)
}

func (r *RunDesk) ArchiveChat(ctx context.Context, caller auth.Principal, id pgtype.UUID) error {
	return r.service.ArchiveChat(ctx, caller, id)
}

func ParseChatSubject(raw string) (ChatSubject, error) {
	kind, id, hasID := strings.Cut(raw, ":")
	subject := ChatSubject{Kind: kind}
	switch kind {
	case ChatSubjectHome:
		if hasID {
			return ChatSubject{}, errors.New("subject home takes no id")
		}
		return subject, nil
	case ChatSubjectDashboard, ChatSubjectObservation, ChatSubjectProposal, ChatSubjectAgent:
	default:
		return ChatSubject{}, errors.New("subject must be home or kind:id with kind dashboard, observation, proposal or agent")
	}
	if !hasID {
		return subject, nil
	}
	parsed, err := db.ParseUUID(id)
	if err != nil {
		return ChatSubject{}, errors.New("subject id must be a UUID")
	}
	subject.ID = parsed
	return subject, nil
}

func marshalChat(body any) (json.RawMessage, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode chat: %w", err)
	}
	return raw, nil
}

func (h *ObservebaseHandler) listChats(c *gin.Context) {
	page, ok := httpapi.PageParams(c, defaultChatLimit)
	if !ok {
		return
	}
	filter, ok := chatFilter(c)
	if !ok {
		return
	}
	raw, err := h.runs.Chats(c.Request.Context(), httpapi.Caller(c), filter, page)
	if err != nil {
		h.service.fail(c, "list chats", err, principalAttrs(c)...)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

func chatFilter(c *gin.Context) (ChatFilter, bool) {
	var filter ChatFilter
	if raw, present := c.GetQuery("scope"); present {
		switch ListScope(raw) {
		case ScopeMine, ScopeAll:
			filter.Everyone = ListScope(raw) == ScopeAll
		default:
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "scope must be mine or all")
			return filter, false
		}
	}
	if raw, present := c.GetQuery("q"); present {
		q, err := CheckQuery(raw)
		if err != nil {
			httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", err)
			return filter, false
		}
		filter.Query = q
	}
	if raw, present := c.GetQuery("pinned"); present {
		switch raw {
		case "true", "false":
			pinned := raw == "true"
			filter.Pinned = &pinned
		default:
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "pinned must be true or false")
			return filter, false
		}
	}
	for name, into := range map[string]*bool{"archived": &filter.Archived, "started_at_home": &filter.StartedAtHome} {
		raw, present := c.GetQuery(name)
		if !present {
			continue
		}
		if raw != "true" && raw != "false" {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", name+" must be true or false")
			return filter, false
		}
		*into = raw == "true"
	}
	if !chatSubjectFilter(c, &filter) {
		return filter, false
	}
	for name, into := range map[string]*pgtype.UUID{"dashboard_id": &filter.DashboardID, "observation_id": &filter.ObservationID, "custom_agent": &filter.CustomAgent} {
		raw, present := c.GetQuery(name)
		if !present {
			continue
		}
		id, err := db.ParseUUID(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", name+" must be a UUID")
			return filter, false
		}
		*into = id
	}
	return filter, true
}

func chatSubjectFilter(c *gin.Context, filter *ChatFilter) bool {
	if raw, present := c.GetQuery("subject"); present {
		subject, err := ParseChatSubject(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
			return false
		}
		filter.Subject = &subject
	}
	if raw, present := c.GetQuery("visibility"); present {
		if raw != ChatPrivate && raw != ChatShared {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "visibility must be private or shared")
			return false
		}
		filter.Visibility = raw
	}
	if raw, present := c.GetQuery("mine"); present {
		if raw != "true" && raw != "false" {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "mine must be true or false")
			return false
		}
		mine := raw == "true"
		filter.Mine = &mine
	}
	return true
}

type openChatRequest struct {
	Subject    *chatSubjectJSON `json:"subject"`
	Visibility string           `json:"visibility"`
}

func (h *ObservebaseHandler) openChat(c *gin.Context) {
	var req openChatRequest
	if !httpapi.DecodeBody(c, &req, maxRequestBytes) {
		return
	}
	if req.Subject == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "subject is required")
		return
	}
	in := OpenChatInput{Subject: ChatSubject{Kind: req.Subject.Kind}, Visibility: req.Visibility}
	if req.Subject.ID != nil {
		id, err := db.ParseUUID(*req.Subject.ID)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "subject id must be a UUID")
			return
		}
		in.Subject.ID = id
	}
	raw, created, err := h.runs.OpenChat(c.Request.Context(), httpapi.Caller(c), in)
	var invalid *StartError
	if errors.As(err, &invalid) {
		httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", invalid)
		return
	}
	if err != nil {
		h.service.fail(c, "open chat", err, principalAttrs(c)...)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.Data(status, "application/json; charset=utf-8", raw)
}

func (h *ObservebaseHandler) setChatState(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req chatStateRequest
	if !httpapi.DecodeBody(c, &req, maxRequestBytes) {
		return
	}
	raw, err := h.runs.SetChatState(c.Request.Context(), httpapi.Caller(c), id, ChatStateInput(req))
	var invalid *StartError
	if errors.As(err, &invalid) {
		httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", invalid)
		return
	}
	if err != nil {
		h.service.fail(c, "set chat state", err, slog.String("chat_id", id.String()))
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

func (h *ObservebaseHandler) getChat(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	newest := everyTurn
	if _, limited := c.GetQuery("limit"); limited {
		if newest, ok = httpapi.LimitParam(c, maxTurnsRead, maxTurnsRead); !ok {
			return
		}
	}
	raw, err := h.runs.chatWithTurns(c.Request.Context(), httpapi.Caller(c), id, newest)
	if err != nil {
		h.service.fail(c, "get chat", err, slog.String("chat_id", id.String()))
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

func (h *ObservebaseHandler) archiveChat(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.runs.ArchiveChat(c.Request.Context(), httpapi.Caller(c), id); err != nil {
		h.service.fail(c, "archive chat", err, slog.String("chat_id", id.String()))
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *ObservebaseHandler) queueChatTurn(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var in QueueTurnInput
	if !httpapi.DecodeBody(c, &in, maxRequestBytes) {
		return
	}
	raw, err := h.runs.QueueTurn(c.Request.Context(), httpapi.Caller(c), id, in)
	var invalid *StartError
	if errors.As(err, &invalid) {
		httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", invalid)
		return
	}
	if err != nil {
		h.service.fail(c, "queue chat turn", err, slog.String("chat_id", id.String()))
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

func (h *ObservebaseHandler) removeQueuedChatTurn(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var thread *string
	if raw, present := c.GetQuery("thread_id"); present {
		thread = &raw
	}
	err := h.runs.RemoveQueuedTurn(c.Request.Context(), httpapi.Caller(c), id, thread)
	var invalid *StartError
	if errors.As(err, &invalid) {
		httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", invalid)
		return
	}
	if err != nil {
		h.service.fail(c, "remove queued chat turn", err, slog.String("chat_id", id.String()))
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *ObservebaseHandler) setChatScope(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var in ScopeInput
	if !httpapi.DecodeBody(c, &in, maxRequestBytes) {
		return
	}
	raw, err := h.runs.SetChatScope(c.Request.Context(), httpapi.Caller(c), id, in)
	var invalid *StartError
	if errors.As(err, &invalid) {
		httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", invalid)
		return
	}
	if err != nil {
		h.service.fail(c, "set chat scope", err, slog.String("chat_id", id.String()))
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}
