package proxyhttp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/queryproxy"
)

const answerSessionRequiredMessage = "the evidence data of an answer is for signed-in users; MCP clients and scripts use query_range"

type AnswerSpecs interface {
	EvidenceDashboard(ctx context.Context, by auth.Principal, id pgtype.UUID) (answers.Evidence, error)
}

type AnswerData struct {
	h       *Handler
	answers AnswerSpecs
}

func NewAnswerData(h *Handler, f AnswerSpecs) *AnswerData {
	return &AnswerData{h: h, answers: f}
}

func (d *AnswerData) Register(api auth.Routes) {
	api.GET("/runs/:id/answer/panels/:panel_id/data", auth.RoleViewer, auth.Read, d.data)
}

func (d *AnswerData) data(c *gin.Context) {
	query, ok := d.h.readQuery(c)
	if !ok {
		return
	}
	principal, _ := auth.FromContext(c.Request.Context())
	if principal.Kind != auth.KindUser {
		abortError(c, http.StatusForbidden, "user_session_required", answerSessionRequiredMessage)
		return
	}
	release, ok := d.h.acquire(c)
	if !ok {
		return
	}
	defer release()
	p, err := parseParams(query, true)
	if err != nil {
		d.h.fail(c, err)
		return
	}
	evidence, ok := d.load(c, principal)
	if !ok {
		return
	}
	panelID := c.Param("panel_id")
	if w, own := evidence.Windows[panelID]; own && p.from == "" && p.to == "" {
		p.from, p.to = w.From.Format(time.RFC3339Nano), w.To.Format(time.RFC3339Nano)
	}
	d.h.serveData(c, p, loadedVersion{dashboard: evidence.Dashboard}, panelID, nil)
}

func (d *AnswerData) load(c *gin.Context, principal auth.Principal) (answers.Evidence, bool) {
	ctx := c.Request.Context()
	id, ok := parseID(c.Param("id"))
	if !ok {
		d.h.fail(c, invalidf("id must be a UUID"))
		return answers.Evidence{}, false
	}
	evidence, err := d.answers.EvidenceDashboard(ctx, principal, id)
	switch {
	case err == nil:
		return evidence, true
	case errors.Is(err, answers.ErrNotFound):
		abortError(c, http.StatusNotFound, string(queryproxy.CodeNotFound), "finding not found")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		d.h.fail(c, err)
	default:
		d.h.logger.ErrorContext(ctx, "load answer evidence", failureAttrs(err)...)
		d.h.fail(c, errInternal)
	}
	return answers.Evidence{}, false
}
