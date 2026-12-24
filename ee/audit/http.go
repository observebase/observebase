package audit

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/httpapi"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const (
	defaultPage   = 50
	verifyTimeout = time.Minute
)

type Handler struct {
	record *Record
	core   *workspaces.Service
	verify sync.Mutex
}

func NewHandler(record *Record, core *workspaces.Service) *Handler {
	return &Handler{record: record, core: core}
}

func (h *Handler) readers() extension.Role {
	if h.core.Multi() {
		return extension.RoleInstallSuperuser
	}
	return extension.RoleAdmin
}

func (h *Handler) Register(api extension.Routes) {
	floor := h.readers()
	api.GET("/audit/checkpoints", floor, extension.Read, h.list)
	api.GET("/audit/verification", floor, extension.Read, h.verification)
}

type checkpointJSON struct {
	Number        int64   `json:"number"`
	Events        int64   `json:"events"`
	Hash          string  `json:"hash"`
	DroppedBefore *string `json:"dropped_before"`
	LateSince     *string `json:"late_since"`
	SignedAt      string  `json:"signed_at"`
	KeyID         string  `json:"key_id"`
}

type checkpointListJSON struct {
	Recording   bool             `json:"recording"`
	Checkpoints []checkpointJSON `json:"checkpoints"`
	httpapi.Page
}

type problemJSON struct {
	Kind       ProblemKind `json:"kind"`
	Message    string      `json:"message"`
	Checkpoint int64       `json:"checkpoint"`
	EventID    *string     `json:"event_id"`
	OccurredAt *string     `json:"occurred_at"`
}

type periodJSON struct {
	From string  `json:"from"`
	To   *string `json:"to"`
}

type verificationJSON struct {
	Intact      bool            `json:"intact"`
	Problem     *problemJSON    `json:"problem"`
	Events      int64           `json:"events"`
	Checkpoints int64           `json:"checkpoints"`
	Dropped     int64           `json:"dropped"`
	Unrecorded  int             `json:"unrecorded"`
	Late        []periodJSON    `json:"late"`
	Latest      *checkpointJSON `json:"latest"`
}

func optionalTime(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	formatted := httpapi.FormatTime(t)
	return &formatted
}

func newCheckpointJSON(c Checkpoint) checkpointJSON {
	return checkpointJSON{Number: c.Number, Events: c.LastLink, Hash: c.Hash.String(), DroppedBefore: optionalTime(c.DroppedBefore), LateSince: optionalTime(c.LateSince), SignedAt: httpapi.FormatTime(c.SignedAt), KeyID: c.KeyID}
}

func newVerificationJSON(r Report) verificationJSON {
	out := verificationJSON{Intact: r.Problem == nil, Events: r.Events, Checkpoints: r.Checkpoints, Dropped: r.Dropped, Unrecorded: r.Unrecorded, Late: make([]periodJSON, 0, len(r.Late))}
	for _, p := range r.Late {
		out.Late = append(out.Late, periodJSON{From: httpapi.FormatTime(p.From), To: optionalTime(p.To)})
	}
	if r.Latest != nil {
		latest := newCheckpointJSON(*r.Latest)
		out.Latest = &latest
	}
	if p := r.Problem; p != nil {
		out.Problem = &problemJSON{Kind: p.Kind, Message: p.String(), Checkpoint: p.Checkpoint, OccurredAt: optionalTime(p.OccurredAt)}
		if out.Problem.OccurredAt != nil {
			id := p.EventID.String()
			out.Problem.EventID = &id
		}
	}
	return out
}

func (h *Handler) list(c *gin.Context) {
	window, ok := httpapi.OffsetPageParams(c, defaultPage)
	if !ok {
		return
	}
	checkpoints, total, err := h.record.page(c.Request.Context(), window.Limit, window.Start)
	if h.core.Answered(c, "list audit checkpoints", err) {
		return
	}
	out := checkpointListJSON{Recording: h.record.On(), Checkpoints: make([]checkpointJSON, 0, len(checkpoints)), Page: window.Page(total)}
	for _, checkpoint := range checkpoints {
		out.Checkpoints = append(out.Checkpoints, newCheckpointJSON(checkpoint))
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) verification(c *gin.Context) {
	var saved *SavedCheckpoint
	if given := c.Query("checkpoint"); given != "" {
		parsed, err := ParseSavedCheckpoint(given)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		saved = &parsed
	}
	if !h.verify.TryLock() {
		httpapi.AbortError(c, http.StatusConflict, "verification_running", "another verification is running; try again when it ends")
		return
	}
	defer h.verify.Unlock()
	ctx, cancel := context.WithTimeout(c.Request.Context(), verifyTimeout)
	defer cancel()
	report, err := h.record.Verify(ctx, saved)
	switch {
	case errors.Is(err, ErrNoKey):
		httpapi.AbortError(c, http.StatusConflict, "audit_record_off", err.Error())
	case err != nil && ctx.Err() != nil && c.Request.Context().Err() == nil:
		httpapi.AbortError(c, http.StatusConflict, "verification_too_long", "the record takes more than a minute to check; run `observebase-ee audit verify` instead")
	case h.core.Answered(c, "verify the audit record", err):
	default:
		c.JSON(http.StatusOK, newVerificationJSON(report))
	}
}
