package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/runsession"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	serverName       = "observebase"
	maxBodyBytes     = 8 << 20
	maxInFlight      = 8
	maxTotalInFlight = 32
	internalErrorMsg = "internal error"
)

type Credential struct {
	Principal auth.Principal
	OAuth     bool
	Client    string
	Claimer   *claims.Claimer
	Run       *revisions.Request
	Agent     audit.Agent
	Loopback  bool
	ClaimOnly bool
	Mode      grantmode.Mode
	Workspace *workspace.Workspace
}

type Authenticator interface {
	Authenticate(ctx context.Context, header string) (Credential, bool, error)
}

type RunSessions interface {
	Scope(ctx context.Context, req revisions.Request) (tools.Run, error)
	Call(ctx context.Context, req revisions.Request, call runsession.Call, dispatch func(context.Context) (tools.Result, error)) (runsession.Answer, error)
}

type Options struct {
	PublicURL           *url.URL
	ResourceMetadataURL func(context.Context) string
	Version             string
	Logger              *slog.Logger
	Runs                RunSessions
	PanelApp            []byte
	On                  func(context.Context) bool
	OnAnywhere          func(context.Context) bool
}

type registeredClientKey struct{}

func withRegisteredClient(ctx context.Context) context.Context {
	return context.WithValue(ctx, registeredClientKey{}, true)
}

func hasRegisteredClient(ctx context.Context) bool {
	registered, _ := ctx.Value(registeredClientKey{}).(bool)
	return registered
}

type handler struct {
	call        func(ctx context.Context, name string, input json.RawMessage) (tools.Result, error)
	callClaim   func(ctx context.Context, name string, input json.RawMessage) (tools.Result, error)
	claimTools  map[string]bool
	authn       Authenticator
	logger      *slog.Logger
	origin      *url.URL
	metadataURL func(context.Context) string
	transport   http.Handler
	slots       slots
	running     runningCalls
	types       func(context.Context) []spec.DatasourceType

	refusedClaims  *audit.Repeats
	panelBuilt     bool
	on             func(context.Context) bool
	onAnywhere     func(context.Context) bool
	runs           RunSessions
	runTransports  map[runShape]http.Handler
	claimTransport http.Handler
}

func NewHandler(reg *tools.Registry, authn Authenticator, opts Options) http.Handler {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	h := &handler{call: reg.Call, callClaim: reg.CallClaim, claimTools: claimToolNames(reg.List()), refusedClaims: audit.NewRepeats(), authn: authn, logger: logger, origin: opts.PublicURL, metadataURL: opts.ResourceMetadataURL, slots: slots{held: map[string]int{}}, running: runningCalls{calls: map[*runningCall]struct{}{}}, types: reg.DatasourceTypes, on: opts.On, onAnywhere: opts.OnAnywhere, runs: opts.Runs, panelBuilt: len(opts.PanelApp) > 0}
	panel := opts.PanelApp
	serverOptions := []mcpserver.ServerOption{
		mcpserver.WithToolCapabilities(false),
		mcpserver.WithPromptCapabilities(false),
		mcpserver.WithRecovery(),
		mcpserver.WithToolFilter(listableUserTools(reg.List())),
		mcpserver.WithToolFilter(withoutSwitchedOffTools(reg)),
		mcpserver.WithToolFilter(withPanelUI(panel)),
		mcpserver.WithInstructions(reg.ServerInstructions()),
	}
	if len(panel) > 0 {
		serverOptions = append(serverOptions, mcpserver.WithResourceCapabilities(false, false))
	}
	srv := mcpserver.NewMCPServer(serverName, opts.Version, serverOptions...)
	if len(panel) > 0 {
		srv.AddResource(panelResourceFor(panel))
	}
	for _, t := range reg.List() {
		if t.AgentOnly {
			continue
		}
		srv.AddTool(toolFor(t), h.callTool(t.Name))
	}
	srv.AddPrompt(observebasePrompt(), h.observebasePromptHandler())
	srv.AddPrompt(investigatePrompt(), h.investigatePromptHandler())
	h.transport = h.newTransport(srv)
	claim := mcpserver.NewMCPServer(serverName, opts.Version,
		mcpserver.WithToolCapabilities(false),
		mcpserver.WithRecovery())
	for _, t := range reg.List() {
		if t.Claim {
			claim.AddTool(toolFor(t), h.callClaimTool(t.Name))
		}
	}
	h.claimTransport = h.newTransport(claim)
	h.runTransports = map[runShape]http.Handler{}
	for _, mode := range []tools.Mode{tools.ModeCreate, tools.ModeRevise, tools.ModeInvestigate, tools.ModeSuggest} {
		for _, shape := range []runShape{{mode, false}, {mode, true}} {
			run := mcpserver.NewMCPServer(serverName, opts.Version,
				mcpserver.WithToolCapabilities(false),
				mcpserver.WithRecovery(),
				mcpserver.WithToolFilter(listableRunTools(reg.List())),
				mcpserver.WithToolFilter(withoutSwitchedOffTools(reg)))
			for _, t := range reg.List() {
				if shape.mayOffer(t) {
					run.AddTool(toolFor(t.ForRun(mode, shape.investigation)), h.callRunTool(t.Name))
				}
			}
			h.runTransports[shape] = h.newTransport(run)
		}
	}
	return h
}

