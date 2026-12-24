package mcpauth

import (
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/origin"
)

var (
	registeredGrantTypes    = []string{"authorization_code", "refresh_token"}
	registeredResponseTypes = []string{"code"}
)

type registrationRequest struct {
	ClientName   string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
	GrantTypes   []string `json:"grant_types"`
	ResponseType []string `json:"response_types"`
}

type registrationResponse struct {
	ClientID                string   `json:"client_id"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	ClientName              *string  `json:"client_name,omitempty"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !s.preflightOrMethod(w, r) {
		return
	}
	if refused := s.registerLimit.Allow(r.Context(), clientAddress(r)); refused != nil {
		tooManyRequests(w, r, refused)
		return
	}
	req, bad := decodeRegistration(w, r)
	if bad != nil {
		s.refusedWith(r.Context(), audit.ActionOAuthRegister, bad, audit.Target{Kind: "oauth_client", Name: origin.CleanClient(req.ClientName)}, nil)
		writeOAuthError(w, bad)
		return
	}
	name := origin.CleanClient(req.ClientName)
	ctx := r.Context()
	var client dbsqlc.OauthClient
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		client, err = q.CreateOAuthClient(ctx, dbsqlc.CreateOAuthClientParams{
			Name:         pgtype.Text{String: name, Valid: name != ""},
			RedirectUris: req.RedirectURIs,
			MaxUnused:    maxUnusedClients,
		})
		if err != nil {
			return err
		}
		audit.Update(ctx, func(sc *audit.Scope) { sc.Origin.Client = name })
		return audit.Record(ctx, q, audit.Event{Action: audit.ActionOAuthRegister, Target: clientTarget(client.ID, name)})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		s.refused(ctx, audit.ActionOAuthRegister, audit.OutcomeDenied, "too_many_clients", audit.Target{Kind: "oauth_client", Name: name}, nil)
		tooManyRequests(w, r, s.registerLimit.Total)
		return
	}
	if err != nil {
		s.refused(ctx, audit.ActionOAuthRegister, audit.OutcomeFailed, "oauth_register_failed", audit.Target{Kind: "oauth_client", Name: name}, nil)
		s.fail(w, r, "register oauth client", "oauth_register_failed", err)
		return
	}
	s.logger.InfoContext(r.Context(), "oauth client registered", slog.String("client_id", client.ID))
	body := registrationResponse{
		ClientID:                client.ID,
		ClientIDIssuedAt:        client.RegisteredAt.Time.Unix(),
		RedirectURIs:            client.RedirectUris,
		GrantTypes:              registeredGrantTypes,
		ResponseTypes:           registeredResponseTypes,
		TokenEndpointAuthMethod: "none",
	}
	if client.Name.Valid {
		body.ClientName = &client.Name.String
	}
	writeJSON(w, http.StatusCreated, body)
}

func decodeRegistration(w http.ResponseWriter, r *http.Request) (registrationRequest, *oauthError) {
	var req registrationRequest
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return req, &oauthError{http.StatusBadRequest, "invalid_client_metadata", "Content-Type must be application/json"}
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRegistrationBytes)).Decode(&req); err != nil {
		return req, &oauthError{http.StatusBadRequest, "invalid_client_metadata", "the body must be a JSON object of client metadata"}
	}
	if n := len(req.RedirectURIs); n < 1 || n > maxRedirectURIs {
		return req, &oauthError{http.StatusBadRequest, "invalid_redirect_uri", "redirect_uris must hold 1 to 10 URIs"}
	}
	for _, uri := range req.RedirectURIs {
		if !validRedirect(uri) {
			return req, &oauthError{http.StatusBadRequest, "invalid_redirect_uri", "redirect URIs must be https, or http on localhost, 127.0.0.1 or [::1], with no fragment or user info"}
		}
	}
	for _, grant := range req.GrantTypes {
		if !slices.Contains(registeredGrantTypes, grant) {
			return req, &oauthError{http.StatusBadRequest, "invalid_client_metadata", "grant_types may only hold authorization_code and refresh_token"}
		}
	}
	if req.ResponseType != nil && !slices.Equal(req.ResponseType, registeredResponseTypes) {
		return req, &oauthError{http.StatusBadRequest, "invalid_client_metadata", "response_types must be [\"code\"]"}
	}
	return req, nil
}
