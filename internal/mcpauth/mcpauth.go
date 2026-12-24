package mcpauth

import (
	"context"
	"encoding/json"
	"log/slog"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/ratelimit"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacepath"
)

type Users interface {
	Principal(ctx context.Context, kind auth.PrincipalKind, id string) (auth.Principal, error)
}

type Config struct {
	PublicURL *url.URL
	Logger    *slog.Logger
	Share     func(total int) int
	Served    *workspace.Served
	On        func(context.Context) bool
	Multi     bool
}

type route struct {
	path    string
	handler http.HandlerFunc
}

type Server struct {
	db       *db.DB
	users    Users
	served   *workspace.Served
	on       func(context.Context) bool
	multi    bool
	logger   *slog.Logger
	issuer   string
	resource string
	routes   []route
	mux      *http.ServeMux
	browser  browserBinding

	registerLimit  ratelimit.Gate
	authorizeLimit ratelimit.Gate
	tokenLimit     ratelimit.Gate
	tokenClient    *ratelimit.Window
	revokeLimit    ratelimit.Gate
}

func New(cfg Config, database *db.DB, users Users) *Server {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		db:             database,
		users:          users,
		served:         cfg.Served,
		on:             cfg.On,
		multi:          cfg.Multi,
		logger:         logger,
		issuer:         strings.TrimSuffix(cfg.PublicURL.String(), "/"),
		resource:       cfg.PublicURL.JoinPath("mcp").String(),
		mux:            http.NewServeMux(),
		browser:        newBrowserBinding(cfg.PublicURL),
		registerLimit:  gate(registerPerAddressPerHour, registerAddressWindow, registerPerMinute, cfg.Share),
		authorizeLimit: gate(authorizePerAddressPerMinute, limitWindow, authorizePerMinute, cfg.Share),
		tokenLimit:     gate(tokenPerAddressPerMinute, limitWindow, tokenPerMinute, cfg.Share),
		tokenClient:    ratelimit.New(tokenPerClientPerMinute, limitWindow, nil),
		revokeLimit:    gate(revokePerAddressPerMinute, limitWindow, revokePerMinute, cfg.Share),
	}
	resourceMetadata := s.protectedResourceMetadata(s.resource)
	s.routes = []route{
		{resourceMetadataPath + "/mcp", resourceMetadata},
		{resourceMetadataPath + workspacepath.Prefix + ":slug/mcp", s.workspaceResourceMetadata},
		{resourceMetadataPath, resourceMetadata},
		{"/.well-known/oauth-authorization-server", s.authorizationServerMetadata},
		{"/oauth/authorize", s.authorize},
		{"/oauth/token", s.token},
		{"/oauth/register", s.register},
		{"/oauth/revoke", s.revoke},
	}
	for _, r := range s.routes {
		s.mux.HandleFunc(muxPattern(r.path), r.handler)
	}
	return s
}

func muxPattern(ginPath string) string {
	segments := strings.Split(ginPath, "/")
	for i, segment := range segments {
		if name, ok := strings.CutPrefix(segment, ":"); ok {
			segments[i] = "{" + name + "}"
		}
	}
	return strings.Join(segments, "/")
}

func gate(perAddress int, addressWindow time.Duration, total int, share func(int) int) ratelimit.Gate {
	return ratelimit.Gate{PerClient: ratelimit.New(perAddress, addressWindow, nil), Total: ratelimit.NewShared(total, limitWindow, share)}
}

func clientAddress(r *http.Request) string {
	if sc, ok := audit.ScopeOf(r.Context()); ok && sc.IP.IsValid() {
		return ratelimit.ClientKey(sc.IP)
	}
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return ratelimit.ClientKey(netip.Addr{})
	}
	return ratelimit.ClientKey(addr.Addr())
}

func (s *Server) Paths() []string {
	paths := make([]string, len(s.routes))
	for i, r := range s.routes {
		paths[i] = r.path
	}
	return paths
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	audit.Update(r.Context(), func(sc *audit.Scope) { sc.Origin.Kind = string(origin.MCP) })
	s.mux.ServeHTTP(w, r)
}

const resourceMetadataPath = "/.well-known/oauth-protected-resource"

