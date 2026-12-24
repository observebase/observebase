package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/paging"
	"github.com/observebase/observebase/internal/presence"
)

const (
	maxBodyBytes         = 64 << 10
	maxDescriptionLength = 256
	maxKeyNameLength     = 64
	maxKeyLifetime       = 366 * 24 * time.Hour
	displayPrefixLength  = 12
	uniqueViolation      = "23505"

	InvalidRoleMessage = "role must be superuser, admin, editor, commenter or viewer"
	provisionedMessage = "this service account comes from the service-accounts file; change its role, takesRuns or key in the file and restart the server"
)

var (
	errProvisioned = errors.New("service account is provisioned")
	errKeysOutlive = errors.New("service account has keys that would become Superuser keys")
	errKeyNotFound = errors.New("key not found")
	errKeyRevoked  = errors.New("key is revoked")
)

var serviceAccountName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

const descriptionMessage = "description must be at most 256 characters without control characters"

func validDescription(description string) bool {
	return utf8.RuneCountInString(description) <= maxDescriptionLength && !hasControlChars(description)
}

const ServiceAccountNameMessage = "name must be lowercase letters, digits and hyphens, start with a letter or digit, and be at most 63 characters"

func ValidServiceAccountName(name string) bool {
	return serviceAccountName.MatchString(name)
}

type serviceAccountJSON struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	CreatedBy   *string `json:"created_by"`
	CreatedAt   string  `json:"created_at"`
	Role        Role    `json:"role"`
	Provisioned bool    `json:"provisioned"`
	TakesRuns   bool    `json:"takes_runs"`
	TakesA2A    bool    `json:"takes_a2a_tasks"`
	Presence    string  `json:"presence"`
	LastSeenAt  *string `json:"last_seen_at"`
}

type keyJSON struct {
	ID               string  `json:"id"`
	ServiceAccountID string  `json:"service_account_id"`
	Name             string  `json:"name"`
	DisplayPrefix    string  `json:"display_prefix"`
	CreatedBy        *string `json:"created_by"`
	CreatedAt        string  `json:"created_at"`
	ExpiresAt        *string `json:"expires_at"`
	LastUsedAt       *string `json:"last_used_at"`
	RevokedAt        *string `json:"revoked_at"`
	State            string  `json:"state"`
}

func (s *Service) mountServiceAccounts(authenticated Routes) {
	accounts := authenticated.Group("/service-accounts")
	accounts.POST("", RoleAdmin, BrowserOnly, RequireUser, s.createServiceAccount)
	accounts.GET("", RoleAdmin, Read, RequireUser, s.listServiceAccounts)
	accounts.GET("/:id", RoleAdmin, Read, RequireUser, s.getServiceAccount)
	accounts.PATCH("/:id", RoleAdmin, BrowserOnly, RequireUser, s.sparesSuperuserAccounts, s.updateServiceAccount)
	accounts.DELETE("/:id", RoleAdmin, BrowserOnly, RequireUser, s.sparesSuperuserAccounts, s.deleteServiceAccount)
	accounts.POST("/:id/keys", RoleAdmin, BrowserOnly, RequireUser, s.sparesSuperuserAccounts, s.createKey)
	accounts.GET("/:id/keys", RoleAdmin, Read, RequireUser, s.sparesSuperuserAccounts, s.listKeys)
	accounts.PATCH("/:id/keys/:key_id", RoleAdmin, BrowserOnly, RequireUser, s.sparesSuperuserAccounts, s.updateKey)
	accounts.DELETE("/:id/keys/:key_id", RoleAdmin, BrowserOnly, RequireUser, s.sparesSuperuserAccounts, s.revokeKey)
}

func RequireUser(c *gin.Context) {
	if p, ok := FromContext(c.Request.Context()); !ok || p.Kind != KindUser {
		abortError(c, http.StatusForbidden, "forbidden", "service accounts cannot use this endpoint")
		return
	}
	c.Next()
}

