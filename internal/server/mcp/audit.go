package mcp

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/runsession"
)

var deniedCodes = []string{"forbidden_role", "forbidden", "user_session_required", revisions.CodeChatReadOnly, tools.CodeAdminsOnlyDatasource}

func openMCPScope(ctx context.Context) {
	audit.Update(ctx, func(s *audit.Scope) {
		s.Origin.Kind = string(origin.MCP)
	})
}

func attribute(ctx context.Context, cred Credential) {
	switch {
	case cred.OAuth && cred.Claimer != nil:
		auth.Authenticated(ctx, cred.Principal, audit.AuthOAuth, cred.Claimer.ID)
		audit.Update(ctx, func(s *audit.Scope) { s.Origin.Client = cred.Client })
	case cred.Run != nil:
		auth.Authenticated(ctx, cred.Principal, audit.AuthAPIKey, "")
		audit.Update(ctx, func(s *audit.Scope) { s.Agent = cred.Agent })
		if id, err := uuid.Parse(cred.Run.ID); err == nil {
			audit.Update(ctx, func(s *audit.Scope) { s.RunID = uuid.NullUUID{UUID: id, Valid: true} })
		}
		if cred.Run.Assignee == revisions.AssignBuiltin {
			audit.Update(ctx, func(s *audit.Scope) { s.Origin.Kind = audit.OriginAgent })
		}
	case cred.ClaimOnly:
		audit.Update(ctx, func(s *audit.Scope) { s.Auth = audit.Auth{Method: audit.AuthAPIKey} })
	}
}

func claimToolNames(all []tools.Tool) map[string]bool {
	names := map[string]bool{}
	for _, t := range all {
		if t.Claim {
			names[t.Name] = true
		}
	}
	return names
}

func callOutcome(answer runsession.Answer, err error) (outcome audit.Outcome, reason string, data map[string]any) {
	if err != nil {
		return audit.OutcomeFailed, tools.FailureCode(err), nil
	}
	if !answer.IsError {
		return audit.OutcomeSuccess, "", nil
	}
	refusal := audit.ParseRefusal(answer.Content)
	if slices.Contains(deniedCodes, refusal.Code) {
		return audit.OutcomeDenied, refusal.Code, refusal.Needs()
	}
	return audit.OutcomeFailed, refusal.Code, nil
}

func (h *handler) recordToolCall(ctx context.Context, name string, kind callKind, took time.Duration, answer runsession.Answer, err error) {
	if kind == callClaimOnly {
		return
	}
	outcome, reason, data := callOutcome(answer, err)
	if h.claimTools[name] && (outcome == audit.OutcomeSuccess || ctx.Err() != nil || h.refusedClaims.SeenRecently(ctx, name+":"+reason, time.Now())) {
		return
	}
	audit.Update(ctx, func(s *audit.Scope) {
		if s.Origin.Tool == "" {
			s.Origin.Tool = name
		}
	})
	if err := audit.RecordNotedQueries(ctx, audit.Event{Outcome: outcome, Reason: reason, Duration: took}); err != nil && !errors.Is(err, audit.ErrNotInstalled) {
		h.logger.WarnContext(ctx, "record mcp query", append(logattrs.Failure("audit_record_failed", err), slog.String("tool", name))...)
	}
	if outcome == audit.OutcomeSuccess && audit.CallRecorded(ctx) {
		audit.Skip(ctx)
		return
	}
	recordErr := audit.RecordNow(ctx, audit.Event{
		Action:   audit.ActionToolCall,
		Outcome:  outcome,
		Reason:   reason,
		Target:   audit.Target{Kind: "tool", ID: name},
		Data:     data,
		Duration: took,
	})
	if recordErr != nil && !errors.Is(recordErr, audit.ErrNotInstalled) {
		h.logger.WarnContext(ctx, "record mcp tool call", append(logattrs.Failure("audit_record_failed", recordErr), slog.String("tool", name))...)
	}
}
