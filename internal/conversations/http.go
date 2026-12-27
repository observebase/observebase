package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	maxCommentRequestBytes = 64 << 10
	defaultCommentLimit    = 100
	maxCommentLimit        = 500
)

type Threads struct {
	service *Service
	asks    *Asks
}

func NewThreads(service *Service, asks *Asks) *Threads {
	return &Threads{service: service, asks: asks}
}

type commentRevisionJSON struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type targetJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type threadJSON struct {
	ID                string               `json:"id"`
	Target            targetJSON           `json:"target"`
	DashboardID       *string              `json:"dashboard_id"`
	Version           *int                 `json:"version"`
	PanelID           *string              `json:"panel_id"`
	PanelPresent      bool                 `json:"panel_present"`
	Status            string               `json:"status"`
	AllowedActions    []string             `json:"allowed_actions"`
	Unread            bool                 `json:"unread"`
	CreatedAt         string               `json:"created_at"`
	UpdatedAt         string               `json:"updated_at"`
	ResolvedAt        *string              `json:"resolved_at"`
	ResolvedActor     *actor.JSON          `json:"resolved_actor"`
	ResolvedByVersion *int                 `json:"resolved_by_version"`
	Revision          *commentRevisionJSON `json:"revision"`
	Anchor            *anchor.Anchor       `json:"anchor"`
	BlockID           *string              `json:"block_id"`
	Agent             *threadAgentJSON     `json:"agent"`
	AgentOff          bool                 `json:"agent_off"`
}

type threadAgentJSON struct {
	Kind   string  `json:"kind"`
	ID     *string `json:"id"`
	State  string  `json:"state"`
	Asking bool    `json:"asking"`
}

type messageJSON struct {
	ID         string                  `json:"id"`
	ThreadID   string                  `json:"thread_id"`
	IsRoot     bool                    `json:"is_root"`
	Body       string                  `json:"body"`
	Actor      actor.JSON              `json:"actor"`
	CreatedAt  string                  `json:"created_at"`
	UpdatedAt  string                  `json:"updated_at"`
	EditedAt   *string                 `json:"edited_at"`
	Mentions   []mentionJSON           `json:"mentions"`
	CanEdit    bool                    `json:"can_edit"`
	CanDelete  bool                    `json:"can_delete"`
	BlockID    *string                 `json:"block_id"`
	ReplyTo    *replyToJSON            `json:"reply_to"`
	Run        *startedRunJSON         `json:"run"`
	RunRefusal *runRefusalJSON         `json:"run_refusal"`
	Answer     *answerJSON             `json:"answer"`
	Reactions  []reactionJSON          `json:"reactions"`
	Question   *revisions.QuestionView `json:"question"`
}

type reactionJSON struct {
	Emoji  string              `json:"emoji"`
	Count  int                 `json:"count"`
	Mine   bool                `json:"mine"`
	Actors []reactionActorJSON `json:"actors"`
}

type reactionActorJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

func newReactionsJSON(list []Reaction) []reactionJSON {
	out := make([]reactionJSON, 0, len(list))
	for _, r := range list {
		actors := make([]reactionActorJSON, 0, len(r.Actors))
		for _, a := range r.Actors {
			actors = append(actors, reactionActorJSON(a))
		}
		out = append(out, reactionJSON{Emoji: r.Emoji, Count: r.Count, Mine: r.Mine, Actors: actors})
	}
	return out
}

type answerJSON struct {
	Finding json.RawMessage `json:"finding"`
	CanSave bool            `json:"can_save"`
	Run     *answerRunJSON  `json:"run"`
}

type answerRunJSON struct {
	Calls        int              `json:"calls"`
	AssignedKind string           `json:"assigned_kind"`
	Tools        []answerToolJSON `json:"tools"`
}

type answerToolJSON struct {
	Name   string  `json:"name"`
	Source *string `json:"source"`
}

func newAnswerRunJSON(s *revisions.RunSummary) *answerRunJSON {
	if s == nil {
		return nil
	}
	out := &answerRunJSON{Calls: s.Calls, AssignedKind: string(s.AssignedKind), Tools: make([]answerToolJSON, len(s.Tools))}
	for i, t := range s.Tools {
		out.Tools[i] = answerToolJSON{Name: t.Name, Source: httpapi.OptionalString(t.Source)}
	}
	return out
}