func (s *Service) sparesSuperuserAccounts(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	caller, _ := FromContext(c.Request.Context())
	if caller.Superuser() {
		return
	}
	account, err := s.queries.GetServiceAccount(c.Request.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		s.internalError(c, "read a service account's role", err)
		return
	}
	if Role(account.Role) == RoleSuperuser {
		refuseSuperuserRole(c)
	}
}

func refuseSuperuserRole(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusForbidden, forbidden.NeedsRole(string(RoleSuperuser)))
}

func grantsBeyondCaller(c *gin.Context, role Role) bool {
	caller, _ := FromContext(c.Request.Context())
	if role != RoleSuperuser || caller.Superuser() {
		return false
	}
	refuseSuperuserRole(c)
	return true
}

func (s *Service) createServiceAccount(c *gin.Context) {
	var req struct {
		Name        string  `json:"name"`
		Description string  `json:"description"`
		Role        *string `json:"role"`
	}
	if !decodeBody(c, &req) {
		return
	}
	role := RoleEditor
	if req.Role != nil {
		parsed, ok := parseRoleField(req.Role)
		if !ok {
			abortError(c, http.StatusBadRequest, "invalid_request", InvalidRoleMessage)
			return
		}
		role = parsed
	}
	if grantsBeyondCaller(c, role) {
		return
	}
	if !ValidServiceAccountName(req.Name) {
		abortError(c, http.StatusBadRequest, "invalid_request", ServiceAccountNameMessage)
		return
	}
	if !validDescription(req.Description) {
		abortError(c, http.StatusBadRequest, "invalid_request", descriptionMessage)
		return
	}
	ctx := c.Request.Context()
	caller, _ := FromContext(ctx)
	var account dbsqlc.ServiceAccount
	err := s.inTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		account, err = q.CreateServiceAccount(ctx, dbsqlc.CreateServiceAccountParams{
			Name:        req.Name,
			Description: req.Description,
			CreatedBy:   callerID(c),
			Role:        string(role),
		})
		if err != nil {
			return err
		}
		return s.changes.ServiceAccountCreated(ctx, q, caller, account)
	})
	if isUniqueViolation(err) {
		abortError(c, http.StatusConflict, "conflict", "a service account with this name already exists")
		return
	}
	if err != nil {
		s.internalError(c, "create service account", err)
		return
	}
	c.JSON(http.StatusCreated, newServiceAccountJSON(account, dbsqlc.ListServiceAccountPresenceRow{}))
}

type serviceAccountPatch struct {
	name, description *string
	role              *Role
	takesRuns         *bool
	takesA2A          *bool
}

func (s *Service) applyServiceAccountUpdate(ctx context.Context, caller Principal, id pgtype.UUID, patch serviceAccountPatch) (account dbsqlc.ServiceAccount, err error) {
	err = s.inTx(ctx, func(q *dbsqlc.Queries) error {
		before, err := q.GetServiceAccount(ctx, id)
		if err != nil {
			return err
		}
		if before.Provisioned {
			return errProvisioned
		}
		if patch.role != nil && *patch.role == RoleSuperuser && before.Role != string(RoleSuperuser) {
			held, err := q.HasUsableServiceAccountKey(ctx, id)
			if err != nil {
				return err
			}
			if held {
				return errKeysOutlive
			}
		}
		params := dbsqlc.UpdateServiceAccountParams{ID: id}
		if patch.name != nil {
			params.Name = pgtype.Text{String: *patch.name, Valid: true}
		}
		if patch.description != nil {
			params.Description = pgtype.Text{String: *patch.description, Valid: true}
		}
		if patch.role != nil {
			params.Role = pgtype.Text{String: string(*patch.role), Valid: true}
		}
		if patch.takesRuns != nil {
			params.TakesRuns = pgtype.Bool{Bool: *patch.takesRuns, Valid: true}
		}
		if patch.takesA2A != nil {
			params.TakesA2aTasks = pgtype.Bool{Bool: *patch.takesA2A, Valid: true}
		}
		if account, err = q.UpdateServiceAccount(ctx, params); err != nil {
			return err
		}
		return s.changes.ServiceAccountUpdated(ctx, q, caller, before, account)
	})
	return account, err
}

