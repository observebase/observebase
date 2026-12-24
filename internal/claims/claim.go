package claims

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/revisions"
)

const observebasePrompt = "observebase"

type Offer struct {
	Run               *OfferedRun    `json:"run"`
	Session           *RunSession    `json:"session,omitempty"`
	LeaseSeconds      int            `json:"lease_seconds,omitempty"`
	SystemPrompt      *PromptRef     `json:"system_prompt,omitempty"`
	Model             *ModelSettings `json:"model,omitempty"`
	Agent             *AgentSettings `json:"agent,omitempty"`
	RetryAfterSeconds int            `json:"retry_after_seconds,omitempty"`
}

type OfferedRun struct {
	ID           string         `json:"id"`
	Attempt      int            `json:"attempt"`
	ClaimEpoch   int            `json:"claim_epoch"`
	Kind         string         `json:"kind"`
	Intent       string         `json:"intent"`
	Prompt       string         `json:"prompt"`
	DashboardID  *string        `json:"dashboard_id"`
	BaseVersion  *int           `json:"base_version"`
	PanelID      *string        `json:"panel_id"`
	From         *string        `json:"from"`
	To           *string        `json:"to"`
	ContinueNote *string        `json:"continue_note"`
	Anchor       *anchor.Anchor `json:"anchor"`
	BlockID      *string        `json:"block_id"`
	RequestedBy  Requester      `json:"requested_by"`
}

type Requester struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type RunSession struct {
	URL       string `json:"url"`
	Token     string `json:"token"`
	ExpiresAt string `json:"expires_at"`
}

type PromptRef struct {
	Name      string            `json:"name"`
	Arguments map[string]string `json:"arguments"`
}

func (s *Service) Claim(ctx context.Context, c Claimer, wait time.Duration) (Offer, error) {
	if c.Kind == revisions.AssignA2A {
		return Offer{}, ErrNotAWorker
	}
	if err := s.eligible(ctx, c); err != nil {
		return Offer{}, err
	}
	wait = clampWait(wait)
	touchedAt := s.touch(ctx, c)
	hub := s.hubFor(ctx, c)
	woken := hub.wait()
	offer, found, err := s.tryClaim(ctx, c)
	if err != nil || found {
		return offer, err
	}
	key := c.claimant().Key()
	if wait == 0 || !hub.acquire(key) {
		return Offer{RetryAfterSeconds: int(retryAfter / time.Second)}, nil
	}
	defer hub.release(key)
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		poll := time.NewTimer(s.poll)
		select {
		case <-ctx.Done():
			poll.Stop()
			return Offer{}, ctx.Err()
		case <-deadline.C:
			poll.Stop()
			return Offer{}, nil
		case <-woken:
			poll.Stop()
		case <-poll.C:
		}
		woken = hub.wait()
		if time.Since(touchedAt) >= touchEvery {
			touchedAt = s.touch(ctx, c)
		}
		offer, found, err = s.tryClaim(ctx, c)
		if err != nil || found {
			return offer, err
		}
	}
}

func clampWait(wait time.Duration) time.Duration {
	return min(max(wait, 0), maxWait)
}

func (s *Service) tryClaim(ctx context.Context, c Claimer) (Offer, bool, error) {
	ins := s.claimsIn(ctx, c)
	walk := firstFound(s.logger, "claim_failed", ins, func(in context.Context) (revisions.Claimed, bool, error) {
		return s.runs.Claim(in, c.claimant())
	})
	if !walk.found {
		if walk.everyStepFailed(len(ins)) {
			return Offer{}, false, walk.err()
		}
		return Offer{}, false, nil
	}
	s.runPlaces.remember(walk.in, walk.value.Row.ID)
	return s.offer(walk.in, c, walk.value)
}

func (s *Service) offer(ctx context.Context, c Claimer, claimed revisions.Claimed) (Offer, bool, error) {
	workspace, err := s.workspaceSettings(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "read the workspace settings; releasing the run", logattrs.Failure("workspace_settings_failed", err, slog.String("agent_request_id", claimed.Row.ID.String()), slog.Int("attempt", int(claimed.Row.Attempts)))...)
		_ = s.runs.Release(ctx, claimed.Row)
		return Offer{}, false, err
	}
	model, err := s.modelFor(ctx, c, claimed.Request)
	var unavailable *UnavailableError
	switch {
	case errors.As(err, &unavailable):
		s.logger.WarnContext(ctx, "the model provider of a run is unavailable; failing the run", slog.String("agent_request_id", claimed.Row.ID.String()), slog.String("reason", unavailable.Reason))
		if _, endErr := s.runs.End(ctx, claimed.Row, revisions.Ending{Failure: revisions.FailureProviderError, Message: unavailable.Reason}); endErr != nil {
			_ = s.runs.Release(ctx, claimed.Row)
			return Offer{}, false, endErr
		}
		return Offer{}, false, nil
	case err != nil:
		s.logger.ErrorContext(ctx, "resolve the model of a run; releasing the run", logattrs.Failure("run_model_failed", err, slog.String("agent_request_id", claimed.Row.ID.String()), slog.Int("attempt", int(claimed.Row.Attempts)))...)
		_ = s.runs.Release(ctx, claimed.Row)
		return Offer{}, false, err
	}
	session, err := s.openSession(ctx, c, claimed.Row, workspace.AgentRunTimeout)
	if err != nil {
		s.logger.ErrorContext(ctx, "open run session; releasing the run", logattrs.Failure("run_session_failed", err, slog.String("agent_request_id", claimed.Row.ID.String()), slog.Int("attempt", int(claimed.Row.Attempts)))...)
		_ = s.runs.Release(ctx, claimed.Row)
		return Offer{}, false, err
	}
	run := offeredRun(claimed.Request)
	return Offer{
		Run:          &run,
		Session:      &session,
		LeaseSeconds: int(revisions.LeaseTTL / time.Second),
		SystemPrompt: &PromptRef{Name: observebasePrompt, Arguments: map[string]string{"kind": run.Kind}},
		Model:        model,
		Agent:        s.agentFor(c, workspace),
	}, true, nil
}

