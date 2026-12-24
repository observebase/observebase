package mcpauth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/opaquetoken"
)

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	if !s.preflightOrMethod(w, r) {
		return
	}
	if refused := s.revokeLimit.Allow(r.Context(), clientAddress(r)); refused != nil {
		tooManyRequests(w, r, refused)
		return
	}
	values, bad := readForm(w, r)
	if bad != nil {
		writeOAuthError(w, bad)
		return
	}
	token, okToken := single(values, "token")
	clientID, okClient := single(values, "client_id")
	if !okToken || !okClient {
		writeOAuthError(w, invalidRequest("each parameter may be given only once"))
		return
	}
	if opaquetoken.Shaped(token, opaquetoken.OAuthAccessPrefix) || opaquetoken.Shaped(token, opaquetoken.OAuthRefreshPrefix) {
		if err := s.revokeToken(r, token, clientID); err != nil {
			s.fail(w, r, "revoke oauth token", "oauth_revoke_failed", err)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) revokeToken(r *http.Request, token, clientID string) error {
	hash := opaquetoken.Hash(token)
	_, _, err := inHoldingWorkspace(r.Context(), s.served.ToSearch(r.Context()), func(ctx context.Context) (struct{}, bool, error) {
		return heldUnlessMissing(struct{}{}, s.revokeTokenIn(ctx, hash, clientID))
	})
	return err
}

func (s *Server) revokeTokenIn(ctx context.Context, hash []byte, clientID string) error {
	row, err := s.db.Queries().GetOAuthTokenGrant(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotHeld
	}
	if err != nil {
		return err
	}
	if row.ClientID != clientID {
		s.refused(ctx, audit.ActionOAuthRevoke, audit.OutcomeDenied, "client_mismatch", s.registeredClient(ctx, clientID), nil)
		return nil
	}
	revoked, err := s.revokeRecorded(ctx, row.GrantID, "client", nil, func(q *dbsqlc.Queries) (int64, error) {
		n, err := q.RevokeOAuthGrant(ctx, dbsqlc.RevokeOAuthGrantParams{ID: row.GrantID, Reason: "client"})
		if err != nil || n == 0 {
			return n, err
		}
		return n, s.recordRevoked(ctx, q, row.GrantID)
	})
	if err == nil && revoked > 0 {
		s.logger.InfoContext(ctx, "oauth grant revoked", slog.String("grant_id", row.GrantID.String()), slog.String("reason", "client"))
	}
	return err
}
