package tools

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/proposals"
)

const (
	defaultListComments   = 50
	maxListComments       = 100
	maxCommentOutBytes    = 2000
	maxAnswerOutBytes     = 400
	maxAnswerTitleBytes   = 120
	maxAnswerChangeBytes  = 300
	maxAnchorTextBytes    = 300
	maxMentionNameBytes   = 48
	maxPanelFilterBytes   = 64
	codeUnknownVersion    = "unknown_version"
	codeUnknownPanel      = "unknown_panel"
	codeNotAuthor         = "not_author"
	codeNotStarter        = "not_starter"
	codeTopLevel          = "top_level"
	commentNotFoundNotice = "comment or target not found"
)

var errCommentsNotConfigured = errors.New("comments are not configured")

func init() { registerEntries((*Registry).commentEntries) }

func (r *Registry) commentEntries() []entry {
	return []entry{
		{Tool{Name: nameOpenThread, Description: descCreateComment, InputSchema: json.RawMessage(schemaCreateComment), MinRole: auth.RoleViewer}, r.createComment},
		{Tool{Name: nameEditComment, Description: descEditComment, InputSchema: json.RawMessage(schemaEditComment), MinRole: auth.RoleViewer}, r.editComment},
		{Tool{Name: nameListMentionable, Description: descListMentionable, InputSchema: json.RawMessage(schemaListMentionable), ReadOnly: true, MinRole: auth.RoleViewer}, r.listMentionable},
		{Tool{Name: nameListThreads, Description: descListComments, InputSchema: json.RawMessage(schemaListComments), ReadOnly: true, MinRole: auth.RoleViewer}, r.listComments},
		{Tool{Name: nameReopenThread, Description: descReopenComment, InputSchema: json.RawMessage(schemaReopenComment), MinRole: auth.RoleViewer}, r.reopenComment},
		{Tool{Name: nameResolveThread, Description: descResolveComment, InputSchema: json.RawMessage(schemaResolveComment), MinRole: auth.RoleViewer}, r.resolveComment},
	}
}

type mentionOut struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type replyToOut struct {
	ID      string `json:"id"`
	Author  string `json:"author"`
	Excerpt string `json:"excerpt"`
}

type commentOut struct {
	ID                string         `json:"id"`
	ParentID          *string        `json:"parent_id"`
	Target            string         `json:"target,omitempty"`
	PanelID           *string        `json:"panel_id"`
	PanelPresent      bool           `json:"panel_present"`
	Version           *int           `json:"version"`
	Status            string         `json:"status"`
	AllowedActions    []string       `json:"allowed_actions"`
	Unread            bool           `json:"unread"`
	Author            string         `json:"author"`
	Actor             actor.JSON     `json:"actor"`
	RunID             string         `json:"run_id,omitempty"`
	CreatedAt         string         `json:"created_at"`
	EditedAt          *string        `json:"edited_at"`
	Body              string         `json:"body"`
	BodyTruncated     bool           `json:"body_truncated,omitempty"`
	ResolvedByVersion *int           `json:"resolved_by_version"`
	At                string         `json:"at,omitempty"`
	Anchor            *anchor.Anchor `json:"anchor,omitempty"`
	Mentions          []mentionOut   `json:"mentions"`
	BlockID           *string        `json:"block_id"`
	ReplyTo           *replyToOut    `json:"reply_to"`
	Answer            *answerOut     `json:"answer,omitempty"`
}

type answerOut struct {
	RunID             string  `json:"run_id"`
	FindingID         string  `json:"finding_id"`
	Title             string  `json:"title"`
	Markdown          string  `json:"markdown"`
	MarkdownTruncated bool    `json:"markdown_truncated"`
	EvidencePanels    int     `json:"evidence_panels"`
	SuggestedChange   *string `json:"suggested_change"`
	ObservationID     *string `json:"observation_id"`
}

type commentListOut struct {
	Target      string       `json:"target,omitempty"`
	DashboardID string       `json:"dashboard_id,omitempty"`
	Comments    []commentOut `json:"comments"`
	NextCursor  *string      `json:"next_cursor"`
}

type runOut struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	AssignedKind string `json:"assigned_kind"`
}

type runRefusalOut struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type commentResultOut struct {
	Comment    commentOut     `json:"comment"`
	To         string         `json:"to"`
	Replayed   bool           `json:"replayed,omitempty"`
	Run        *runOut        `json:"run,omitempty"`
	RunRefusal *runRefusalOut `json:"run_refusal,omitempty"`
}

