package proxyhttp

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

const proposalSessionRequiredMessage = "the data of a proposal is for signed-in users; MCP clients and scripts use query_range"

type ProposalSpecs interface {
	PreviewDashboard(ctx context.Context, by auth.Principal, id pgtype.UUID) (*spec.Dashboard, error)
}

type ProposalData struct {
	h         *Handler
	proposals ProposalSpecs
}

func NewProposalData(h *Handler, p ProposalSpecs) *ProposalData {
	return &ProposalData{h: h, proposals: p}
}

func (d *ProposalData) Register(api auth.Routes) {
	api.GET("/proposals/:id/panels/:panel_id/data", auth.RoleViewer, auth.Read, d.data)
	api.GET("/proposals/:id/variables/:name/values", auth.RoleViewer, auth.Read, d.values)
}

func (d *ProposalData) data(c *gin.Context) {
	p, v, release, ok := d.open(c, true)
	if !ok {
		return
	}
	defer release()
	d.h.serveData(c, p, v, c.Param("panel_id"), nil)
}

func (d *ProposalData) values(c *gin.Context) {
	p, v, release, ok := d.open(c, false)
	if !ok {
		return
	}
	defer release()
	d.h.serveValues(c, p, v, c.Param("name"), nil)
}

func (d *ProposalData) open(c *gin.Context, panel bool) (params, loadedVersion, func(), bool) {
	query, ok := d.h.readQuery(c)
	if !ok {
		return params{}, loadedVersion{}, nil, false
	}
	principal, _ := auth.FromContext(c.Request.Context())
	if principal.Kind != auth.KindUser {
		abortError(c, http.StatusForbidden, "user_session_required", proposalSessionRequiredMessage)
		return params{}, loadedVersion{}, nil, false
	}
	release, ok := d.h.acquire(c)
	if !ok {
		return params{}, loadedVersion{}, nil, false
	}
	p, err := parseParams(query, panel)
	if err != nil {
		release()
		d.h.fail(c, err)
		return params{}, loadedVersion{}, nil, false
	}
	v, ok := d.load(c, principal)
	if !ok {
		release()
		return params{}, loadedVersion{}, nil, false
	}
	return p, v, release, true
}

func (d *ProposalData) load(c *gin.Context, principal auth.Principal) (loadedVersion, bool) {
	ctx := c.Request.Context()
	id, ok := parseID(c.Param("id"))
	if !ok {
		d.h.fail(c, invalidf("id must be a UUID"))
		return loadedVersion{}, false
	}
	dashboard, err := d.proposals.PreviewDashboard(ctx, principal, id)
	switch {
	case err == nil:
		return loadedVersion{dashboard: dashboard}, true
	case errors.Is(err, proposals.ErrNotFound):
		abortError(c, http.StatusNotFound, string(queryproxy.CodeNotFound), "proposal not found")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		d.h.fail(c, err)
	default:
		d.h.logger.ErrorContext(ctx, "load proposal", failureAttrs(err)...)
		d.h.fail(c, errInternal)
	}
	return loadedVersion{}, false
}
