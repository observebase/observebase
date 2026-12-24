package grafanaconn

import (
	"context"
	"errors"
	"net/http"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/logattrs"
)

type RequestPrincipal func(*http.Request) (auth.Principal, bool, error)

func (s *Service) DashboardRedirect(principalOf RequestPrincipal) func(*http.Request, string) (string, bool) {
	return func(r *http.Request, uid string) (string, bool) {
		ctx := r.Context()
		by, signedIn, err := principalOf(r)
		if err != nil {
			s.redirectFailed(ctx, err)
			return "", false
		}
		if !signedIn {
			return "", false
		}
		id, err := s.Resolve(ctx, by, uid)
		if err != nil {
			if !errors.Is(err, ErrUnknownUID) {
				s.redirectFailed(ctx, err)
			}
			return "", false
		}
		return links.Dashboard(nil, id.String(), ""), true
	}
}

func (s *Service) redirectFailed(ctx context.Context, err error) {
	if clientgone.Is(ctx, err) {
		return
	}
	s.logger.ErrorContext(ctx, "redirect grafana dashboard address", logattrs.Failure("grafana_redirect_failed", err)...)
}