type replyToJSON struct {
	ID      string     `json:"id"`
	Actor   actor.JSON `json:"actor"`
	Excerpt string     `json:"excerpt"`
}

type startedRunJSON struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	AssignedKind string `json:"assigned_kind"`
}

type runRefusalJSON struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type threadPageJSON struct {
	Threads    []threadJSON  `json:"threads"`
	Messages   []messageJSON `json:"messages"`
	NextCursor *string       `json:"next_cursor"`
	CanComment bool          `json:"can_comment"`
}

type threadEnvelopeJSON struct {
	Thread threadJSON `json:"thread"`
}

type threadMessageEnvelopeJSON struct {
	Thread  threadJSON  `json:"thread"`
	Message messageJSON `json:"message"`
}

type sentEnvelopeJSON struct {
	Thread   threadJSON  `json:"thread"`
	Message  messageJSON `json:"message"`
	To       string      `json:"to"`
	Replayed bool        `json:"replayed"`

	ContextDropped int `json:"context_dropped,omitempty"`
}

type openThreadRequest struct {
	Target   string         `json:"target"`
	Version  *int           `json:"version"`
	PanelID  *string        `json:"panel_id"`
	BlockID  *string        `json:"block_id"`
	Anchor   *anchor.Anchor `json:"anchor"`
	Body     string         `json:"body"`
	To       string         `json:"to"`
	ClientID *string        `json:"client_id"`
	TimeZone *string        `json:"time_zone"`
	Model    *string        `json:"model"`
	Effort   *string        `json:"effort"`

	Context []revisions.ContextRef `json:"context"`
}

type messageBodyRequest struct {
	Body string `json:"body"`
}

type replyRequest struct {
	Body      string  `json:"body"`
	BlockID   *string `json:"block_id"`
	ReplyToID *string `json:"reply_to_id"`
	To        string  `json:"to"`
	ClientID  *string `json:"client_id"`
	TimeZone  *string `json:"time_zone"`
	Model     *string `json:"model"`
	Effort    *string `json:"effort"`

	Context []revisions.ContextRef `json:"context"`
}

func ParseClientID(raw *string) (pgtype.UUID, error) {
	if raw == nil {
		return pgtype.UUID{}, nil
	}
	id, err := db.ParseUUID(*raw)
	if err != nil {
		return pgtype.UUID{}, &InvalidInputError{Code: CodeInvalidClientID, Message: "client_id must be a UUID"}
	}
	return id, nil
}

type applyRequest struct {
	FindingID string `json:"finding_id"`
}

type resolveThreadRequest struct {
	Version *int `json:"version"`
}

func (th *Threads) Register(api auth.Routes) {
	api.GET("/threads", auth.RoleViewer, auth.Read, th.list)
	api.GET("/threads/mentionable", auth.RoleViewer, auth.Read, th.mentionable)
	api.POST("/threads", auth.RoleViewer, auth.Write, th.open)
	api.GET("/threads/:id/messages", auth.RoleViewer, auth.Read, th.threadMessages)
	api.POST("/threads/:id/messages", auth.RoleViewer, auth.Write, th.reply)
	api.POST("/threads/:id/resolve", auth.RoleViewer, auth.Write, th.resolve)
	api.POST("/threads/:id/reopen", auth.RoleViewer, auth.Write, th.reopen)
	api.POST("/threads/:id/read", auth.RoleViewer, auth.Write, auth.RequireUser, th.markRead)
	api.POST("/threads/:id/apply", auth.RoleViewer, auth.Write, th.apply)
	api.PATCH("/messages/:id", auth.RoleViewer, auth.Write, th.edit)
	api.DELETE("/messages/:id", auth.RoleViewer, auth.Write, th.deleteMessage)
	api.PUT("/messages/:id/reactions/:emoji", auth.RoleViewer, auth.Write, th.react)
	api.DELETE("/messages/:id/reactions/:emoji", auth.RoleViewer, auth.Write, th.unreact)
	api.GET("/chats/:id/messages", auth.RoleViewer, auth.Read, th.chatMessages)
	api.GET("/chats/:id/responder", auth.RoleViewer, auth.Read, th.chatResponder)
	api.PUT("/chats/:id/responder", auth.RoleViewer, auth.Write, th.setChatResponder)
	api.POST("/chats/:id/messages", auth.RoleViewer, auth.Write, th.postMessage)
}