type runShape struct {
	mode          tools.Mode
	investigation bool
}

func (s runShape) mayOffer(t tools.Tool) bool {
	return t.OfferedIn(s.mode) || t.AlsoInChats && !s.investigation
}

func listableUserTools(all []tools.Tool) mcpserver.ToolFilterFunc {
	userOnly := map[string]bool{}
	for _, t := range all {
		if t.UserOnly {
			userOnly[t.Name] = true
		}
	}
	return func(ctx context.Context, listed []mcplib.Tool) []mcplib.Tool {
		if p, ok := auth.FromContext(ctx); len(listed) == 1 || !ok || p.Kind == auth.KindUser {
			return listed
		}
		return slices.DeleteFunc(slices.Clone(listed), func(t mcplib.Tool) bool { return userOnly[t.Name] })
	}
}

func withoutSwitchedOffTools(reg *tools.Registry) mcpserver.ToolFilterFunc {
	return func(ctx context.Context, listed []mcplib.Tool) []mcplib.Tool {
		if len(listed) == 1 {
			return listed
		}
		off := reg.SwitchedOff(ctx)
		return slices.DeleteFunc(slices.Clone(listed), func(t mcplib.Tool) bool { return off[t.Name] })
	}
}

func listableRunTools(all []tools.Tool) mcpserver.ToolFilterFunc {
	byName := map[string]tools.Tool{}
	for _, t := range all {
		byName[t.Name] = t
	}
	return func(ctx context.Context, listed []mcplib.Tool) []mcplib.Tool {
		p, ok := auth.FromContext(ctx)
		if len(listed) == 1 || !ok {
			return listed
		}
		run, _ := tools.RunFrom(ctx)
		return slices.DeleteFunc(slices.Clone(listed), func(listed mcplib.Tool) bool {
			t := byName[listed.Name]
			return (t.UserOnly && p.Kind != auth.KindUser) || (!t.Answers && !p.Role.AtLeast(t.MinRole)) || !t.OfferedInRun(run)
		})
	}
}

func (h *handler) newTransport(srv *mcpserver.MCPServer) http.Handler {
	return mcpserver.NewStreamableHTTPServer(srv,
		mcpserver.WithStateLess(true),
		mcpserver.WithDisableStreaming(true),
		mcpserver.WithDisableLocalhostProtection(true),
		mcpserver.WithMaxRequestBodyBytes(maxBodyBytes),
		mcpserver.WithStreamableHTTPLogger(h.logger),
		mcpserver.WithHTTPContextFunc(func(ctx context.Context, r *http.Request) context.Context {
			ctx = origin.With(ctx, origin.From(r.Context()))
			ctx = grantmode.With(ctx, grantmode.From(r.Context()))
			if hasRegisteredClient(r.Context()) {
				ctx = withRegisteredClient(ctx)
			}
			if tools.AppsHost(r.Context()) {
				ctx = tools.WithAppsHost(ctx)
			}
			if c, ok := claims.ClaimerFrom(r.Context()); ok {
				ctx = claims.WithClaimer(ctx, c)
			}
			if run, ok := tools.RunFrom(r.Context()); ok {
				ctx = tools.WithRun(ctx, run)
			}
			if req, ok := runRequestFrom(r.Context()); ok {
				ctx = withRunRequest(ctx, req)
			}
			if p, ok := auth.FromContext(r.Context()); ok {
				return auth.WithPrincipal(ctx, p)
			}
			return ctx
		}))
}