func commentResult(ref commentRef, sent conversations.Sent) commentResultOut {
	out := commentResultOut{Comment: targetedCommentItem(ref), To: string(sent.To), Replayed: sent.Replayed}
	if sent.Run != nil {
		out.Run = &runOut{ID: sent.Run.ID, Status: sent.Run.Status, AssignedKind: sent.Run.AssignedKind}
	}
	if sent.Refusal != nil {
		out.RunRefusal = &runRefusalOut{Code: sent.Refusal.Code, Message: sent.Refusal.Message}
	}
	return out
}

func startedStep(step string, run *conversations.StartedRun) string {
	if run == nil {
		return step
	}
	return step + " and started a run"
}

type commentChangedOut struct {
	Comment commentOut `json:"comment"`
	Changed bool       `json:"changed"`
}

type commentRef struct {
	thread  conversations.Thread
	message conversations.Message
}

func commentItem(ref commentRef) commentOut {
	t, m := ref.thread, ref.message
	out := commentOut{
		ID:             m.ID,
		PanelPresent:   t.PanelPresent,
		Version:        t.Version,
		Status:         t.Status,
		AllowedActions: t.AllowedActions,
		Unread:         t.Unread && m.IsRoot,
		Author:         authorLabel(m),
		Actor:          m.Author.JSON(),
		RunID:          m.Author.RunID,
		CreatedAt:      formatCommentTime(m.CreatedAt),
		Body:           clip(m.Body, maxCommentOutBytes),
		Mentions:       mentionItems(m.Mentions),
	}
	out.BodyTruncated = len(m.Body) > maxCommentOutBytes
	if m.EditedAt != nil {
		edited := formatCommentTime(*m.EditedAt)
		out.EditedAt = &edited
	}
	if !m.IsRoot {
		out.ParentID = &t.ID
	} else {
		out.ResolvedByVersion = t.ResolvedByVersion
		if t.Anchor != nil {
			out.At = clip(t.Anchor.Describe(), maxAnchorTextBytes)
			out.Anchor = t.Anchor
		}
	}
	if t.PanelID != "" {
		out.PanelID = &t.PanelID
	}
	if m.BlockID != "" {
		out.BlockID = &m.BlockID
	}
	if m.ReplyTo != nil {
		out.ReplyTo = &replyToOut{ID: m.ReplyTo.ID, Author: m.ReplyTo.Author.LongLabel(), Excerpt: m.ReplyTo.Excerpt}
	}
	if a := m.Answer; a != nil {
		out.Answer = &answerOut{
			RunID:             a.RunID,
			FindingID:         a.FindingID,
			Title:             clip(a.Title, maxAnswerTitleBytes),
			Markdown:          clip(a.Markdown, maxAnswerOutBytes),
			MarkdownTruncated: len(a.Markdown) > maxAnswerOutBytes,
			EvidencePanels:    a.EvidencePanels,
			SuggestedChange:   httpapi.OptionalString(clip(a.SuggestedChange, maxAnswerChangeBytes)),
			ObservationID:     httpapi.OptionalString(a.ObservationID),
		}
	}
	return out
}

func targetedCommentItem(ref commentRef) commentOut {
	out := commentItem(ref)
	out.Target = ref.thread.Target.String()
	return out
}

func formatCommentTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func mentionItems(mentions []conversations.Mention) []mentionOut {
	out := make([]mentionOut, len(mentions))
	for i, m := range mentions {
		out[i] = mentionOut{Kind: m.Kind(), ID: m.RefID(), Name: clip(m.Name, maxMentionNameBytes)}
	}
	return out
}

func authorLabel(m conversations.Message) string {
	if m.Author.Name == "" {
		return m.AuthorEmail
	}
	return m.Author.Name
}

func parseCommentID(raw string) (pgtype.UUID, Result, bool) {
	id, err := db.ParseUUID(raw)
	if err != nil {
		return pgtype.UUID{}, invalid("comment_id must be a UUID from list_threads"), false
	}
	return id, Result{}, true
}

func rejectAgentRun(ctx context.Context) (Result, bool) {
	if _, scoped := RunFrom(ctx); scoped {
		return invalid("comment writes are for MCP clients; " + reasonComments), false
	}
	return Result{}, true
}