func (th *Threads) listTarget(c *gin.Context) (Target, bool) {
	raw, byChat := c.GetQuery("chat_id")
	if _, byTarget := c.GetQuery("target"); byTarget && byChat {
		th.fail(c, "list threads", invalidTarget("give target or chat_id, not both"))
		return Target{}, false
	}
	if !byChat {
		target, err := ParseTarget(c.Query("target"))
		if err != nil {
			th.fail(c, "list threads", err)
		}
		return target, err == nil
	}
	chatID, err := db.ParseUUID(raw)
	if err != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "chat_id must be a UUID")
		return Target{}, false
	}
	target, err := th.service.ChatTarget(c.Request.Context(), httpapi.Caller(c), chatID)
	if err != nil {
		th.fail(c, "list threads", err)
	}
	return target, err == nil
}

func (th *Threads) list(c *gin.Context) {
	target, ok := th.listTarget(c)
	if !ok {
		return
	}
	limit, ok := httpapi.LimitParam(c, defaultCommentLimit, maxCommentLimit)
	if !ok {
		return
	}
	status, ok := httpapi.NonEmptyQuery(c, "status")
	if !ok {
		return
	}
	panelID, ok := httpapi.NonEmptyQuery(c, "panel_id")
	if !ok {
		return
	}
	page, err := th.service.List(c.Request.Context(), httpapi.Caller(c), ListQuery{
		Target: target, Status: status, PanelID: panelID, Limit: limit, Cursor: c.Query("cursor"), WithAnswers: true,
	})
	if err != nil {
		th.fail(c, "list threads", err)
		return
	}
	th.writePage(c, "list threads", page)
}

func (th *Threads) writePage(c *gin.Context, op string, page Page) {
	threads, err := th.threadsJSON(c, page.Threads)
	if err != nil {
		th.fail(c, op, err)
		return
	}
	body := threadPageJSON{
		Threads:    threads,
		Messages:   make([]messageJSON, 0, len(page.Messages)),
		NextCursor: httpapi.OptionalString(page.Next),
		CanComment: page.CanComment,
	}
	for _, m := range page.Messages {
		body.Messages = append(body.Messages, newMessageJSON(m))
	}
	c.JSON(http.StatusOK, body)
}

type mentionableUserJSON struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (th *Threads) mentionable(c *gin.Context) {
	target, err := ParseTarget(c.Query("target"))
	if err != nil {
		th.fail(c, "list mentionable users", err)
		return
	}
	limit, ok := httpapi.LimitParam(c, maxMentionableUsers, maxMentionableUsers)
	if !ok {
		return
	}
	term := c.Query("q")
	if utf8.RuneCountInString(term) > maxMentionTermRunes {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "q must be at most 100 characters")
		return
	}
	users, more, err := th.service.MentionableUsers(c.Request.Context(), httpapi.Caller(c), target, term, limit)
	if err != nil {
		th.fail(c, "list mentionable users", err)
		return
	}
	body := make([]mentionableUserJSON, len(users))
	for i, p := range users {
		body[i] = mentionableUserJSON(p)
	}
	c.JSON(http.StatusOK, gin.H{"users": body, "more": more})
}

func (th *Threads) open(c *gin.Context) {
	var req openThreadRequest
	if !httpapi.DecodeBody(c, &req, maxCommentRequestBytes) {
		return
	}
	target, err := ParseTarget(req.Target)
	if err != nil {
		th.fail(c, "open thread", err)
		return
	}
	to, err := ParseTo(req.To)
	if err != nil {
		th.fail(c, "open thread", err)
		return
	}
	clientID, err := ParseClientID(req.ClientID)
	if err != nil {
		th.fail(c, "open thread", err)
		return
	}
	ctx, ok := th.withRequestChoice(withRequestZone(c.Request.Context(), req.TimeZone), c, req.Model, req.Effort, req.Context, func() (string, pgtype.UUID, error) { return string(target.Kind), target.ID, nil })
	if !ok {
		return
	}
	sent, err := th.asks.OpenThread(ctx, httpapi.Caller(c), OpenInput{
		Target: target, Version: req.Version, PanelID: req.PanelID, BlockID: req.BlockID, Anchor: req.Anchor, ClientID: clientID, Body: req.Body,
	}, to)
	if err != nil {
		th.fail(c, "open thread", err)
		return
	}
	th.respondSent(c, sent, revisions.ContextDroppedOf(ctx))
}