func toolFor(t tools.Tool) mcplib.Tool {
	tool := mcplib.NewToolWithRawSchema(t.Name, t.Description, t.InputSchema)
	tool.RawOutputSchema = t.OutputSchema
	tool.Annotations.ReadOnlyHint = mcplib.ToBoolPtr(t.ReadOnly)
	if !t.ReadOnly {
		tool.Annotations.DestructiveHint = mcplib.ToBoolPtr(t.Destructive)
	}
	return tool
}

type callKind int

const (
	callOutsideRun callKind = iota
	callInsideRun
	callClaimOnly
)

func (h *handler) callTool(name string) mcpserver.ToolHandlerFunc {
	return h.invoke(name, callOutsideRun)
}

func (h *handler) callClaimTool(name string) mcpserver.ToolHandlerFunc {
	return h.invoke(name, callClaimOnly)
}

func (h *handler) invoke(name string, kind callKind) mcpserver.ToolHandlerFunc {
	inRun := kind == callInsideRun
	return func(ctx context.Context, req mcplib.CallToolRequest) (result *mcplib.CallToolResult, _ error) {
		defer func() {
			if p := recover(); p != nil {
				h.logger.ErrorContext(ctx, "mcp tool call panicked",
					slog.String("tool", name),
					slog.String("panic_type", fmt.Sprintf("%T", p)))
				result = mcplib.NewToolResultError(internalErrorMsg)
			}
		}()
		ctx, end := h.running.start(ctx)
		defer end()
		start := time.Now()
		principal, ok := auth.FromContext(ctx)
		if !ok && kind == callClaimOnly {
			principal, ok = claimerAsCaller(ctx)
		}
		if !ok {
			h.logger.ErrorContext(ctx, "mcp tool call without principal", slog.String("tool", name))
			return mcplib.NewToolResultError(internalErrorMsg), nil
		}
		if _, scoped := tools.RunFrom(ctx); inRun && !scoped {
			h.logger.ErrorContext(ctx, "mcp run tool call without run scope", slog.String("tool", name))
			return mcplib.NewToolResultError(internalErrorMsg), nil
		}
		input, err := rawInput(req.GetRawArguments())
		if err != nil {
			h.logger.ErrorContext(ctx, "mcp tool arguments not encodable", h.failureAttrs(ctx, name, principal, "invalid_arguments", err)...)
			return mcplib.NewToolResultError(internalErrorMsg), nil
		}
		if !inRun {
			ctx = origin.With(ctx, clientOrigin(ctx, req))
		}
		audit.BeginCall(ctx, name)
		answer, err := h.answerFor(ctx, name, input, req, kind)
		h.recordToolCall(ctx, name, kind, time.Since(start), answer, err)
		if err != nil {
			if ctx.Err() != nil {
				h.logger.InfoContext(ctx, "mcp tool call canceled by client", h.failureAttrs(ctx, name, principal, "canceled", err)...)
				return mcplib.NewToolResultError(internalErrorMsg), nil
			}
			if errors.Is(err, errResultNotEncodable) {
				h.logger.ErrorContext(ctx, "mcp tool result not encodable", h.failureAttrs(ctx, name, principal, "result_not_encodable", err)...)
				return mcplib.NewToolResultError(internalErrorMsg), nil
			}
			h.logger.ErrorContext(ctx, "mcp tool call failed", h.failureAttrs(ctx, name, principal, tools.FailureCode(err), err)...)
			return mcplib.NewToolResultError(internalErrorMsg), nil
		}
		h.logger.InfoContext(ctx, "mcp tool call", append([]any{
			slog.String("tool", name),
			slog.String("principal_kind", string(principal.Kind)),
			slog.String("principal_id", principal.ID),
			slog.Bool("is_error", answer.IsError),
			slog.Duration("duration", time.Since(start))}, runAttrs(ctx)...)...)
		if answer.IsError {
			answer.Content = uniformRefusal(answer.Content)
		}
		out := mcplib.NewToolResultStructured(h.structuredFor(ctx, name, answer), answer.Text())
		out.IsError = answer.IsError
		if inRun {
			out.Meta = mcplib.NewMetaFromMap(map[string]any{runMetaKey: answer.Meta})
		}
		return out, nil
	}
}

func (h *handler) structuredFor(ctx context.Context, name string, answer runsession.Answer) json.RawMessage {
	if name == tools.NameShowPanel && len(answer.App) > 0 && h.panelBuilt && tools.AppsHost(ctx) && !answer.IsError {
		return answer.App
	}
	return json.RawMessage(answer.Content)
}

