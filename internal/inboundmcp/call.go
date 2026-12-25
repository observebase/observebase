package inboundmcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/queryproxy"
)

const (
	DefaultCallTimeout    = 20 * time.Second
	DefaultCallsInFlight  = 4
	DefaultResultBytes    = 12 << 10
	MaxArgumentBytes      = 8 << 10
	maxOfferedDescription = 200
	maxOfferedArguments   = 8
	maxNamedTools         = 20

	reasonToolError = "tool_error"

	actionCall audit.Action = "mcp_source.call"
)

type Limits struct {
	Timeout     time.Duration
	InFlight    int
	ResultBytes int
}

func (l Limits) filled() Limits {
	if l.Timeout <= 0 {
		l.Timeout = DefaultCallTimeout
	}
	if l.InFlight <= 0 {
		l.InFlight = DefaultCallsInFlight
	}
	if l.ResultBytes <= 0 {
		l.ResultBytes = DefaultResultBytes
	}
	return l
}

type gate struct {
	mu   sync.Mutex
	held map[string]int
}

func (g *gate) acquire(uid string, limit int) (release func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.held[uid] >= limit {
		return nil, false
	}
	if g.held == nil {
		g.held = map[string]int{}
	}
	g.held[uid]++
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			if g.held[uid]--; g.held[uid] == 0 {
				delete(g.held, uid)
			}
		})
	}, true
}

func (s *Service) Offers(ctx context.Context) ([]tools.ContextOffer, error) {
	access, ok := datasource.AccessFrom(ctx)
	if !ok {
		return nil, datasource.ErrNoAccess
	}
	sources, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	return offered(ctx, access, sources, func(uid string) ([]Tool, error) { return s.Tools(ctx, uid) })
}

func offered(ctx context.Context, access datasource.Access, sources []Source, toolsOf func(uid string) ([]Tool, error)) ([]tools.ContextOffer, error) {
	usable := usableIn(ctx)
	var out []tools.ContextOffer
	for _, source := range sources {
		if source.Tools.Approved == 0 || !access.Reads(source.Audience) {
			continue
		}
		stored, err := toolsOf(source.UID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		served := usable.of(stored)
		if len(served) == 0 {
			continue
		}
		datasource.NoteRead(ctx, source.Audience)
		out = append(out, offerOf(source, served))
	}
	return out, nil
}

type usableTool func(Tool) bool

func usableIn(ctx context.Context) usableTool {
	readOnlyRun := tools.InReadOnlyRun(ctx)
	return func(t Tool) bool { return t.State == ToolApproved && (t.Pinned.ReadOnly || !readOnlyRun) }
}

func (usable usableTool) of(stored []Tool) []Tool {
	var out []Tool
	for _, t := range stored {
		if usable(t) {
			out = append(out, t)
		}
	}
	return out
}

func offerOf(source Source, served []Tool) tools.ContextOffer {
	offer := tools.ContextOffer{UID: source.UID, Name: source.Name, Description: source.Description, Host: hostOfURL(source.URL), Unreachable: source.State == StateUnreachable, Failure: source.Failure}
	for _, tool := range served {
		offer.Tools = append(offer.Tools, tools.ContextOfferedTool{Name: tool.Name, Description: firstLine(tool.Pinned.Description), Arguments: argumentsOf(tool.Pinned.InputSchema), ReadOnly: tool.Pinned.ReadOnly})
	}
	return offer
}

func firstLine(description string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(description), "\n")
	return queryproxy.ClipBytes(strings.TrimSpace(line), maxOfferedDescription)
}