func (th *Threads) reply(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req replyRequest
	if !httpapi.DecodeBody(c, &req, maxCommentRequestBytes) {
		return
	}
	to, err := ParseTo(req.To)
	if err != nil {
		th.fail(c, "reply to thread", err)
		return
	}
	clientID, err := ParseClientID(req.ClientID)
	if err != nil {
		th.fail(c, "reply to thread", err)
		return
	}
	ctx, ok := th.withRequestChoice(withRequestZone(c.Request.Context(), req.TimeZone), c, req.Model, req.Effort, req.Context, func() (string, pgtype.UUID, error) {
		return th.service.TargetOf(c.Request.Context(), httpapi.Caller(c), id)
	})
	if !ok {
		return
	}
	sent, err := th.asks.Reply(ctx, httpapi.Caller(c), id, ReplyInput{Body: req.Body, BlockID: req.BlockID, ReplyToID: req.ReplyToID, ClientID: clientID}, to)
	if err != nil {
		th.fail(c, "reply to thread", err)
		return
	}
	th.respondSent(c, sent, revisions.ContextDroppedOf(ctx))
}

func (th *Threads) withRequestChoice(ctx context.Context, c *gin.Context, model, effort *string, refs []revisions.ContextRef, subject func() (string, pgtype.UUID, error)) (context.Context, bool) {
	if model == nil && effort == nil && len(refs) == 0 {
		return ctx, true
	}
	ctx, err := th.asks.queue.WithRequestedChoice(ctx, model, effort)
	if err == nil && len(refs) > 0 {
		kind, id, subjectErr := subject()
		if subjectErr != nil {
			th.fail(c, "read the target of a thread", subjectErr)
			return ctx, false
		}
		ctx, err = th.asks.queue.WithRequestedContext(revisions.WithContextSubject(ctx, kind, id), httpapi.Caller(c), refs)
	}
	if err != nil {
		reply := revisions.StartReplyFor(err)
		httpapi.AbortError(c, reply.Status, reply.Code, reply.Message)
		return ctx, false
	}
	return ctx, true
}

func withRequestZone(ctx context.Context, zone *string) context.Context {
	if zone == nil {
		return ctx
	}
	checked, err := revisions.CheckTimeZone(*zone)
	if err != nil {
		return ctx
	}
	return revisions.WithTimeZone(ctx, checked)
}

func (th *Threads) respondSent(c *gin.Context, sent Sent, contextDropped int) {
	threads, err := th.threadsJSON(c, []Thread{sent.Thread})
	if err != nil {
		th.fail(c, "read thread", err)
		return
	}
	status := http.StatusCreated
	if sent.Replayed {
		status = http.StatusOK
	}
	c.JSON(status, sentEnvelopeJSON{Thread: threads[0], Message: withRun(newMessageJSON(sent.Message), sent.Run, sent.Refusal), To: string(sent.To), Replayed: sent.Replayed, ContextDropped: contextDropped})
}

func (th *Threads) edit(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req messageBodyRequest
	if !httpapi.DecodeBody(c, &req, maxCommentRequestBytes) {
		return
	}
	thread, message, _, err := th.service.Edit(c.Request.Context(), httpapi.Caller(c), id, req.Body)
	if err != nil {
		th.fail(c, "edit message", err)
		return
	}
	th.respondWithMessage(c, http.StatusOK, thread, newMessageJSON(message))
}

func (th *Threads) deleteMessage(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := th.service.Delete(c.Request.Context(), httpapi.Caller(c), id); err != nil {
		th.fail(c, "delete message", err)
		return
	}
	c.Status(http.StatusNoContent)
}

type reactionsEnvelopeJSON struct {
	MessageID string         `json:"message_id"`
	Reactions []reactionJSON `json:"reactions"`
}

func (th *Threads) react(c *gin.Context) {
	th.toggleReaction(c, th.service.React)
}

func (th *Threads) unreact(c *gin.Context) {
	th.toggleReaction(c, th.service.Unreact)
}

