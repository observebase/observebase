package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/runsession"
)

const (
	claimRunTool = "claim_run"
	turnMetaKey  = "observebase.com/turn"
	callMetaKey  = "observebase.com/call"
	runMetaKey   = "observebase.com/run"
	codeRunKey   = "observebase.com/code_run"
	savedChatKey = "observebase.com/conversation"
)

var (
	errNoRunTransport     = errors.New("no run tools for this run mode")
	errNoRunSessions      = errors.New("run sessions are not configured")
	errResultNotEncodable = errors.New("tool result not encodable")
)

type runShape struct {
	mode          tools.Mode
	investigation bool
	onAlert       bool
}

func (s runShape) mayOffer(t tools.Tool) bool {
	return t.OfferedIn(s.mode) || t.AlsoInChats && !s.investigation
}

type runRequestKey struct{}

func withRunRequest(ctx context.Context, req revisions.Request) context.Context {
	if req.Assignee != revisions.AssignBuiltin {
		ctx = actor.AsConnectedAgent(ctx)
	}
	return context.WithValue(ctx, runRequestKey{}, req)
}

func runRequestFrom(ctx context.Context) (revisions.Request, bool) {
	req, ok := ctx.Value(runRequestKey{}).(revisions.Request)
	return req, ok
}

func runAttrs(ctx context.Context) []any {
	req, ok := runRequestFrom(ctx)
	if !ok {
		return nil
	}
	return []any{slog.String("agent_request_id", req.ID)}
}

func (h *handler) callRunTool(name string) mcpserver.ToolHandlerFunc {
	return h.invoke(name, callInsideRun)
}

func (h *handler) serveRun(w http.ResponseWriter, r *http.Request, cred Credential) {
	req := *cred.Run
	h.serve(w, r, serving{
		key:        "run:" + req.ID,
		credential: credentialKey(cred, r.Header.Get("Authorization")),
		prepare: func(ctx context.Context) (context.Context, http.Handler, error) {
			ctx = auth.WithPrincipal(ctx, cred.Principal)
			ctx = origin.With(ctx, req.WriteOrigin(origin.Origin{Kind: origin.MCP, Client: req.Origin.Client}))
			if cred.Mode != "" {
				ctx = grantmode.With(ctx, cred.Mode)
			}
			if h.runs == nil {
				h.logger.ErrorContext(ctx, "open run session", logattrs.Failure("run_scope_failed", errNoRunSessions, slog.String("agent_request_id", req.ID))...)
				return nil, nil, errNoRunSessions
			}
			scope, err := h.runs.Scope(ctx, req)
			if errors.Is(err, tools.ErrRunEnded) {
				return nil, nil, err
			}
			if err != nil {
				h.logger.ErrorContext(ctx, "open run session", logattrs.Failure("run_scope_failed", err, slog.String("agent_request_id", req.ID))...)
				return nil, nil, err
			}
			transport, ok := h.runTransports[runShape{scope.Mode, scope.Investigation, scope.AlertID != ""}]
			if !ok {
				h.logger.ErrorContext(ctx, "open run session", logattrs.Failure("run_scope_failed", errNoRunTransport, slog.String("agent_request_id", req.ID))...)
				return nil, nil, errNoRunTransport
			}
			return withRunRequest(tools.WithRun(ctx, scope), req), transport, nil
		},
	})
}

var forwardingHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip"}

func isLoopbackPeer(r *http.Request) bool {
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !addr.Addr().Unmap().IsLoopback() {
		return false
	}
	return !slices.ContainsFunc(forwardingHeaders, func(name string) bool { return r.Header.Get(name) != "" })
}

func (h *handler) serveClaimOnly(w http.ResponseWriter, r *http.Request, cred Credential) {
	claimer := *cred.Claimer
	h.serve(w, r, serving{
		key:        "claim:" + string(claimer.Kind),
		credential: credentialKey(cred, r.Header.Get("Authorization")),
		prepare: func(ctx context.Context) (context.Context, http.Handler, error) {
			return claims.WithClaimer(origin.With(ctx, origin.Origin{Kind: origin.MCP}), claimer), h.claimTransport, nil
		},
	})
}

func (h *handler) callInRun(ctx context.Context, name string, input json.RawMessage, req mcplib.CallToolRequest, dispatch func(context.Context) (tools.Result, error)) (runsession.Answer, error) {
	run, ok := runRequestFrom(ctx)
	if !ok || h.runs == nil {
		return runsession.Answer{}, errNoRunSessions
	}
	call := runsession.Call{Name: name, Input: input, Turn: metaOf[runsession.Turn](req, turnMetaKey)}
	if codeRun := metaOf[string](req, codeRunKey); codeRun != nil {
		call.CodeRun = *codeRun
	}
	if run.Assignee == revisions.AssignBuiltin {
		call.Hints = metaOf[runsession.Hints](req, callMetaKey)
	}
	if name == revisions.AskPersonTool {
		asking := tools.Asking{Alone: call.CodeRun == "" && (call.Turn == nil || call.Turn.Calls <= 1)}
		if saved := metaOf[[]byte](req, savedChatKey); saved != nil {
			asking.Conversation = *saved
		}
		ctx = tools.WithAsking(ctx, asking)
	}
	return h.runs.Call(ctx, run, call, dispatch)
}

func metaOf[T any](req mcplib.CallToolRequest, key string) *T {
	if req.Params.Meta == nil {
		return nil
	}
	raw, ok := req.Params.Meta.AdditionalFields[key]
	if !ok {
		return nil
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var v T
	if err := json.Unmarshal(encoded, &v); err != nil {
		return nil
	}
	return &v
}

func isClaimPoll(body []byte) bool {
	if !bytes.Contains(body, []byte(claimRunTool)) {
		return false
	}
	var msg struct {
		Method string `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	return json.Unmarshal(body, &msg) == nil && msg.Method == "tools/call" && msg.Params.Name == claimRunTool
}