func argumentsOf(schema json.RawMessage) string {
	var parsed struct {
		Properties map[string]struct {
			Type any `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if json.Unmarshal(schema, &parsed) != nil || len(parsed.Properties) == 0 {
		return ""
	}
	names := make([]string, 0, len(parsed.Properties))
	for name := range parsed.Properties {
		names = append(names, name)
	}
	requiredFirst := func(name string) int {
		if slices.Contains(parsed.Required, name) {
			return 0
		}
		return 1
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(requiredFirst(a), requiredFirst(b)), strings.Compare(a, b))
	})
	more := len(names) - maxOfferedArguments
	if more > 0 {
		names = names[:maxOfferedArguments]
	}
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = name
		if t, ok := parsed.Properties[name].Type.(string); ok {
			parts[i] += " (" + t
			if slices.Contains(parsed.Required, name) {
				parts[i] += ", required"
			}
			parts[i] += ")"
		} else if slices.Contains(parsed.Required, name) {
			parts[i] += " (required)"
		}
	}
	if more > 0 {
		parts = append(parts, fmt.Sprintf("and %d more", more))
	}
	return strings.Join(parts, ", ")
}

type callAttempt struct {
	uid       string
	tool      string
	row       sourceRow
	known     bool
	arguments map[string]any
	result    tools.ContextResult
}

func (s *Service) Call(ctx context.Context, uid, tool string, arguments json.RawMessage) (tools.ContextResult, error) {
	start := time.Now()
	attempt := callAttempt{uid: uid, tool: tool}
	result, err := s.call(ctx, &attempt, arguments)
	s.recordCall(ctx, attempt, err, time.Since(start))
	result.Arguments = attempt.arguments
	return result, err
}

func (s *Service) call(ctx context.Context, attempt *callAttempt, arguments json.RawMessage) (tools.ContextResult, error) {
	access, ok := datasource.AccessFrom(ctx)
	if !ok {
		return tools.ContextResult{}, datasource.ErrNoAccess
	}
	row, err := s.row(ctx, attempt.uid)
	if errors.Is(err, ErrNotFound) {
		return tools.ContextResult{}, notFound(attempt.uid)
	}
	if err != nil {
		return tools.ContextResult{}, err
	}
	attempt.row, attempt.known = row, true
	rows, err := s.db.Queries().ListMCPSourceTools(ctx, row.ID)
	if err != nil {
		return tools.ContextResult{}, err
	}
	stored := make([]Tool, len(rows))
	for i, r := range rows {
		stored[i] = toolOf(r)
	}
	result, err := s.dispatch(ctx, access, attempt, stored, arguments)
	s.noteReachability(ctx, row, reachabilityOf(err))
	return result, err
}

type reachability struct {
	seen    bool
	failure string
}

func reachabilityOf(err error) reachability {
	var failure *tools.ContextFailure
	switch {
	case err == nil:
		return reachability{seen: true}
	case errors.As(err, &failure) && failure.Code == tools.ContextCodeSourceDown:
		return reachability{seen: true, failure: failure.Reason}
	}
	return reachability{}
}

func (r reachability) changes(row sourceRow) bool {
	return r.seen && row.CheckedAt.Valid && row.Failure.String != r.failure
}

func (s *Service) noteReachability(ctx context.Context, row sourceRow, seen reachability) {
	if !seen.changes(row) {
		return
	}
	err := s.db.Queries().NoteMCPSourceReachability(context.WithoutCancel(ctx), dbsqlc.NoteMCPSourceReachabilityParams{ID: row.ID, Failure: text(seen.failure)})
	if err != nil {
		s.logger.WarnContext(ctx, "MCP source reachability not recorded", logattrs.Failure("mcp_source_reachability_failed", err, slog.String("uid", row.UID))...)
	}
}

func (s *Service) dispatch(ctx context.Context, access datasource.Access, attempt *callAttempt, stored []Tool, arguments json.RawMessage) (tools.ContextResult, error) {
	row := attempt.row
	audience := datasource.Audience(row.Audience)
	if err := readable(access, audience, attempt.uid); err != nil {
		return tools.ContextResult{}, err
	}
	pinned, err := toolToCall(row.UID, stored, attempt.tool, usableIn(ctx))
	if err != nil {
		return tools.ContextResult{}, err
	}
	args, err := argumentsFor(pinned, arguments)
	if err != nil {
		return tools.ContextResult{}, err
	}
	attempt.arguments = loggedArguments(pinned.Pinned.InputSchema, arguments)
	release, ok := s.gate.acquire(row.UID, s.limits.InFlight)
	if !ok {
		return tools.ContextResult{}, &tools.ContextFailure{Code: tools.ContextCodeSourceBusy, Message: fmt.Sprintf("the MCP source %s already has %d calls in flight from this server; wait for them or go on without it", row.UID, s.limits.InFlight)}
	}
	defer release()
	secret, failure, err := s.open(ctx, row)
	if err != nil {
		return tools.ContextResult{}, down(row.UID, FailureKeyLookup, s.limits.Timeout)
	}
	if failure != "" {
		return tools.ContextResult{}, down(row.UID, failure, s.limits.Timeout)
	}
	callCtx, cancel := context.WithTimeout(ctx, s.limits.Timeout)
	defer cancel()
	called, err := s.connector.Call(callCtx, connectTarget(row, secret), attempt.tool, pinned.Pinned.InputSchema, args)
	if ctx.Err() != nil {
		return tools.ContextResult{}, ctx.Err()
	}
	if err != nil {
		return tools.ContextResult{}, down(row.UID, failureCode(err), s.limits.Timeout)
	}
	datasource.NoteRead(ctx, audience)
	text, cut := cutText(called.Text, s.limits.ResultBytes)
	attempt.result = tools.ContextResult{Text: text, Bytes: len(called.Text), Cut: cut, IsError: called.IsError, ReadOnly: pinned.Pinned.ReadOnly}
	return attempt.result, nil
}

func readable(access datasource.Access, audience datasource.Audience, uid string) error {
	if access.Reads(audience) {
		return nil
	}
	if refusal := access.Refusal(audience); errors.Is(refusal, datasource.ErrWithheld) {
		return refusal
	}
	return notFound(uid)
}

func notFound(uid string) error {
	return &tools.ContextFailure{Code: tools.ContextCodeSourceNotFound, Message: fmt.Sprintf("no MCP source %q; call list_mcp_sources", queryproxy.ClipBytes(uid, 80))}
}

func toolToCall(uid string, stored []Tool, name string, usable usableTool) (Tool, error) {
	i := slices.IndexFunc(stored, func(t Tool) bool { return t.Name == name })
	if i < 0 {
		return Tool{}, unknownTool(uid, usable.of(stored), name)
	}
	tool := stored[i]
	if tool.State != ToolApproved {
		return Tool{}, &tools.ContextFailure{Code: tools.ContextCodeToolNotApproved, Message: fmt.Sprintf("the tool %s of %s is not approved: %s", name, uid, notApprovedWording[tool.State](tool))}
	}
	if !usable(tool) {
		return Tool{}, &tools.ContextFailure{Code: tools.ContextCodeReadOnlyRun, Message: fmt.Sprintf("the tool %s of %s may write, because its server does not mark it read-only, and this run may only read. Use a read-only tool from list_mcp_sources, or say in your answer what has to be done so that a person can do it", name, uid)}
	}
	return tool, nil
}

var notApprovedWording = map[ToolState]func(Tool) string{
	ToolOffered: func(Tool) string { return "an Admin has not approved it" },
	ToolChanged: func(Tool) string {
		return "the server describes it differently from what an Admin approved, so it is not served until an Admin approves it again"
	},
	ToolGone:     func(Tool) string { return "the server no longer lists it" },
	ToolRefused:  func(t Tool) string { return "it is refused: " + t.Refusal },
	ToolApproved: func(Tool) string { return "" },
}

func unknownTool(uid string, served []Tool, name string) error {
	message := fmt.Sprintf("the source %s has no approved tool %q", uid, queryproxy.ClipBytes(name, 80))
	approved := make([]string, len(served))
	for i, t := range served {
		approved[i] = t.Name
	}
	if len(approved) > maxNamedTools {
		approved = approved[:maxNamedTools]
	}
	if len(approved) > 0 {
		message += "; approved tools are " + strings.Join(approved, ", ")
	}
	return &tools.ContextFailure{Code: tools.ContextCodeToolNotApproved, Message: message}
}

func argumentsFor(tool Tool, raw json.RawMessage) (map[string]any, error) {
	body := bytes.TrimSpace(raw)
	if len(body) == 0 || bytes.Equal(body, []byte("null")) {
		body = []byte("{}")
	}
	if len(body) > MaxArgumentBytes {
		return nil, &tools.ContextFailure{Code: tools.ContextCodeInvalidArguments, Message: fmt.Sprintf("arguments are over the %d byte limit", MaxArgumentBytes)}
	}
	if err := checkArguments(tool.Pinned.InputSchema, body); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var args map[string]any
	if err := decoder.Decode(&args); err != nil {
		return nil, &tools.ContextFailure{Code: tools.ContextCodeInvalidArguments, Message: "arguments must be a JSON object"}
	}
	return args, nil
}

var downWording = map[string]string{
	FailureNotAllowed:   "its address is not on the outbound domain list",
	FailureUnauthorized: "it refused the stored secret",
	FailureTimeout:      "it did not answer in time",
	FailureNotMCP:       "it did not answer as an MCP server",
	FailureUnreachable:  "it could not be reached",
	FailureNoSecretKey:  "this server cannot read its secret",
	FailureUnreadable:   "this server cannot read its secret",
	FailureKeyLookup:    "this server could not look up its secret key just now; try again shortly",
}

func down(uid, reason string, timeout time.Duration) error {
	why := downWording[reason]
	if why == "" {
		why = "it could not be reached"
	}
	if reason == FailureTimeout {
		why = fmt.Sprintf("it did not answer within %d seconds", int(timeout/time.Second))
	}
	return &tools.ContextFailure{Code: tools.ContextCodeSourceDown, Reason: reason, Message: fmt.Sprintf("the MCP source %s is not available: %s. Say in your answer that it could not be read, and go on without it", uid, why)}
}

func cutText(text string, limit int) (string, bool) {
	escaped := 0
	for at := 0; at < len(text); {
		_, width := utf8.DecodeRuneInString(text[at:])
		escaped += escapedSize(text[at : at+width])
		if escaped > limit {
			return text[:at], true
		}
		at += width
	}
	return text, false
}

func escapedSize(piece string) int {
	encoded, err := json.Marshal(piece)
	if err != nil {
		return len(piece) * 6
	}
	return len(encoded) - 2
}

func (s *Service) recordCall(ctx context.Context, attempt callAttempt, err error, took time.Duration) {
	if recorded := audit.RecordNow(context.WithoutCancel(ctx), callEvent(attempt, err, took)); recorded != nil && !errors.Is(recorded, audit.ErrNotInstalled) {
		s.logger.WarnContext(ctx, "MCP source call not recorded", logattrs.Failure("audit_record_failed", recorded, slog.String("uid", attempt.uid))...)
	}
}

func callEvent(attempt callAttempt, err error, took time.Duration) audit.Event {
	e := audit.Event{Action: actionCall, Outcome: audit.OutcomeSuccess, Duration: took, Target: audit.Target{Kind: targetKind, ID: attempt.uid}}
	data := map[string]any{"tool": queryproxy.ClipBytes(attempt.tool, maxToolNameBytes)}
	if attempt.known {
		e.Target = targetOf(attempt.row)
		data["host"] = hostOfURL(attempt.row.URL)
		if attempt.row.AllowPrivate {
			data["private"] = true
		}
	}
	if len(attempt.arguments) > 0 {
		data["arguments"] = attempt.arguments
	}
	switch {
	case err != nil:
		e.Outcome, e.Reason = outcomeOf(err)
	case attempt.result.IsError:
		e.Outcome, e.Reason = audit.OutcomeFailed, reasonToolError
	}
	if attempt.result.Cut {
		data["truncated"] = true
	}
	e.Data = data
	return e
}

func outcomeOf(err error) (audit.Outcome, string) {
	var failure *tools.ContextFailure
	switch {
	case errors.Is(err, datasource.ErrWithheld):
		return audit.OutcomeDenied, "withheld"
	case errors.As(err, &failure):
		reason := failure.Reason
		if reason == "" {
			reason = failure.Code
		}
		if failure.Code == tools.ContextCodeSourceNotFound {
			return audit.OutcomeDenied, reason
		}
		return audit.OutcomeFailed, reason
	}
	return audit.OutcomeFailed, "call_failed"
}