func clientOrigin(ctx context.Context, req mcplib.CallToolRequest) origin.Origin {
	o := origin.Origin{Kind: origin.MCP, Client: origin.From(ctx).Client}
	if info := req.Params.Meta.ClientInfo(); info != nil && !hasRegisteredClient(ctx) {
		if name := origin.CleanClient(info.Name); name != "" {
			o.Client = name
		}
	}
	return o
}

func (h *handler) answerFor(ctx context.Context, name string, input json.RawMessage, req mcplib.CallToolRequest, kind callKind) (runsession.Answer, error) {
	call := h.call
	if kind == callClaimOnly {
		call = h.callClaim
	}
	dispatch := func(ctx context.Context) (tools.Result, error) { return call(ctx, name, input) }
	if kind == callInsideRun {
		return h.callInRun(ctx, name, input, req, dispatch)
	}
	return h.callOutsideRun(ctx, dispatch)
}

func claimerAsCaller(ctx context.Context) (auth.Principal, bool) {
	claimer, ok := claims.ClaimerFrom(ctx)
	if !ok {
		return auth.Principal{}, false
	}
	return auth.Principal{Kind: auth.PrincipalKind(claimer.Kind), ID: claimer.ID}, true
}

func (h *handler) callOutsideRun(ctx context.Context, dispatch func(context.Context) (tools.Result, error)) (runsession.Answer, error) {
	res, err := dispatch(ctx)
	if err != nil {
		return runsession.Answer{}, err
	}
	body, err := json.Marshal(res.Content)
	if err != nil {
		return runsession.Answer{}, fmt.Errorf("%w: %w", errResultNotEncodable, err)
	}
	return runsession.Answer{Content: body, IsError: res.IsError, App: res.App}, nil
}

func (h *handler) failureAttrs(ctx context.Context, tool string, principal auth.Principal, code string, err error) []any {
	attrs := append([]any{
		slog.String("tool", tool),
		slog.String("principal_kind", string(principal.Kind)),
		slog.String("principal_id", principal.ID),
		slog.String("error_code", code),
	}, runAttrs(ctx)...)
	return append(attrs, logattrs.Safe(err)...)
}

func rawInput(args any) (json.RawMessage, error) {
	switch v := args.(type) {
	case nil:
		return json.RawMessage(`{}`), nil
	case json.RawMessage:
		return v, nil
	default:
		return json.Marshal(v)
	}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	openMCPScope(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	cred, ok := h.credentialOf(w, r)
	if !ok {
		return
	}
	if cred.Workspace != nil {
		r = r.WithContext(workspace.With(r.Context(), *cred.Workspace))
	}
	if h.on != nil && !cred.ofBuiltInAgent() && !h.on(r.Context()) {
		writeNotFound(w)
		return
	}
	attribute(r.Context(), cred)
	if cred.Run != nil {
		h.serveRun(w, r, cred)
		return
	}
	if cred.ClaimOnly && cred.Claimer != nil {
		h.serveClaimOnly(w, r, cred)
		return
	}
	h.servePrincipal(w, r, cred)
}

func (h *handler) credentialOf(w http.ResponseWriter, r *http.Request) (Credential, bool) {
	if !h.originAllowed(r.Header.Get("Origin")) {
		if h.hidden(w, r) {
			return Credential{}, false
		}
		writeError(w, http.StatusForbidden, "forbidden_origin", "origin not allowed")
		return Credential{}, false
	}
	header := r.Header.Get("Authorization")
	if header == "" {
		if h.hidden(w, r) {
			return Credential{}, false
		}
		h.unauthenticated(w, r, "authentication required", false)
		return Credential{}, false
	}
	cred, ok, err := h.authn.Authenticate(r.Context(), header)
	if err != nil {
		if clientgone.Is(r.Context(), err) {
			clientgone.WriteHeader(w, r, h.logger, "resolve bearer key")
			return Credential{}, false
		}
		h.logger.ErrorContext(r.Context(), "resolve bearer key", logattrs.Failure("key_lookup_failed", err)...)
		writeError(w, http.StatusInternalServerError, "internal", internalErrorMsg)
		return Credential{}, false
	}
	if !ok || (cred.Loopback && !isLoopbackPeer(r)) || !ofNamedWorkspace(r.Context(), cred) {
		auth.RejectCredential(r.Context(), header)
		if h.hidden(w, r) {
			return Credential{}, false
		}
		h.unauthenticated(w, r, "invalid credentials", true)
		return Credential{}, false
	}
	return cred, true
}

func (h *handler) hidden(w http.ResponseWriter, r *http.Request) bool {
	if h.onAnywhere == nil || h.onAnywhere(r.Context()) {
		return false
	}
	writeNotFound(w)
	return true
}

func writeNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "not_found", "not found")
}

