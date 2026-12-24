package inbound

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

type Caller struct {
	Principal auth.Principal
	Workspace *workspace.Workspace
	OAuth     bool
}

type Callers interface {
	Authenticate(ctx context.Context, header string) (Caller, bool, error)
	TakesTasks(ctx context.Context, serviceAccountID string) (bool, error)
}

const (
	codeUnauthenticated = "unauthenticated"
	codeNotAllowed      = "a2a_not_allowed"
	codeInternal        = "internal"
	codeAgentOff        = "agent_off"
)

func WhileOn(next http.Handler, on func(context.Context) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !on(r.Context()) {
			writeError(w, http.StatusNotFound, codeAgentOff, "the built-in agent is off on this server")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func Guard(next http.Handler, callers Callers, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		header := r.Header.Get("Authorization")
		if header == "" {
			unauthenticated(w, "authentication required")
			return
		}
		caller, ok, err := callers.Authenticate(r.Context(), header)
		if err != nil {
			failed(w, r, logger, "resolve A2A caller", err)
			return
		}
		if !ok || !ofNamedWorkspace(r.Context(), caller) || caller.Principal.Kind != auth.KindServiceAccount && !caller.OAuth {
			auth.RejectCredential(r.Context(), header)
			unauthenticated(w, "invalid credentials")
			return
		}
		ctx := r.Context()
		if caller.Workspace != nil {
			ctx = workspace.With(ctx, *caller.Workspace)
		}
		if !caller.OAuth {
			takes, err := callers.TakesTasks(ctx, caller.Principal.ID)
			if err != nil {
				failed(w, r, logger, "read the A2A switch", err)
				return
			}
			if !takes {
				writeError(w, http.StatusForbidden, codeNotAllowed, "this service account does not take A2A tasks; an Admin turns on Takes A2A tasks for it")
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(ctx, caller.Principal)))
	})
}

func ofNamedWorkspace(ctx context.Context, caller Caller) bool {
	named, ok := workspace.Named(ctx)
	return !ok || caller.Workspace == nil || *caller.Workspace == named.Workspace
}

func unauthenticated(w http.ResponseWriter, message string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="a2a"`)
	writeError(w, http.StatusUnauthorized, codeUnauthenticated, message)
}

func failed(w http.ResponseWriter, r *http.Request, logger *slog.Logger, what string, err error) {
	if clientgone.Is(r.Context(), err) {
		clientgone.WriteHeader(w, r, logger, what)
		return
	}
	logger.ErrorContext(r.Context(), what, logattrs.Failure("a2a_auth_failed", err)...)
	writeError(w, http.StatusInternalServerError, codeInternal, "internal error")
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message, "code": code})
}