func (s *Service) respondServiceAccount(c *gin.Context, status int, account dbsqlc.ServiceAccount) {
	rows, err := s.queries.ListServiceAccountPresence(c.Request.Context(), []pgtype.UUID{account.ID})
	if err != nil {
		s.internalError(c, "read service account presence", err)
		return
	}
	c.JSON(status, newServiceAccountJSON(account, presenceByAccount(rows)[account.ID]))
}

func (s *Service) getServiceAccount(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	account, err := s.queries.GetServiceAccount(c.Request.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		abortError(c, http.StatusNotFound, "not_found", "service account not found")
		return
	}
	if err != nil {
		s.internalError(c, "get service account", err)
		return
	}
	s.respondServiceAccount(c, http.StatusOK, account)
}

func decodeServiceAccountPatch(c *gin.Context) (serviceAccountPatch, bool) {
	var req struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Role        *string `json:"role"`
		TakesRuns   *bool   `json:"takes_runs"`
		TakesA2A    *bool   `json:"takes_a2a_tasks"`
	}
	if !decodeBody(c, &req) {
		return serviceAccountPatch{}, false
	}
	if req.Name == nil && req.Description == nil && req.Role == nil && req.TakesRuns == nil && req.TakesA2A == nil {
		abortError(c, http.StatusBadRequest, "invalid_request", "send at least one of name, description, role, takes_runs and takes_a2a_tasks")
		return serviceAccountPatch{}, false
	}
	if req.Name != nil && !ValidServiceAccountName(*req.Name) {
		abortError(c, http.StatusBadRequest, "invalid_request", ServiceAccountNameMessage)
		return serviceAccountPatch{}, false
	}
	if req.Description != nil && !validDescription(*req.Description) {
		abortError(c, http.StatusBadRequest, "invalid_request", descriptionMessage)
		return serviceAccountPatch{}, false
	}
	patch := serviceAccountPatch{name: req.Name, description: req.Description, takesRuns: req.TakesRuns, takesA2A: req.TakesA2A}
	if req.Role != nil {
		parsed, ok := ParseAnyRole(*req.Role)
		if !ok {
			abortError(c, http.StatusBadRequest, "invalid_request", InvalidRoleMessage)
			return serviceAccountPatch{}, false
		}
		if grantsBeyondCaller(c, parsed) {
			return serviceAccountPatch{}, false
		}
		patch.role = &parsed
	}
	return patch, true
}

