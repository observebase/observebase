package inboundmcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/queryproxy"
)

const (
	ActionTimeout = 60 * time.Second

	FailureRefused = "refused"
)

var ErrActionStale = errors.New("the MCP source or its tool changed since this action was proposed")

type Action struct {
	SourceID    pgtype.UUID
	SourceUID   string
	SourceName  string
	SourceURL   string
	Audience    datasource.Audience
	Tool        string
	ToolHash    string
	Destructive bool
	Arguments   string
}

func (a Action) Digest() string {
	sum := sha256.New()
	for _, part := range []string{a.SourceID.String(), a.SourceURL, a.Tool, a.ToolHash, a.Arguments} {
		_, _ = fmt.Fprintf(sum, "%d:%s", len(part), part)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func (a Action) Host() string { return hostOfURL(a.SourceURL) }

func (a Action) LoggedArguments() map[string]any {
	return loggedArguments(nil, json.RawMessage(a.Arguments))
}

type LockedAction struct {
	action    Action
	source    sourceRow
	schema    json.RawMessage
	arguments map[string]any
}

type ActionResult struct {
	Text       string
	Cut        bool
	Failure    string
	Unanswered bool
}

func (s *Service) PlanAction(ctx context.Context, uid, name string, arguments json.RawMessage) (Action, error) {
	access, ok := datasource.AccessFrom(ctx)
	if !ok {
		return Action{}, datasource.ErrNoAccess
	}
	source, err := s.row(ctx, uid)
	if errors.Is(err, ErrNotFound) {
		return Action{}, notFound(uid)
	}
	if err != nil {
		return Action{}, err
	}
	audience := datasource.Audience(source.Audience)
	if err := readable(access, audience, uid); err != nil {
		return Action{}, err
	}
	stored, err := s.Tools(ctx, uid)
	if err != nil {
		return Action{}, err
	}
	tool, err := toolToCall(uid, stored, name)
	if err != nil {
		return Action{}, err
	}
	if tool.Pinned.ReadOnly {
		return Action{}, invalidArguments(fmt.Sprintf("the tool %s of %s only reads, so it needs no approval; call it with call_mcp_tool", name, uid))
	}
	shown, err := shownArguments(arguments)
	if err != nil {
		return Action{}, err
	}
	if _, err := argumentsFor(tool, json.RawMessage(shown)); err != nil {
		return Action{}, err
	}
	if secret := secretIn(tool.Pinned.InputSchema, json.RawMessage(shown)); secret != "" {
		return Action{}, invalidArguments(fmt.Sprintf("the argument %q holds a secret, and everyone who may approve an action reads its arguments; leave it out, or say in your answer what has to be done so that a person can do it", queryproxy.ClipBytes(secret, 80)))
	}
	datasource.NoteRead(ctx, audience)
	return Action{
		SourceID: source.ID, SourceUID: source.UID, SourceName: source.Name, SourceURL: source.URL, Audience: audience,
		Tool: name, ToolHash: tool.Pinned.Hash, Destructive: tool.Pinned.Destructive, Arguments: shown,
	}, nil
}

func (s *Service) LockAction(ctx context.Context, q *dbsqlc.Queries, a Action) (LockedAction, error) {
	access, ok := datasource.AccessFrom(ctx)
	if !ok {
		return LockedAction{}, datasource.ErrNoAccess
	}
	source, tool, err := s.lockedTool(ctx, q, a.SourceUID, a.Tool)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrToolNotFound) {
		return LockedAction{}, ErrActionStale
	}
	if err != nil {
		return LockedAction{}, err
	}
	if source.ID != a.SourceID || source.URL != a.SourceURL || tool.State != ToolApproved || tool.Pinned.Hash != a.ToolHash || !access.Reads(datasource.Audience(source.Audience)) {
		return LockedAction{}, ErrActionStale
	}
	arguments, err := argumentsFor(tool, json.RawMessage(a.Arguments))
	if err != nil {
		return LockedAction{}, err
	}
	return LockedAction{action: a, source: source, schema: tool.Pinned.InputSchema, arguments: arguments}, nil
}

func (s *Service) RunAction(ctx context.Context, l LockedAction) ActionResult {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ActionTimeout)
	defer cancel()
	called, err := s.send(ctx, l)
	text, cut := cutText(strings.ReplaceAll(called.Text, "\x00", "\uFFFD"), s.limits.ResultBytes)
	result := ActionResult{Text: text, Cut: cut}
	attempt := callAttempt{uid: l.source.UID, tool: l.action.Tool, row: l.source, known: true, arguments: l.action.LoggedArguments(), result: tools.ContextResult{Cut: cut, IsError: called.IsError}}
	var failure *Failure
	switch {
	case errors.As(err, &failure):
		result.Failure, result.Unanswered = failure.Code, failure.Unanswered
		if failure.Refused {
			result.Failure = FailureRefused
		}
		err = &tools.ContextFailure{Code: tools.ContextCodeSourceDown, Reason: result.Failure}
	case err != nil:
		result.Failure, result.Unanswered = FailureUnreachable, true
	case called.IsError:
		result.Failure = reasonToolError
	}
	s.recordCall(ctx, attempt, err, time.Since(start))
	return result
}

