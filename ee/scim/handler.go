package scim

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/pkg/extension"
)

const (
	Path = "/scim/v2"

	listSchema   = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	errorSchema  = "urn:ietf:params:scim:api:messages:2.0:Error"
	configSchema = "urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"
	typeSchema   = "urn:ietf:params:scim:schemas:core:2.0:ResourceType"

	maxBodyBytes  = 1 << 20
	maxOperations = 100
	defaultPage   = 100
)

var (
	errInvalidFilter = &refusal{http.StatusBadRequest, "invalidFilter", "only eq is supported, on id, externalId and the name"}
	errNotFound      = &refusal{http.StatusNotFound, "", "no such resource"}
	errTaken         = &refusal{http.StatusConflict, "uniqueness", "another user has this userName or user ID"}
	errRefused       = &refusal{http.StatusBadRequest, "invalidValue", "the server refuses this user ID or email address; the email domain may not be allowed"}
	errNobody        = &refusal{http.StatusConflict, "", "nobody has signed in yet; the first Admin signs in before users are added"}
	errLastAdmin     = &refusal{http.StatusForbidden, "", "the last Admin cannot be deactivated"}
	errSuperuser     = &refusal{http.StatusForbidden, "", "only a Superuser reactivates a Superuser"}
	errAdmin         = &refusal{http.StatusForbidden, "", "the user ID of an Admin or a Superuser cannot be changed, and one who signed in with a one-time link must sign in with the identity provider first"}
	errGroupTaken    = &refusal{http.StatusConflict, "uniqueness", "a user group with this name already exists; one that was not made with SCIM is never taken over"}
	errTooManyGroups = &refusal{http.StatusForbidden, "", "the server already has as many user groups as it allows"}
	errInternal      = &refusal{http.StatusInternalServerError, "", "internal error"}
)

var actor = extension.Principal{Kind: "service_account", ID: "5c1a0000-0000-4000-8000-7363696d0000", Name: "SCIM", Role: extension.RoleAdmin}

type Handler struct {
	settings *Settings
	issuer   string
	store    store
	core     extension.Provisioning
	groups   extension.UserGroups
	base     string
	logger   *slog.Logger
}

func NewHandler(settings *Settings, issuer string, database *extension.DB, core extension.Provisioning, groups extension.UserGroups, publicURL *url.URL, logger *slog.Logger) *Handler {
	return &Handler{settings: settings, issuer: issuer, store: store{db: database, issuer: issuer}, core: core, groups: groups, base: publicURL.JoinPath(Path).String(), logger: logger}
}

func (h *Handler) Mount() extension.Mount {
	mux := http.NewServeMux()
	for pattern, serve := range map[string]func(*http.Request) (int, any, error){
		"GET /Users":                 h.list,
		"POST /Users":                h.create,
		"GET /Users/{id}":            h.get,
		"PUT /Users/{id}":            h.replace,
		"PATCH /Users/{id}":          h.patch,
		"DELETE /Users/{id}":         h.remove,
		"GET /Groups":                h.listGroups,
		"POST /Groups":               h.createGroup,
		"GET /Groups/{id}":           h.getGroup,
		"PUT /Groups/{id}":           h.replaceGroup,
		"PATCH /Groups/{id}":         h.patchGroup,
		"DELETE /Groups/{id}":        h.removeGroup,
		"GET /ServiceProviderConfig": h.config,
		"GET /ResourceTypes":         h.types,
		"/":                          func(*http.Request) (int, any, error) { return 0, nil, errNotFound },
	} {
		mux.Handle(pattern, h.answer(serve))
	}
	return extension.Mount{Path: Path + "/*rest", Handler: http.StripPrefix(Path, mux)}
}

func (h *Handler) answer(serve func(*http.Request) (int, any, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.authorized(r) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			write(w, http.StatusUnauthorized, errorBody(&refusal{http.StatusUnauthorized, "", "the bearer token is missing or wrong"}))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		status, body, err := serve(r)
		if err != nil {
			refused := h.refusalOf(r.Context(), err)
			status, body = refused.status, errorBody(refused)
		}
		write(w, status, body)
	})
}

func (h *Handler) authorized(r *http.Request) bool {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	given := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return strings.EqualFold(scheme, "Bearer") && subtle.ConstantTimeCompare(given[:], h.settings.token[:]) == 1
}