func (s *Service) updateServiceAccount(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	patch, ok := decodeServiceAccountPatch(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	caller, _ := FromContext(ctx)
	account, err := s.applyServiceAccountUpdate(ctx, caller, id, patch)
	switch {
	case errors.Is(err, errProvisioned):
		abortError(c, http.StatusConflict, "provisioned", provisionedMessage)
		return
	case errors.Is(err, errKeysOutlive):
		abortError(c, http.StatusConflict, "has_keys", "this account has keys in use, and each would become a Superuser key; revoke them first, or create a new account for the Superuser role")
		return
	case errors.Is(err, pgx.ErrNoRows):
		abortError(c, http.StatusNotFound, "not_found", "service account not found")
		return
	case isUniqueViolation(err):
		abortError(c, http.StatusConflict, "conflict", "a service account with this name already exists")
		return
	case err != nil:
		s.internalError(c, "update service account", err)
		return
	}
	target := []any{slog.String("actor_id", caller.ID), slog.String("target_kind", string(KindServiceAccount)), slog.String("target_id", account.ID.String())}
	if patch.role != nil {
		s.logger.InfoContext(ctx, "role changed", append(target, slog.String("role", account.Role))...)
	}
	s.logger.InfoContext(ctx, "service account changed", append(target, slog.String("role", account.Role), slog.Bool("takes_runs", account.TakesRuns), slog.Bool("takes_a2a_tasks", account.TakesA2aTasks))...)
	s.respondServiceAccount(c, http.StatusOK, account)
}

type serviceAccountListJSON struct {
	Items []serviceAccountJSON `json:"items"`
	paging.Page
}

type keyListJSON struct {
	Items []keyJSON `json:"items"`
	paging.Page
}

func pageWindow(c *gin.Context) (paging.Window, bool) {
	req, err := paging.Parse(c.Request.URL.Query(), paging.MaxLimit, paging.MaxLimit)
	if err == nil {
		var window paging.Window
		if window, err = paging.WindowOf(req); err == nil {
			return window, true
		}
	}
	abortError(c, http.StatusBadRequest, "invalid_request", err.Error())
	return paging.Window{}, false
}

func (s *Service) listServiceAccounts(c *gin.Context) {
	window, ok := pageWindow(c)
	if !ok {
		return
	}
	lim, offset := db.LimitOffset(window)
	accounts, err := s.queries.ListServiceAccounts(c.Request.Context(), dbsqlc.ListServiceAccountsParams{Lim: lim, RowOffset: offset})
	if err != nil {
		s.internalError(c, "list service accounts", err)
		return
	}
	total, err := s.queries.CountServiceAccounts(c.Request.Context())
	if err != nil {
		s.internalError(c, "count service accounts", err)
		return
	}
	ids := make([]pgtype.UUID, len(accounts))
	for i, a := range accounts {
		ids[i] = a.ID
	}
	rows, err := s.queries.ListServiceAccountPresence(c.Request.Context(), ids)
	if err != nil {
		s.internalError(c, "list service account presence", err)
		return
	}
	seen := presenceByAccount(rows)
	items := make([]serviceAccountJSON, 0, len(accounts))
	for _, a := range accounts {
		items = append(items, newServiceAccountJSON(a, seen[a.ID]))
	}
	c.JSON(http.StatusOK, serviceAccountListJSON{Items: items, Page: window.Page(int(total))})
}

func (s *Service) createKey(c *gin.Context) {
	accountID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	name, expiresAt, ok := decodeKeyRequest(c)
	if !ok {
		return
	}
	token, hash, err := opaquetoken.New(opaquetoken.ServiceAccountKeyPrefix)
	if err != nil {
		s.internalError(c, "generate key", err)
		return
	}
	ctx := c.Request.Context()
	caller, _ := FromContext(ctx)
	var row dbsqlc.CreateServiceAccountKeyRow
	err = s.inTx(ctx, func(q *dbsqlc.Queries) error {
		account, err := q.GetServiceAccount(ctx, accountID)
		if err != nil {
			return err
		}
		if account.Provisioned {
			return errProvisioned
		}
		if row, err = q.CreateServiceAccountKey(ctx, dbsqlc.CreateServiceAccountKeyParams{
			ServiceAccountID: accountID,
			Name:             name,
			DisplayPrefix:    token[:displayPrefixLength],
			TokenHash:        hash,
			CreatedBy:        callerID(c),
			ExpiresAt:        expiresAt,
		}); err != nil {
			return err
		}
		return s.changes.KeyCreated(ctx, q, caller, account, row)
	})
	if errors.Is(err, errProvisioned) {
		abortError(c, http.StatusConflict, "provisioned", provisionedMessage)
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		abortError(c, http.StatusNotFound, "not_found", "service account not found")
		return
	}
	if err != nil {
		s.internalError(c, "create key", err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"key": newKeyJSON(row, time.Now()), "token": token})
}

func validKeyName(name string) bool {
	n := utf8.RuneCountInString(name)
	return n >= 1 && n <= maxKeyNameLength && !hasControlChars(name)
}

const (
	keyNameMessage   = "name must be 1 to 64 characters without control characters"
	keyExpiryMessage = "expires_at must be in the future and within 366 days"
)

func validKeyExpiry(at time.Time) bool {
	now := time.Now()
	return at.After(now) && !at.After(now.Add(maxKeyLifetime))
}

func decodeKeyRequest(c *gin.Context) (string, pgtype.Timestamptz, bool) {
	var req struct {
		Name      string     `json:"name"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if !decodeBody(c, &req) {
		return "", pgtype.Timestamptz{}, false
	}
	if !validKeyName(req.Name) {
		abortError(c, http.StatusBadRequest, "invalid_request", keyNameMessage)
		return "", pgtype.Timestamptz{}, false
	}
	if req.ExpiresAt == nil {
		return req.Name, pgtype.Timestamptz{}, true
	}
	if !validKeyExpiry(*req.ExpiresAt) {
		abortError(c, http.StatusBadRequest, "invalid_request", keyExpiryMessage)
		return "", pgtype.Timestamptz{}, false
	}
	return req.Name, pgtype.Timestamptz{Time: *req.ExpiresAt, Valid: true}, true
}

func decodeKeyUpdate(c *gin.Context, accountID, keyID pgtype.UUID) (dbsqlc.UpdateServiceAccountKeyParams, bool) {
	var req struct {
		Name      *string         `json:"name"`
		ExpiresAt json.RawMessage `json:"expires_at"`
	}
	if !decodeBody(c, &req) {
		return dbsqlc.UpdateServiceAccountKeyParams{}, false
	}
	if req.Name == nil && req.ExpiresAt == nil {
		abortError(c, http.StatusBadRequest, "invalid_request", "send at least one of name and expires_at")
		return dbsqlc.UpdateServiceAccountKeyParams{}, false
	}
	params := dbsqlc.UpdateServiceAccountKeyParams{ID: keyID, ServiceAccountID: accountID}
	if req.Name != nil {
		if !validKeyName(*req.Name) {
			abortError(c, http.StatusBadRequest, "invalid_request", keyNameMessage)
			return params, false
		}
		params.Name = pgtype.Text{String: *req.Name, Valid: true}
	}
	if req.ExpiresAt != nil {
		params.SetExpiresAt = true
		var at *time.Time
		if err := json.Unmarshal(req.ExpiresAt, &at); err != nil || at != nil && !validKeyExpiry(*at) {
			abortError(c, http.StatusBadRequest, "invalid_request", keyExpiryMessage+", or null for no expiry")
			return params, false
		}
		if at != nil {
			params.ExpiresAt = pgtype.Timestamptz{Time: *at, Valid: true}
		}
	}
	return params, true
}

func (s *Service) applyKeyUpdate(ctx context.Context, caller Principal, params dbsqlc.UpdateServiceAccountKeyParams) (dbsqlc.CreateServiceAccountKeyRow, error) {
	var after dbsqlc.CreateServiceAccountKeyRow
	err := s.inTx(ctx, func(q *dbsqlc.Queries) error {
		account, err := q.GetServiceAccount(ctx, params.ServiceAccountID)
		if err != nil {
			return err
		}
		if account.Provisioned {
			return errProvisioned
		}
		before, err := q.GetServiceAccountKeyForUpdate(ctx, dbsqlc.GetServiceAccountKeyForUpdateParams{ID: params.ID, ServiceAccountID: params.ServiceAccountID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errKeyNotFound
		}
		if err != nil {
			return err
		}
		if before.RevokedAt.Valid {
			return errKeyRevoked
		}
		updated, err := q.UpdateServiceAccountKey(ctx, params)
		if err != nil {
			return err
		}
		after = dbsqlc.CreateServiceAccountKeyRow(updated)
		return s.changes.KeyUpdated(ctx, q, caller, account, dbsqlc.CreateServiceAccountKeyRow(before), after)
	})
	return after, err
}

func (s *Service) updateKey(c *gin.Context) {
	accountID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	keyID, ok := parseUUIDParam(c, "key_id")
	if !ok {
		return
	}
	params, ok := decodeKeyUpdate(c, accountID, keyID)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	caller, _ := FromContext(ctx)
	after, err := s.applyKeyUpdate(ctx, caller, params)
	switch {
	case errors.Is(err, errProvisioned):
		abortError(c, http.StatusConflict, "provisioned", provisionedMessage)
	case errors.Is(err, errKeyNotFound):
		abortError(c, http.StatusNotFound, "not_found", "key not found")
	case errors.Is(err, errKeyRevoked):
		abortError(c, http.StatusConflict, "key_revoked", "a revoked key cannot be changed")
	case errors.Is(err, pgx.ErrNoRows):
		abortError(c, http.StatusNotFound, "not_found", "service account not found")
	case err != nil:
		s.internalError(c, "update key", err)
	default:
		c.JSON(http.StatusOK, newKeyJSON(after, time.Now()))
	}
}

func (s *Service) listKeys(c *gin.Context) {
	accountID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	window, ok := pageWindow(c)
	if !ok {
		return
	}
	if !s.serviceAccountExists(c, accountID) {
		return
	}
	lim, offset := db.LimitOffset(window)
	rows, err := s.queries.ListServiceAccountKeys(c.Request.Context(), dbsqlc.ListServiceAccountKeysParams{ServiceAccountID: accountID, Lim: lim, RowOffset: offset})
	if err != nil {
		s.internalError(c, "list keys", err)
		return
	}
	total, err := s.queries.CountServiceAccountKeys(c.Request.Context(), accountID)
	if err != nil {
		s.internalError(c, "count keys", err)
		return
	}
	now := time.Now()
	items := make([]keyJSON, 0, len(rows))
	for _, r := range rows {
		items = append(items, newKeyJSON(dbsqlc.CreateServiceAccountKeyRow(r), now))
	}
	c.JSON(http.StatusOK, keyListJSON{Items: items, Page: window.Page(int(total))})
}

func (s *Service) revokeKey(c *gin.Context) {
	accountID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	keyID, ok := parseUUIDParam(c, "key_id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	caller, _ := FromContext(ctx)
	err := s.inTx(ctx, func(q *dbsqlc.Queries) error {
		account, err := q.GetServiceAccount(ctx, accountID)
		if err != nil {
			return err
		}
		if account.Provisioned {
			return errProvisioned
		}
		revoked, err := q.RevokeServiceAccountKey(ctx, dbsqlc.RevokeServiceAccountKeyParams{ID: keyID, ServiceAccountID: accountID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errKeyNotFound
		}
		if err != nil || !revoked.NewlyRevoked {
			return err
		}
		return s.changes.KeyRevoked(ctx, q, caller, account, keyID, revoked.Name)
	})
	switch {
	case errors.Is(err, errProvisioned):
		abortError(c, http.StatusConflict, "provisioned", provisionedMessage)
	case errors.Is(err, errKeyNotFound):
		abortError(c, http.StatusNotFound, "not_found", "key not found")
	case errors.Is(err, pgx.ErrNoRows):
		abortError(c, http.StatusNotFound, "not_found", "service account not found")
	case err != nil:
		s.internalError(c, "revoke key", err)
	default:
		c.Status(http.StatusNoContent)
	}
}

func (s *Service) serviceAccountExists(c *gin.Context, id pgtype.UUID) bool {
	_, err := s.queries.GetServiceAccount(c.Request.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		abortError(c, http.StatusNotFound, "not_found", "service account not found")
		return false
	}
	if err != nil {
		s.internalError(c, "get service account", err)
		return false
	}
	return true
}

func (s *Service) internalError(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, s.logger, action, err) {
		return
	}
	principal, _ := FromContext(c.Request.Context())
	s.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err,
		slog.String("principal_kind", string(principal.Kind)), slog.String("principal_id", principal.ID))...)
	abortError(c, http.StatusInternalServerError, "internal", "internal error")
}

func decodeBody(c *gin.Context, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		abortError(c, http.StatusBadRequest, "invalid_request", "request body must be valid JSON with known fields")
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		abortError(c, http.StatusBadRequest, "invalid_request", "request body must be a single JSON object")
		return false
	}
	return true
}

func parseRoleField(raw *string) (Role, bool) {
	if raw == nil {
		return "", false
	}
	return ParseAnyRole(*raw)
}

func hasControlChars(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

func parseUUIDParam(c *gin.Context, name string) (pgtype.UUID, bool) {
	id, err := db.ParseUUID(c.Param(name))
	if err != nil {
		abortError(c, http.StatusBadRequest, "invalid_request", name+" must be a UUID")
		return pgtype.UUID{}, false
	}
	return id, true
}

func callerID(c *gin.Context) pgtype.UUID {
	var id pgtype.UUID
	if p, ok := FromContext(c.Request.Context()); ok {
		_ = id.Scan(p.ID)
	}
	return id
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation
}

func presenceByAccount(rows []dbsqlc.ListServiceAccountPresenceRow) map[pgtype.UUID]dbsqlc.ListServiceAccountPresenceRow {
	out := make(map[pgtype.UUID]dbsqlc.ListServiceAccountPresenceRow, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out
}

func newServiceAccountJSON(a dbsqlc.ServiceAccount, seen dbsqlc.ListServiceAccountPresenceRow) serviceAccountJSON {
	return serviceAccountJSON{
		ID:          a.ID.String(),
		Name:        a.Name,
		Description: a.Description,
		CreatedBy:   uuidString(a.CreatedBy),
		CreatedAt:   formatTime(a.CreatedAt.Time),
		Role:        Role(a.Role),
		Provisioned: a.Provisioned,
		TakesRuns:   a.TakesRuns,
		TakesA2A:    a.TakesA2aTasks,
		Presence:    string(presence.Of(seen.WorkerSeenAt.Time, seen.WorkerSeenAt.Valid, seen.WorkerWorking, seen.CheckedAt.Time)),
		LastSeenAt:  optionalTime(seen.WorkerSeenAt),
	}
}

func newKeyJSON(k dbsqlc.CreateServiceAccountKeyRow, now time.Time) keyJSON {
	return keyJSON{
		ID:               k.ID.String(),
		ServiceAccountID: k.ServiceAccountID.String(),
		Name:             k.Name,
		DisplayPrefix:    k.DisplayPrefix,
		CreatedBy:        uuidString(k.CreatedBy),
		CreatedAt:        formatTime(k.CreatedAt.Time),
		ExpiresAt:        optionalTime(k.ExpiresAt),
		LastUsedAt:       optionalTime(k.LastUsedAt),
		RevokedAt:        optionalTime(k.RevokedAt),
		State:            keyState(k.RevokedAt, k.ExpiresAt, now),
	}
}

func uuidString(id pgtype.UUID) *string {
	if !id.Valid {
		return nil
	}
	s := id.String()
	return &s
}

func optionalTime(t pgtype.Timestamptz) *string {
	if !t.Valid {
		return nil
	}
	s := formatTime(t.Time)
	return &s
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func (s *Service) TakesA2ATasks(ctx context.Context, accountID string) (bool, error) {
	id, err := db.ParseUUID(accountID)
	if err != nil {
		return false, nil
	}
	account, err := s.queries.GetServiceAccount(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read service account: %w", err)
	}
	return account.TakesA2aTasks, nil
}