func (s *Service) send(ctx context.Context, l LockedAction) (Called, error) {
	secret, failure, err := s.open(ctx, l.source)
	if err != nil {
		failure = FailureKeyLookup
	}
	if failure != "" {
		return Called{}, &Failure{Code: failure}
	}
	return s.connector.Call(ctx, connectTarget(l.source, secret), l.action.Tool, l.schema, l.arguments)
}

func invalidArguments(message string) error {
	return &tools.ContextFailure{Code: tools.ContextCodeInvalidArguments, Message: message}
}

func shownArguments(raw json.RawMessage) (string, error) {
	if len(raw) > MaxArgumentBytes {
		return "", invalidArguments(fmt.Sprintf("arguments are over the %d byte limit", MaxArgumentBytes))
	}
	arguments := map[string]any{}
	if len(bytes.TrimSpace(raw)) > 0 {
		doc, err := decodeDocument(raw)
		object, isObject := doc.(map[string]any)
		if err != nil || doc != nil && !isObject {
			return "", invalidArguments("arguments must be a JSON object with numbers in range")
		}
		maps.Copy(arguments, object)
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(arguments); err != nil {
		return "", fmt.Errorf("write the arguments of an action: %w", err)
	}
	return escapeUnseen(strings.TrimSpace(out.String())), nil
}

func escapeUnseen(document string) string {
	var out strings.Builder
	for _, r := range document {
		if r == '\n' || unicode.IsPrint(r) && r != '\u2800' && !unicode.In(r, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) {
			out.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			_, _ = fmt.Fprintf(&out, `\u%04x`, unit)
		}
	}
	return out.String()
}

func secretIn(schema, arguments json.RawMessage) string {
	var declared, given any
	if json.Unmarshal(schema, &declared) != nil || json.Unmarshal(arguments, &given) != nil {
		return ""
	}
	marked := map[string]bool{}
	eachObject(declared, func(object map[string]any) {
		properties, _ := object["properties"].(map[string]any)
		for name, property := range properties {
			marks, _ := property.(map[string]any)
			if marks["writeOnly"] == true || marks["format"] == "password" {
				marked[name] = true
			}
		}
	})
	var found []string
	eachObject(given, func(object map[string]any) {
		for name := range object {
			if marked[name] || audit.SecretName(name) {
				found = append(found, name)
			}
		}
	})
	if len(found) == 0 {
		return ""
	}
	return slices.Min(found)
}

func eachObject(value any, visit func(map[string]any)) {
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			eachObject(item, visit)
		}
	case map[string]any:
		visit(v)
		for _, item := range v {
			eachObject(item, visit)
		}
	}
}