func (th *Threads) toggleReaction(c *gin.Context, toggle func(context.Context, auth.Principal, Reactor, pgtype.UUID, string) (MessageReactions, error)) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	got, err := toggle(c.Request.Context(), httpapi.Caller(c), Reactor{}, id, c.Param("emoji"))
	if err != nil {
		th.fail(c, "react to a message", err)
		return
	}
	c.JSON(http.StatusOK, reactionsEnvelopeJSON{MessageID: got.MessageID.String(), Reactions: newReactionsJSON(got.Reactions)})
}

func (th *Threads) apply(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req applyRequest
	if !httpapi.DecodeBody(c, &req, maxCommentRequestBytes) {
		return
	}
	findingID, err := db.ParseUUID(req.FindingID)
	if err != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "finding_id must be a UUID")
		return
	}
	sent, err := th.asks.Apply(c.Request.Context(), httpapi.Caller(c), id, findingID)
	if err != nil {
		th.failApply(c, err)
		return
	}
	th.respondSent(c, sent, 0)
}

func (th *Threads) failApply(c *gin.Context, err error) {
	reply, known := revisions.ReplyFor(err)
	switch {
	case errors.Is(err, ErrAnswerNotHere):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, revisions.ErrTooManyRevisions), errors.Is(err, revisions.ErrUnavailable), errors.Is(err, revisions.ErrModelUnpriced):
		reply = revisions.StartReplyFor(err)
		httpapi.AbortError(c, reply.Status, reply.Code, reply.Message)
	case known:
		httpapi.AbortError(c, reply.Status, reply.Code, reply.Message)
	default:
		th.fail(c, "apply suggested change", err)
	}
}

func (th *Threads) resolve(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req resolveThreadRequest
	if c.Request.ContentLength != 0 && !httpapi.DecodeBody(c, &req, maxCommentRequestBytes) {
		return
	}
	th.setStatus(c, id, StatusResolved, req.Version)
}

func (th *Threads) markRead(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := th.service.MarkRead(c.Request.Context(), httpapi.Caller(c), id); err != nil {
		th.fail(c, "mark thread read", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (th *Threads) reopen(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	th.setStatus(c, id, StatusOpen, nil)
}

func (th *Threads) setStatus(c *gin.Context, id pgtype.UUID, status string, resolvedByVersion *int) {
	thread, _, err := th.service.SetStatus(c.Request.Context(), httpapi.Caller(c), id, status, resolvedByVersion)
	if errors.Is(err, ErrNotFound) {
		th.setOwnChatThreadStatus(c, id, status, resolvedByVersion)
		return
	}
	if err != nil {
		th.fail(c, "set thread status", err)
		return
	}
	threads, err := th.threadsJSON(c, []Thread{thread})
	if err != nil {
		th.fail(c, "set thread status", err)
		return
	}
	c.JSON(http.StatusOK, threadEnvelopeJSON{Thread: threads[0]})
}

func (th *Threads) respondWithMessage(c *gin.Context, status int, thread Thread, message messageJSON) {
	threads, err := th.threadsJSON(c, []Thread{thread})
	if err != nil {
		th.fail(c, "read thread", err)
		return
	}
	c.JSON(status, threadMessageEnvelopeJSON{Thread: threads[0], Message: message})
}

func (th *Threads) threadsJSON(c *gin.Context, threads []Thread) ([]threadJSON, error) {
	var dashboardThreads []string
	for _, t := range threads {
		if t.Target.Kind == KindDashboard {
			dashboardThreads = append(dashboardThreads, t.ID)
		}
	}
	latest, err := th.service.latestRevisions(c.Request.Context(), dashboardThreads)
	if err != nil {
		return nil, err
	}
	out := make([]threadJSON, 0, len(threads))
	for _, t := range threads {
		j := newThreadJSON(t)
		if rev := latest[t.ID]; rev != nil {
			j.Revision = &commentRevisionJSON{ID: rev.ID, Status: rev.Status}
		}
		out = append(out, j)
	}
	return out, nil
}

func (th *Threads) fail(c *gin.Context, action string, err error) {
	if abortKnown(c, err) {
		return
	}
	var invalid *InvalidInputError
	switch {
	case errors.Is(err, ErrNotAuthor), errors.Is(err, ErrCannotDelete):
		httpapi.AbortError(c, http.StatusForbidden, CodeNotAuthor, err.Error())
	case errors.As(err, &invalid) && invalid.Code != "":
		httpapi.AbortText(c, http.StatusUnprocessableEntity, invalid.Code, invalid)
	default:
		th.service.dashboards.Fail(c, action, err)
	}
}

func abortKnown(c *gin.Context, err error) bool {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrTargetNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrTopLevel):
		httpapi.AbortError(c, http.StatusConflict, CodeTopLevel, err.Error())
	case errors.Is(err, ErrNotStarter):
		httpapi.AbortError(c, http.StatusForbidden, CodeNotStarter, err.Error())
	case errors.Is(err, ErrUnknownPanel):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, CodeUnknownPanel, err.Error())
	case errors.Is(err, ErrUnknownVersion):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, CodeUnknownVersion, err.Error())
	default:
		return false
	}
	return true
}