func (c Credential) ofBuiltInAgent() bool {
	return c.ClaimOnly || c.Run != nil && c.Run.Assignee == revisions.AssignBuiltin
}

func ofNamedWorkspace(ctx context.Context, cred Credential) bool {
	named, ok := workspace.Named(ctx)
	return !ok || cred.Workspace == nil || *cred.Workspace == named.Workspace
}

func (h *handler) servePrincipal(w http.ResponseWriter, r *http.Request, cred Credential) {
	principal := cred.Principal
	client := cred.Client
	if !cred.OAuth {
		client = labelClient(r.Header.Get(mcpserver.HeaderKeySessionID))
	}
	h.serve(w, r, serving{
		key:        principalKey(principal),
		credential: credentialKey(cred, r.Header.Get("Authorization")),
		prepare: func(ctx context.Context) (context.Context, http.Handler, error) {
			ctx = auth.WithPrincipal(ctx, principal)
			ctx = origin.With(ctx, origin.Origin{Kind: origin.MCP, Client: client})
			if cred.OAuth {
				ctx = withRegisteredClient(ctx)
			}
			if h.panelBuilt && parseLabel(r.Header.Get(mcpserver.HeaderKeySessionID)).apps {
				ctx = tools.WithAppsHost(ctx)
			}
			if cred.Mode != "" {
				ctx = grantmode.With(ctx, cred.Mode)
			}
			if cred.Claimer != nil {
				claimer := *cred.Claimer
				if !cred.OAuth {
					claimer.Client = client
				}
				ctx = claims.WithClaimer(ctx, claimer)
			}
			return ctx, h.transport, nil
		},
		labelsClient: !cred.OAuth,
		labelsApps:   true,
	})
}

type serving struct {
	key          string
	credential   string
	prepare      func(ctx context.Context) (context.Context, http.Handler, error)
	labelsClient bool
	labelsApps   bool
}

func (h *handler) announcedApps(body []byte) announcement {
	if !h.panelBuilt {
		return announcement{}
	}
	return announcedApps(body)
}

