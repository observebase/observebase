package proposals

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/pkg/spec"
)

type KnowledgeSummaryJSON struct {
	ID             string      `json:"id"`
	Kind           string      `json:"kind"`
	KnowledgeID    *string     `json:"knowledge_id"`
	EntryKind      string      `json:"entry_kind"`
	Services       []string    `json:"services"`
	State          string      `json:"state"`
	Title          string      `json:"title"`
	Revision       int         `json:"revision"`
	BaseVersion    *int        `json:"base_version"`
	LatestVersion  *int        `json:"latest_version"`
	Summary        string      `json:"summary"`
	Author         authorJSON  `json:"author"`
	Actor          actor.JSON  `json:"actor"`
	Origin         *string     `json:"origin"`
	OriginClient   *string     `json:"origin_client"`
	RunID          *string     `json:"run_id"`
	Awaits         string      `json:"awaits"`
	CreatedAt      string      `json:"created_at"`
	UpdatedAt      string      `json:"updated_at"`
	ClosedAt       *string     `json:"closed_at"`
	ClosedBy       *authorJSON `json:"closed_by"`
	CloseReason    *string     `json:"close_reason"`
	AllowedActions []string    `json:"allowed_actions"`
}

type KnowledgeJSON struct {
	KnowledgeSummaryJSON
	Entry     knowledge.Input  `json:"entry"`
	Base      *knowledge.Input `json:"base"`
	Current   *knowledge.Input `json:"current"`
	Changed   []string         `json:"changed"`
	Conflicts []string         `json:"conflicts"`
}

type knowledgeListJSON struct {
	Proposals  []KnowledgeSummaryJSON `json:"proposals"`
	NextCursor *string                `json:"next_cursor"`
}

type conflictJSON struct {
	Error  string   `json:"error"`
	Code   string   `json:"code"`
	Fields []string `json:"fields"`
}

func NewKnowledgeSummaryJSON(p KnowledgeProposal) KnowledgeSummaryJSON {
	shared := NewSummaryJSON(p.Item)
	return KnowledgeSummaryJSON{
		ID: shared.ID, Kind: SubjectKnowledge, KnowledgeID: httpapi.OptionalString(p.KnowledgeID), EntryKind: p.Entry.Kind, Services: p.Entry.Services,
		State: shared.State, Title: shared.Title, Revision: shared.Revision, BaseVersion: positive(p.BaseVersion), LatestVersion: positive(p.LatestVersion),
		Summary: shared.Summary, Author: shared.Author, Actor: shared.Actor, Origin: shared.Origin, OriginClient: shared.OriginClient, RunID: shared.RunID, Awaits: shared.Awaits,
		CreatedAt: shared.CreatedAt, UpdatedAt: shared.UpdatedAt, ClosedAt: shared.ClosedAt, ClosedBy: shared.ClosedBy, CloseReason: shared.CloseReason, AllowedActions: shared.AllowedActions,
	}
}

func NewKnowledgeJSON(p KnowledgeProposal) KnowledgeJSON {
	return KnowledgeJSON{KnowledgeSummaryJSON: NewKnowledgeSummaryJSON(p), Entry: p.Entry, Base: p.Base, Current: p.Current, Changed: p.Changed, Conflicts: p.Conflicts}
}

func positive(n int) *int {
	if n < 1 {
		return nil
	}
	return &n
}

func (h *Handler) listKnowledge(c *gin.Context) {
	limit, ok := httpapi.LimitParam(c, defaultLimit, maxLimit)
	if !ok {
		return
	}
	var id pgtype.UUID
	if raw, present := c.GetQuery("knowledge_id"); present {
		parsed, err := db.ParseUUID(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "knowledge_id must be a UUID")
			return
		}
		id = parsed
	}
	page, err := h.svc.ListKnowledge(c.Request.Context(), httpapi.Caller(c), KnowledgeQuery{KnowledgeID: id, State: c.Query("state"), Limit: limit, Cursor: c.Query("cursor")})
	if err != nil {
		h.fail(c, "list knowledge proposals", err)
		return
	}
	body := knowledgeListJSON{Proposals: make([]KnowledgeSummaryJSON, len(page.Items)), NextCursor: httpapi.OptionalString(page.NextCursor)}
	for i, p := range page.Items {
		body.Proposals[i] = NewKnowledgeSummaryJSON(p)
	}
	c.JSON(http.StatusOK, body)
}

type SuggestRequest struct {
	KnowledgeID string `json:"knowledge_id"`
	Version     int    `json:"version"`
	Summary     string `json:"summary"`
	knowledge.Fields
}

func (r SuggestRequest) Input() (SuggestInput, bool) {
	in := SuggestInput{Version: r.Version, Fields: r.Fields, Summary: r.Summary}
	if r.KnowledgeID == "" {
		return in, r.Version == 0
	}
	id, err := db.ParseUUID(r.KnowledgeID)
	in.KnowledgeID = id
	return in, err == nil && r.Version > 0
}

const SuggestTargetMessage = "knowledge_id must be the id of an entry and version the one you read; leave out both to suggest a new entry"

func (h *Handler) suggest(c *gin.Context) {
	var req SuggestRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	in, ok := req.Input()
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", SuggestTargetMessage)
		return
	}
	p, err := h.svc.Suggest(c.Request.Context(), httpapi.Caller(c), in)
	if err != nil {
		h.fail(c, "suggest knowledge", err)
		return
	}
	c.Header("Location", "/api/v1/proposals/"+p.ID)
	c.JSON(http.StatusCreated, NewKnowledgeJSON(p))
}

func (h *Handler) onKnowledge(c *gin.Context, action string, id pgtype.UUID) (knowledge, ok bool) {
	knowledge, err := h.svc.OnKnowledge(c.Request.Context(), id)
	if err != nil {
		h.fail(c, action, err)
	}
	return knowledge, err == nil
}

func (h *Handler) answerKnowledge(c *gin.Context, action string, p KnowledgeProposal, err error) {
	if err != nil {
		h.fail(c, action, err)
		return
	}
	c.JSON(http.StatusOK, NewKnowledgeJSON(p))
}

func (h *Handler) mergeKnowledge(c *gin.Context, id pgtype.UUID, revision int, choices []spec.Choice) {
	p, err := h.svc.MergeKnowledge(c.Request.Context(), httpapi.Caller(c), id, revision, choices)
	if err == nil {
		c.Header("Location", "/api/v1/knowledge/"+p.KnowledgeID)
	}
	h.answerKnowledge(c, "merge proposal", p, err)
}