func (s *Server) ResourceMetadataURL(ctx context.Context) string {
	if named, ok := workspace.Named(ctx); ok {
		return s.issuer + resourceMetadataPath + named.Base() + "/mcp"
	}
	return s.issuer + resourceMetadataPath + "/mcp"
}

func (s *Server) resourceOf(slug string) string {
	if slug == "" {
		return s.resource
	}
	return s.issuer + workspacepath.Base(slug) + "/mcp"
}

func (s *Server) resourceSlug(raw string) (string, bool) {
	given := canonicalResource(raw)
	if given == canonicalResource(s.resource) {
		return "", true
	}
	rest, ok := strings.CutPrefix(given, canonicalResource(s.issuer)+workspacepath.Prefix)
	if !ok {
		return "", false
	}
	slug, ok := strings.CutSuffix(rest, "/mcp")
	if !ok || !workspacepath.ValidSlug(slug) {
		return "", false
	}
	return slug, true
}

func (s *Server) offeredAtAuthorize(slug string) bool {
	if slug == "" || s.multi {
		return true
	}
	_, served := s.served.BySlug(slug)
	return served
}

type oauthError struct {
	status      int
	code        string
	description string
}

func (e *oauthError) Error() string { return e.code }

var (
	errInvalidGrant  = &oauthError{http.StatusBadRequest, "invalid_grant", "the grant is invalid, expired or already used"}
	errInvalidTarget = &oauthError{http.StatusBadRequest, "invalid_target", "resource must be this server's MCP URL"}
)

func invalidRequest(description string) *oauthError {
	return &oauthError{http.StatusBadRequest, "invalid_request", description}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, action, code string, err error) {
	if clientgone.Is(r.Context(), err) {
		clientgone.WriteHeader(w, r, s.logger, action)
		return
	}
	s.logger.ErrorContext(r.Context(), action, logattrs.Failure(code, err)...)
	writeOAuthError(w, &oauthError{http.StatusInternalServerError, "server_error", "internal error"})
}

func writeOAuthError(w http.ResponseWriter, e *oauthError) {
	noStore(w)
	if e.status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Basic realm="observebase"`)
	}
	writeJSON(w, e.status, map[string]string{"error": e.code, "error_description": e.description})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func setCORS(w http.ResponseWriter, methods string) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", methods)
	h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, MCP-Protocol-Version")
}

func (s *Server) preflightOrMethod(w http.ResponseWriter, r *http.Request) bool {
	setCORS(w, "POST, OPTIONS")
	noStore(w)
	switch r.Method {
	case http.MethodPost:
		return true
	case http.MethodOptions:
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "POST, OPTIONS")
		writeOAuthError(w, &oauthError{http.StatusMethodNotAllowed, "invalid_request", "use POST"})
	}
	return false
}

func tooManyRequests(w http.ResponseWriter, r *http.Request, l *ratelimit.Window) {
	w.Header().Set("Retry-After", strconv.Itoa(l.RetryAfterSeconds(r.Context())))
	writeOAuthError(w, &oauthError{http.StatusTooManyRequests, "temporarily_unavailable", "too many requests"})
}

func readForm(w http.ResponseWriter, r *http.Request) (url.Values, *oauthError) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		return nil, invalidRequest("Content-Type must be application/x-www-form-urlencoded")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		return nil, invalidRequest("the form body is invalid or too large")
	}
	return r.PostForm, nil
}

func single(values url.Values, key string) (string, bool) {
	vs := values[key]
	switch len(vs) {
	case 0:
		return "", true
	case 1:
		return vs[0], true
	}
	return "", false
}

func canonicalEqual(a, b string) bool {
	return canonicalResource(a) == canonicalResource(b)
}

func (s *Server) turnedOn(ctx context.Context) []workspace.Workspace {
	return slices.DeleteFunc(slices.Clone(s.served.ToSearch(ctx)), func(w workspace.Workspace) bool {
		return s.on != nil && !s.on(workspace.With(ctx, w))
	})
}

func inHoldingWorkspace[T any](ctx context.Context, among []workspace.Workspace, try func(context.Context) (T, bool, error)) (T, bool, error) {
	var none T
	for _, w := range among {
		v, held, err := try(workspace.With(ctx, w))
		if err != nil || held {
			return v, held, err
		}
	}
	return none, false, nil
}