func commentFailure(err error) (Result, error) {
	var bad *conversations.InvalidInputError
	switch {
	case errors.As(err, &bad):
		return invalid("%s", bad.Message), nil
	case errors.Is(err, dashboards.ErrInvalidCursor):
		return invalid("cursor is not valid"), nil
	case errors.Is(err, conversations.ErrNotFound), errors.Is(err, conversations.ErrTargetNotFound), errors.Is(err, dashboards.ErrNotFound), errors.Is(err, annotations.ErrNotFound), errors.Is(err, proposals.ErrNotFound), errors.Is(err, folders.ErrNoAccess):
		return toolError(codeNotFound, commentNotFoundNotice), nil
	case errors.Is(err, folders.ErrForbidden):
		return toolError(codeForbiddenRole, roleDeniedMessage), nil
	case errors.Is(err, conversations.ErrNotAuthor):
		return toolError(codeNotAuthor, err.Error()), nil
	case errors.Is(err, conversations.ErrNotStarter):
		return toolError(codeNotStarter, err.Error()), nil
	case errors.Is(err, conversations.ErrTopLevel):
		return toolError(codeTopLevel, err.Error()), nil
	case errors.Is(err, conversations.ErrUnknownPanel):
		return toolError(codeUnknownPanel, err.Error()), nil
	case errors.Is(err, conversations.ErrUnknownVersion):
		return toolError(codeUnknownVersion, err.Error()), nil
	}
	return Result{}, err
}

func versionFailure(err error) (Result, error) {
	var bad *conversations.InvalidInputError
	if errors.As(err, &bad) && bad.Code == conversations.CodeInvalidVersion {
		return invalid("%s", strings.ReplaceAll(bad.Message, "resolved_by_version", "version")), nil
	}
	return commentFailure(err)
}

type commentQuery struct {
	target   conversations.Target
	chat     pgtype.UUID
	byTarget bool
	status   string
	panelID  string
	limit    int
	cursor   string
}