func (h *handler) serve(w http.ResponseWriter, r *http.Request, s serving) {
	if !h.slots.acquire(s.key) {
		w.Header().Set("Retry-After", "1")
		writeRPCError(w, http.StatusTooManyRequests, rpcServerError, "too_many_requests", "too many concurrent requests")
		return
	}
	defer h.slots.release(s.key)
	ctx, transport, err := s.prepare(r.Context())
	if errors.Is(err, tools.ErrRunEnded) {
		writeError(w, http.StatusConflict, "run_ended", tools.ErrRunEnded.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", internalErrorMsg)
		return
	}
	r = r.Clone(ctx)
	r.Header.Del(mcpserver.HeaderKeySessionID)
	var body []byte
	if r.Body != nil {
		var readErr error
		body, readErr = io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		var tooLarge *http.MaxBytesError
		if errors.As(readErr, &tooLarge) {
			writeRPCError(w, http.StatusRequestEntityTooLarge, mcplib.INVALID_REQUEST, "too_large", "request body is too large")
			return
		}
		if readErr != nil {
			writeRPCError(w, http.StatusBadRequest, mcplib.INVALID_REQUEST, "invalid_request", "could not read request body")
			return
		}
		if isBatch(body) {
			writeRPCError(w, http.StatusBadRequest, mcplib.INVALID_REQUEST, "invalid_request", "JSON-RPC batches are not supported; send one request per POST")
			return
		}
		body = withoutListCursor(body)
		ctx, body = h.takeCancel(ctx, s.credential, body)
		r = r.WithContext(ctx)
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
	}
	if !isClaimPoll(body) {
		if !h.slots.acquireGlobal() {
			w.Header().Set("Retry-After", "1")
			writeRPCError(w, http.StatusServiceUnavailable, rpcServerError, "busy", "server is busy")
			return
		}
		defer h.slots.releaseGlobal()
	}
	announced := h.announcedApps(body)
	if announced.appsPerRequest {
		r = r.WithContext(tools.WithAppsHost(r.Context()))
	}
	client := ""
	if s.labelsClient {
		client = initializeClient(body)
	}
	apps := s.labelsApps && announced.appsOnInitialize
	if client != "" || apps {
		w = &labelWriter{ResponseWriter: w, label: clientLabel(client, apps)}
	}
	transport.ServeHTTP(w, r)
}

type labelWriter struct {
	http.ResponseWriter
	label       string
	wroteHeader bool
}

func (l *labelWriter) WriteHeader(status int) {
	if !l.wroteHeader {
		l.wroteHeader = true
		if status == http.StatusOK {
			l.Header().Set(mcpserver.HeaderKeySessionID, l.label)
		}
	}
	l.ResponseWriter.WriteHeader(status)
}

func (l *labelWriter) Write(p []byte) (int, error) {
	if !l.wroteHeader {
		l.WriteHeader(http.StatusOK)
	}
	return l.ResponseWriter.Write(p)
}

func (l *labelWriter) Flush() {
	if !l.wroteHeader {
		l.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(l.ResponseWriter).Flush()
}

func (l *labelWriter) Unwrap() http.ResponseWriter { return l.ResponseWriter }

func initializeClient(body []byte) string {
	if !bytes.Contains(body, []byte("initialize")) {
		return ""
	}
	var msg struct {
		Method string `json:"method"`
		Params struct {
			ClientInfo struct {
				Name string `json:"name"`
			} `json:"clientInfo"`
		} `json:"params"`
	}
	if json.Unmarshal(body, &msg) != nil || msg.Method != "initialize" {
		return ""
	}
	return origin.CleanClient(msg.Params.ClientInfo.Name)
}

func (h *handler) originAllowed(header string) bool {
	if header == "" {
		return true
	}
	if h.origin == nil {
		return false
	}
	u, err := url.Parse(header)
	if err != nil || u.Path != "" || u.RawQuery != "" || u.User != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, h.origin.Scheme) && canonicalHost(u) == canonicalHost(h.origin)
}

func canonicalHost(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

func (h *handler) unauthenticated(w http.ResponseWriter, r *http.Request, message string, tokenRefused bool) {
	challenge := `Bearer realm="observebase"`
	if h.metadataURL != nil {
		challenge += `, resource_metadata="` + h.metadataURL(r.Context()) + `"`
		if tokenRefused {
			challenge += `, error="invalid_token"`
		}
	}
	w.Header().Set("WWW-Authenticate", challenge)
	writeError(w, http.StatusUnauthorized, "unauthenticated", message)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	body, _ := json.Marshal(map[string]string{"error": message, "code": code})
	_, _ = w.Write(body)
}

const rpcServerError = -32000

func writeRPCError(w http.ResponseWriter, status, rpcCode int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      nil,
		"error":   map[string]any{"code": rpcCode, "message": message, "data": map[string]string{"code": code}},
	})
	_, _ = w.Write(body)
}

func isBatch(body []byte) bool {
	return bytes.HasPrefix(bytes.TrimSpace(body), []byte("["))
}

func withoutListCursor(body []byte) []byte {
	if !bytes.Contains(body, []byte(`"cursor"`)) {
		return body
	}
	var msg map[string]json.RawMessage
	if json.Unmarshal(body, &msg) != nil {
		return body
	}
	var method string
	if json.Unmarshal(msg["method"], &method) != nil || !strings.HasSuffix(method, "/list") {
		return body
	}
	return withoutParam(body, "cursor")
}

func withoutParam(body []byte, name string) []byte {
	var msg, params map[string]json.RawMessage
	if json.Unmarshal(body, &msg) != nil || json.Unmarshal(msg["params"], &params) != nil {
		return body
	}
	delete(params, name)
	msg["params"], _ = json.Marshal(params)
	out, err := json.Marshal(msg)
	if err != nil {
		return body
	}
	return out
}

func principalKey(p auth.Principal) string {
	return string(p.Kind) + ":" + p.ID
}

type slots struct {
	mu     sync.Mutex
	held   map[string]int
	global int
}

func (s *slots) acquire(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held[key] >= maxInFlight {
		return false
	}
	s.held[key]++
	return true
}

func (s *slots) release(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held[key] <= 1 {
		delete(s.held, key)
		return
	}
	s.held[key]--
}

func (s *slots) acquireGlobal() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.global >= maxTotalInFlight {
		return false
	}
	s.global++
	return true
}

func (s *slots) releaseGlobal() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.global--
}