type Taken struct {
	Claimed revisions.Claimed
	Session RunSession
}

func (s *Service) Take(ctx context.Context, c Claimer) (Taken, bool, error) {
	if c.Kind != revisions.AssignA2A {
		return Taken{}, false, ErrNotAWorker
	}
	if err := s.eligible(ctx, c); err != nil {
		return Taken{}, false, err
	}
	claimed, found, err := s.runs.Claim(ctx, c.claimant())
	if err != nil || !found {
		return Taken{}, false, err
	}
	attrs := []any{slog.String("agent_request_id", claimed.Row.ID.String()), slog.Int("attempt", int(claimed.Row.Attempts))}
	workspace, err := s.workspaceSettings(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "read the workspace settings; releasing the run", logattrs.Failure("workspace_settings_failed", err, attrs...)...)
		_ = s.runs.Release(ctx, claimed.Row)
		return Taken{}, false, err
	}
	session, err := s.openSession(ctx, c, claimed.Row, workspace.AgentRunTimeout)
	if err != nil {
		s.logger.ErrorContext(ctx, "open run session; releasing the run", logattrs.Failure("run_session_failed", err, attrs...)...)
		_ = s.runs.Release(ctx, claimed.Row)
		return Taken{}, false, err
	}
	return Taken{Claimed: claimed, Session: session}, true, nil
}

func (s *Service) openSession(ctx context.Context, c Claimer, row revisions.Run, runTimeout time.Duration) (RunSession, error) {
	secret, hash, err := opaquetoken.New(opaquetoken.RunTokenPrefix)
	if err != nil {
		return RunSession{}, err
	}
	expires := tokenExpiry(runTimeout)
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.DeleteRunTokens(ctx, row.ID); err != nil {
			return err
		}
		return q.InsertRunToken(ctx, dbsqlc.InsertRunTokenParams{
			TokenHash: hash, RunID: row.ID, Attempt: row.Attempts, ClaimEpoch: row.ClaimEpoch,
			ExpiresAt: pgtype.Timestamptz{Time: expires, Valid: true}, TimeLimited: runTimeout > 0,
		})
	})
	if err != nil {
		return RunSession{}, err
	}
	return RunSession{URL: s.sessionBase(ctx, c).JoinPath("mcp").String(), Token: secret, ExpiresAt: expires.UTC().Format(time.RFC3339)}, nil
}

func offeredKind(req revisions.Request) string {
	if req.Search {
		return revisions.KindSearch
	}
	return revisions.Kind(req.Source)
}

func offeredRun(req revisions.Request) OfferedRun {
	run := OfferedRun{
		ID:           req.ID,
		Attempt:      req.Attempt,
		ClaimEpoch:   req.ClaimEpoch,
		Kind:         offeredKind(req),
		Intent:       string(req.Intent),
		Prompt:       req.Prompt,
		DashboardID:  nonEmpty(req.DashboardID),
		PanelID:      nonEmpty(req.PanelID),
		ContinueNote: nonEmpty(req.ContinueNote),
		Anchor:       req.Anchor,
		BlockID:      nonEmpty(req.BlockID),
		From:         formatTime(req.From),
		To:           formatTime(req.To),
		RequestedBy:  Requester{Kind: string(req.RequestedBy.Kind), ID: req.RequestedBy.ID, Name: req.RequestedBy.Name},
	}
	if req.BaseVersion > 0 {
		run.BaseVersion = &req.BaseVersion
	}
	return run
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func formatTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

func (s *Service) touch(ctx context.Context, c Claimer) time.Time {
	if c.Kind == revisions.AssignBuiltin || c.Kind == revisions.AssignA2A {
		return time.Now()
	}
	id, err := db.ParseUUID(c.ID)
	if err == nil {
		err = s.db.Queries().TouchAgentWorker(ctx, dbsqlc.TouchAgentWorkerParams{
			ID: c.claimant().Key(), PrincipalKind: string(c.Kind), PrincipalID: id, Client: CleanText(c.Client, maxClientRunes),
		})
	}
	if err != nil {
		s.logger.WarnContext(ctx, "record outside agent presence", logattrs.Failure("agent_worker_touch_failed", err, slog.String("claimer", c.claimant().Key()))...)
	}
	return time.Now()
}