func newThreadJSON(t Thread) threadJSON {
	out := threadJSON{
		ID:                t.ID,
		Target:            targetJSON{Kind: string(t.Target.Kind), ID: t.Target.ID.String()},
		DashboardID:       httpapi.OptionalString(t.DashboardID),
		Version:           t.Version,
		PanelID:           httpapi.OptionalString(t.PanelID),
		PanelPresent:      t.PanelPresent,
		Status:            t.Status,
		AllowedActions:    t.AllowedActions,
		Unread:            t.Unread,
		CreatedAt:         httpapi.FormatTime(t.CreatedAt),
		UpdatedAt:         httpapi.FormatTime(t.UpdatedAt),
		ResolvedByVersion: t.ResolvedByVersion,
	}
	if t.ResolvedAt != nil {
		at := httpapi.FormatTime(*t.ResolvedAt)
		out.ResolvedAt = &at
	}
	if t.ResolvedBy != nil {
		resolver := t.ResolvedBy.JSON()
		out.ResolvedActor = &resolver
	}
	out.Anchor, out.BlockID, out.AgentOff = t.Anchor, httpapi.OptionalString(t.BlockID), t.AgentOff
	if t.Agent != nil {
		out.Agent = &threadAgentJSON{Kind: string(t.Agent.Kind), State: string(t.AgentState), Asking: t.Asking}
		if t.Agent.ID.Valid {
			id := t.Agent.ID.String()
			out.Agent.ID = &id
		}
	}
	return out
}

func newMessageJSON(m Message) messageJSON {
	out := messageJSON{
		ID:        m.ID,
		ThreadID:  m.ThreadID,
		IsRoot:    m.IsRoot,
		Body:      m.Body,
		Actor:     m.Author.JSON(),
		CreatedAt: httpapi.FormatTime(m.CreatedAt),
		UpdatedAt: httpapi.FormatTime(m.UpdatedAt),
		Mentions:  newMentionsJSON(m.Mentions),
		CanEdit:   m.CanEdit,
		CanDelete: m.CanDelete,
		BlockID:   httpapi.OptionalString(m.BlockID),
		Reactions: newReactionsJSON(m.Reactions), Question: m.Question,
	}
	if m.Run != nil {
		out.Run = &startedRunJSON{ID: m.Run.ID, Status: m.Run.Status, AssignedKind: m.Run.AssignedKind}
	}
	if m.ReplyTo != nil {
		out.ReplyTo = &replyToJSON{ID: m.ReplyTo.ID, Actor: m.ReplyTo.Author.JSON(), Excerpt: m.ReplyTo.Excerpt}
	}
	if m.Answer != nil {
		out.Answer = &answerJSON{Finding: m.Answer.Finding, CanSave: m.Answer.CanSave, Run: newAnswerRunJSON(m.Answer.Run)}
	}
	if m.EditedAt != nil {
		at := httpapi.FormatTime(*m.EditedAt)
		out.EditedAt = &at
	}
	return out
}

func withRun(message messageJSON, run *StartedRun, refusal *RunRefusal) messageJSON {
	if run != nil {
		message.Run = &startedRunJSON{ID: run.ID, Status: run.Status, AssignedKind: run.AssignedKind}
	}
	if refusal != nil {
		message.RunRefusal = &runRefusalJSON{Code: refusal.Code, Message: refusal.Message}
	}
	return message
}

func newMentionsJSON(mentions []Mention) []mentionJSON {
	out := make([]mentionJSON, 0, len(mentions))
	for _, m := range mentions {
		out = append(out, mentionJSON{Kind: m.Kind(), ID: m.RefID(), Name: m.Name})
	}
	return out
}