func parseCommentQuery(input json.RawMessage) (commentQuery, Result, bool) {
	var in struct {
		Target      string  `json:"target"`
		DashboardID string  `json:"dashboard_id"`
		ChatID      string  `json:"chat_id"`
		Status      string  `json:"status"`
		PanelID     *string `json:"panel_id"`
		Limit       *int    `json:"limit"`
		Cursor      string  `json:"cursor"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return commentQuery{}, res, false
	}
	q := commentQuery{byTarget: in.Target != "", status: in.Status, cursor: in.Cursor}
	switch {
	case countSet(in.Target, in.DashboardID, in.ChatID) != 1:
		return commentQuery{}, invalid("give exactly one of target, dashboard_id and chat_id"), false
	case in.ChatID != "":
		chat, err := db.ParseUUID(in.ChatID)
		if err != nil {
			return commentQuery{}, invalid("chat_id must be a UUID from list_chats"), false
		}
		q.chat = chat
	case q.byTarget:
		target, err := conversations.ParseTarget(in.Target)
		if err != nil {
			res, _ := commentFailure(err)
			return commentQuery{}, res, false
		}
		q.target = target
	default:
		id, res, ok := parseDashboardID(in.DashboardID)
		if !ok {
			return commentQuery{}, res, false
		}
		q.target = conversations.Target{Kind: conversations.KindDashboard, ID: id}
	}
	limit, res, ok := boundedInt(in.Limit, defaultListComments, 1, maxListComments, "limit")
	if !ok {
		return commentQuery{}, res, false
	}
	q.limit = limit
	if q.status == "" {
		q.status = conversations.StatusOpen
	}
	if in.PanelID != nil {
		if *in.PanelID == "" {
			return commentQuery{}, invalid("panel_id must be at least 1 character"), false
		}
		if res, ok := checkLength("panel_id", *in.PanelID, maxPanelFilterBytes); !ok {
			return commentQuery{}, res, false
		}
		q.panelID = *in.PanelID
	}
	if res, ok := checkLength("cursor", in.Cursor, maxNameBytes); !ok {
		return commentQuery{}, res, false
	}
	return q, Result{}, true
}

func (r *Registry) commentWriter(ctx context.Context) (auth.Principal, Result, bool, error) {
	if res, ok := rejectAgentRun(ctx); !ok {
		return auth.Principal{}, res, false, nil
	}
	return r.commentCaller(ctx)
}

func (r *Registry) commentCaller(ctx context.Context) (auth.Principal, Result, bool, error) {
	if r.deps.Threads == nil {
		return auth.Principal{}, Result{}, false, errCommentsNotConfigured
	}
	principal, _, _, err := r.saveRun(ctx)
	return principal, Result{}, err == nil, err
}

func (r *Registry) listComments(ctx context.Context, input json.RawMessage) (Result, error) {
	principal, res, ok, err := r.commentCaller(ctx)
	if err != nil || !ok {
		return res, err
	}
	q, res, ok := parseCommentQuery(input)
	if !ok {
		return res, nil
	}
	if q.chat.Valid {
		target, err := r.deps.Threads.ChatTarget(ctx, principal, q.chat)
		if err != nil {
			return commentFailure(err)
		}
		q.target, q.byTarget = target, true
	}
	if err := r.readCommentTarget(ctx, principal, q.target); err != nil {
		return commentFailure(err)
	}
	for {
		page, err := r.deps.Threads.List(ctx, principal, conversations.ListQuery{Target: q.target, Status: q.status, PanelID: q.panelID, Limit: q.limit, Cursor: q.cursor, WithAnswers: true})
		if err != nil {
			return commentFailure(err)
		}
		out, kept, cut := commentPage(q, commentRefs(page), page.Next)
		if !cut {
			return success("Listed "+plural(len(out.Comments), "comment", "comments"), out), nil
		}
		q.limit = max(kept, 1)
	}
}

func commentRefs(page conversations.Page) []commentRef {
	byID := make(map[string]conversations.Thread, len(page.Threads))
	for _, t := range page.Threads {
		byID[t.ID] = t
	}
	refs := make([]commentRef, len(page.Messages))
	for i, m := range page.Messages {
		refs[i] = commentRef{thread: byID[m.ThreadID], message: m}
	}
	return refs
}

func commentPage(q commentQuery, refs []commentRef, next string) (commentListOut, int, bool) {
	out := commentListOut{Comments: make([]commentOut, 0, len(refs))}
	if q.target.Kind == conversations.KindDashboard {
		out.DashboardID = q.target.ID.String()
	}
	if q.byTarget {
		out.Target = q.target.String()
	}
	if next != "" {
		out.NextCursor = &next
	}
	envelope, err := json.Marshal(out)
	if err != nil {
		return out, 0, false
	}
	budget := listBudget - len(envelope)
	for _, ref := range refs {
		out.Comments = append(out.Comments, commentItem(ref))
	}
	kept, cut := fit(out.Comments, budget)
	if !cut {
		return out, len(kept), false
	}
	if len(refs) == 1 {
		out.Comments[0] = commentWithin(refs[0], budget)
		return out, 1, false
	}
	return out, len(kept), true
}

func commentWithin(ref commentRef, budget int) commentOut {
	out := commentItem(ref)
	fits := func() bool { return jsonSize(out) < budget }
	if !fits() {
		out.At = ""
	}
	if !fits() {
		for i := range out.Mentions {
			out.Mentions[i].Name = ""
		}
	}
	if fits() {
		return out
	}
	body := ref.message.Body
	out.BodyTruncated = true
	longest := sort.Search(min(len(body), maxCommentOutBytes), func(n int) bool {
		out.Body = clip(body, n+1)
		return !fits()
	})
	out.Body = clip(body, longest)
	return out
}

func (r *Registry) createComment(ctx context.Context, input json.RawMessage) (Result, error) {
	principal, res, ok, err := r.commentWriter(ctx)
	if err != nil || !ok {
		return res, err
	}
	var in struct {
		Target   string         `json:"target"`
		Body     string         `json:"body"`
		PanelID  *string        `json:"panel_id"`
		Version  *int           `json:"version"`
		BlockID  *string        `json:"block_id"`
		Anchor   *anchor.Anchor `json:"anchor"`
		To       string         `json:"to"`
		ClientID *string        `json:"client_id"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	if r.deps.Asks == nil {
		return Result{}, errCommentsNotConfigured
	}
	target, err := conversations.ParseTarget(in.Target)
	if err != nil {
		return commentFailure(err)
	}
	to, clientID, err := deliveryOf(in.To, in.ClientID)
	if err != nil {
		return commentFailure(err)
	}
	open := conversations.OpenInput{Target: target, Version: in.Version, PanelID: in.PanelID, BlockID: in.BlockID, Anchor: in.Anchor, ClientID: clientID, Body: in.Body}
	sent, err := r.deps.Asks.OpenThread(ctx, principal, open, to)
	if err != nil {
		return commentFailure(err)
	}
	return success(startedStep("Opened a comment", sent.Run), commentResult(commentRef{sent.Thread, sent.Message}, sent)), nil
}

func deliveryOf(to string, rawClientID *string) (conversations.To, pgtype.UUID, error) {
	clientID, err := conversations.ParseClientID(rawClientID)
	if err != nil {
		return "", pgtype.UUID{}, err
	}
	if to == "" {
		return conversations.ToEveryone, clientID, nil
	}
	parsed, err := conversations.ParseTo(to)
	return parsed, clientID, err
}

func (r *Registry) editComment(ctx context.Context, input json.RawMessage) (Result, error) {
	principal, res, ok, err := r.commentWriter(ctx)
	if err != nil || !ok {
		return res, err
	}
	var in struct {
		CommentID string `json:"comment_id"`
		Body      string `json:"body"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	commentID, res, ok := parseCommentID(in.CommentID)
	if !ok {
		return res, nil
	}
	thread, message, changed, err := r.deps.Threads.Edit(ctx, principal, commentID, in.Body)
	if err != nil {
		return commentFailure(err)
	}
	step := "Edited a comment"
	if !changed {
		step = "Comment already had that text"
	}
	return success(step, commentChangedOut{Comment: targetedCommentItem(commentRef{thread, message}), Changed: changed}), nil
}

func (r *Registry) resolveComment(ctx context.Context, input json.RawMessage) (Result, error) {
	principal, res, ok, err := r.commentWriter(ctx)
	if err != nil || !ok {
		return res, err
	}
	var in struct {
		CommentID string `json:"comment_id"`
		Version   *int   `json:"version"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	return r.changeStatus(ctx, principal, in.CommentID, conversations.StatusResolved, in.Version)
}

func (r *Registry) reopenComment(ctx context.Context, input json.RawMessage) (Result, error) {
	principal, res, ok, err := r.commentWriter(ctx)
	if err != nil || !ok {
		return res, err
	}
	var in struct {
		CommentID string `json:"comment_id"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	return r.changeStatus(ctx, principal, in.CommentID, conversations.StatusOpen, nil)
}

func (r *Registry) changeStatus(ctx context.Context, principal auth.Principal, rawID, status string, version *int) (Result, error) {
	commentID, res, ok := parseCommentID(rawID)
	if !ok {
		return res, nil
	}
	thread, changed, err := r.deps.Threads.SetStatus(ctx, principal, commentID, status, version)
	if err != nil {
		return versionFailure(err)
	}
	threadID, err := db.ParseUUID(thread.ID)
	if err != nil {
		return Result{}, err
	}
	first, err := r.deps.Threads.Get(ctx, principal, threadID)
	if err != nil {
		return commentFailure(err)
	}
	step := "Resolved a comment"
	if status == conversations.StatusOpen {
		step = "Reopened a comment"
	}
	if !changed {
		step = "Comment was already " + status
	}
	return success(step, commentChangedOut{Comment: targetedCommentItem(commentRef{thread, first}), Changed: changed}), nil
}

type mentionableUserOut struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type mentionableOut struct {
	Users []mentionableUserOut `json:"users"`
	More  bool                 `json:"more"`
}

func (r *Registry) listMentionable(ctx context.Context, input json.RawMessage) (Result, error) {
	principal, res, ok, err := r.commentCaller(ctx)
	if err != nil || !ok {
		return res, err
	}
	var in struct {
		Target string `json:"target"`
		Query  string `json:"query"`
		Limit  *int   `json:"limit"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	target, err := conversations.ParseTarget(in.Target)
	if err != nil {
		return commentFailure(err)
	}
	limit, res, ok := boundedInt(in.Limit, 20, 1, 20, "limit")
	if !ok {
		return res, nil
	}
	if res, ok := checkLength("query", in.Query, maxNameBytes); !ok {
		return res, nil
	}
	if err := r.readCommentTarget(ctx, principal, target); err != nil {
		return commentFailure(err)
	}
	users, more, err := r.deps.Threads.MentionableUsers(ctx, principal, target, in.Query, limit)
	if err != nil {
		return commentFailure(err)
	}
	out := mentionableOut{Users: make([]mentionableUserOut, len(users)), More: more}
	for i, p := range users {
		out.Users[i] = mentionableUserOut(p)
	}
	return success("Listed "+plural(len(out.Users), "user", "users"), out), nil
}

func countSet(values ...string) int {
	n := 0
	for _, v := range values {
		if v != "" {
			n++
		}
	}
	return n
}