func (h *Handler) refusalOf(ctx context.Context, err error) *refusal {
	var refused *refusal
	if errors.As(err, &refused) {
		return refused
	}
	for cause, refused := range map[error]*refusal{
		errNameTaken:                 errTaken,
		extension.ErrUserExists:      errTaken,
		extension.ErrIdentityRefused: errRefused,
		extension.ErrNoFirstUser:     errNobody,
		extension.ErrNoUser:          errNotFound,
		extension.ErrLastAdmin:       errLastAdmin,
		extension.ErrSuperuser:       errSuperuser,
		extension.ErrAdminIdentity:   errAdmin,
		extension.ErrNoGroup:         errNotFound,
		extension.ErrGroupExists:     errGroupTaken,
		extension.ErrGroupName:       errInvalidValue,
		extension.ErrTooManyGroups:   errTooManyGroups,
	} {
		if errors.Is(err, cause) {
			return refused
		}
	}
	if ctx.Err() == nil {
		h.logger.ErrorContext(ctx, "SCIM request failed", slog.String("error_code", "scim_failed"))
	}
	return errInternal
}

func write(w http.ResponseWriter, status int, body any) {
	if body == nil {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/scim+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func errorBody(r *refusal) any {
	return struct {
		Schemas  []string `json:"schemas"`
		Status   string   `json:"status"`
		ScimType string   `json:"scimType,omitempty"`
		Detail   string   `json:"detail"`
	}{[]string{errorSchema}, strconv.Itoa(r.status), r.kind, r.detail}
}

func decode(r *http.Request, into any) error {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		var refused *refusal
		if errors.As(err, &refused) {
			return refused
		}
		return errInvalidSyntax
	}
	return nil
}

type metaJSON struct {
	ResourceType string     `json:"resourceType"`
	Location     string     `json:"location"`
	Created      *time.Time `json:"created,omitempty"`
	LastModified *time.Time `json:"lastModified,omitempty"`
}

type userJSON struct {
	Schemas []string `json:"schemas"`
	ID      string   `json:"id"`
	User
	Active bool     `json:"active"`
	Meta   metaJSON `json:"meta"`
}

type listJSON struct {
	Schemas      []string `json:"schemas"`
	TotalResults int      `json:"totalResults"`
	StartIndex   int      `json:"startIndex"`
	ItemsPerPage int      `json:"itemsPerPage"`
	Resources    []any    `json:"Resources"`
}

func listOf(total, start int, resources []any) listJSON {
	return listJSON{[]string{listSchema}, total, start, len(resources), resources}
}

func (h *Handler) userJSON(a account) userJSON {
	out := userJSON{Schemas: []string{userSchema}, ID: a.ID.String(), User: a.User, Active: a.active, Meta: metaJSON{ResourceType: "User", Location: h.base + "/Users/" + a.ID.String()}}
	out.DisplayName = cmp.Or(a.display(), a.UserName)
	if !a.CreatedAt.IsZero() {
		out.Meta.Created, out.Meta.LastModified = &a.CreatedAt, &a.UpdatedAt
	}
	return out
}

func (h *Handler) config(*http.Request) (int, any, error) {
	type supported struct {
		Supported bool `json:"supported"`
	}
	return http.StatusOK, map[string]any{
		"schemas":        []string{configSchema},
		"patch":          supported{true},
		"bulk":           map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":         map[string]any{"supported": true, "maxResults": maxPage},
		"changePassword": supported{},
		"sort":           supported{},
		"etag":           supported{},
		"authenticationSchemes": []map[string]any{{
			"type": "oauthbearertoken", "name": "Bearer token", "description": "The token in the server's settings", "primary": true,
		}},
		"meta": metaJSON{ResourceType: "ServiceProviderConfig", Location: h.base + "/ServiceProviderConfig"},
	}, nil
}

func (h *Handler) types(*http.Request) (int, any, error) {
	kind := func(name, schema string) any {
		return map[string]any{
			"schemas": []string{typeSchema}, "id": name, "name": name, "endpoint": "/" + name + "s", "schema": schema,
			"meta": metaJSON{ResourceType: "ResourceType", Location: h.base + "/ResourceTypes/" + name},
		}
	}
	return http.StatusOK, listOf(2, 1, []any{kind("User", userSchema), kind("Group", groupSchema)}), nil
}

func idOf(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, errNotFound
	}
	return id, nil
}
