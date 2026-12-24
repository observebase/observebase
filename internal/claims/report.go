package claims

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
)

const timeLimitMessage = "the run passed its time limit"

type ReportInput struct {
	RunID      string `json:"run_id"`
	Attempt    int    `json:"attempt"`
	ClaimEpoch int    `json:"claim_epoch"`
	Note       string `json:"note"`
}

type ReportAnswer struct {
	State      string  `json:"state"`
	Stop       bool    `json:"stop"`
	Conclude   bool    `json:"conclude,omitempty"`
	LeaseUntil *string `json:"lease_until"`
	ServerTime *string `json:"server_time"`
}

func renewedAnswer(now time.Time) ReportAnswer {
	at := now.UTC().Format(time.RFC3339)
	until := now.Add(revisions.LeaseTTL).UTC().Format(time.RFC3339)
	return ReportAnswer{State: string(revisions.StateRunning), LeaseUntil: &until, ServerTime: &at}
}

func (s *Service) Report(ctx context.Context, c Claimer, in ReportInput) (ReportAnswer, error) {
	ctx, row, err := s.claimedRun(ctx, c, in.RunID, in.Attempt, in.ClaimEpoch)
	if err != nil {
		return ReportAnswer{}, err
	}
	s.touch(ctx, c)
	if revisions.State(row.State).Terminal() {
		return ReportAnswer{State: row.State, Stop: true}, nil
	}
	deadline, err := s.runDeadline(ctx, row)
	if err != nil {
		return ReportAnswer{}, err
	}
	if deadline.passed() {
		return s.timeOut(ctx, row)
	}
	renewal, err := s.runs.RenewLease(ctx, row)
	if errors.Is(err, revisions.ErrLeaseLost) {
		return s.stopped(ctx, row)
	}
	if err != nil {
		return ReportAnswer{}, err
	}
	if !deadline.limited {
		if err := s.renewTokens(ctx, row); err != nil {
			return ReportAnswer{}, err
		}
	}
	s.recordNote(ctx, row, in.Note)
	if renewal.Canceled {
		return ReportAnswer{State: string(revisions.StateCanceling), Stop: true}, nil
	}
	answer := renewedAnswer(time.Now())
	answer.Conclude = renewal.Conclude
	return answer, nil
}

type ReleaseAnswer struct {
	State string `json:"state"`
}

func (s *Service) Release(ctx context.Context, c Claimer, runID string, attempt, claimEpoch int) (ReleaseAnswer, error) {
	ctx, row, err := s.claimedRun(ctx, c, runID, attempt, claimEpoch)
	if err != nil {
		return ReleaseAnswer{}, err
	}
	if !revisions.State(row.State).Terminal() {
		if err := s.db.Queries().DeleteRunTokens(ctx, row.ID); err != nil {
			return ReleaseAnswer{}, fmt.Errorf("delete the run's tokens before its release: %w", err)
		}
		if err := s.runs.Release(ctx, row); err != nil {
			return ReleaseAnswer{}, err
		}
	}
	stored, err := s.runs.GetByID(ctx, row.ID)
	if err != nil {
		return ReleaseAnswer{}, err
	}
	return ReleaseAnswer{State: stored.State}, nil
}

func (s *Service) ClaimedRun(ctx context.Context, c Claimer, runID string, attempt, claimEpoch int) (context.Context, revisions.Request, error) {
	ctx, row, err := s.claimedRun(ctx, c, runID, attempt, claimEpoch)
	if err != nil {
		return ctx, revisions.Request{}, err
	}
	requester, err := s.runs.Requester(ctx, row)
	if errors.Is(err, auth.ErrPrincipalGone) {
		return ctx, revisions.Request{}, ErrNotYourRun
	}
	if err != nil {
		return ctx, revisions.Request{}, err
	}
	req := revisions.RequestOf(row)
	req.RequestedBy = requester
	return ctx, req, nil
}

func (s *Service) claimedRun(ctx context.Context, c Claimer, runID string, attempt, claimEpoch int) (context.Context, revisions.Run, error) {
	id, err := db.ParseUUID(runID)
	if err != nil || attempt < 1 || attempt > math.MaxInt32 || claimEpoch < 0 || claimEpoch > math.MaxInt32 {
		return ctx, revisions.Run{}, ErrNotYourRun
	}
	params := dbsqlc.GetClaimedRunParams{ID: id, Attempts: int32(attempt), ClaimedBy: c.claimant().Key(), ClaimEpoch: int32(claimEpoch)}
	walk := firstFound(s.logger, "claimed_run_lookup_failed", s.placesOf(ctx, c, id), func(in context.Context) (revisions.Run, bool, error) {
		q := s.db.Queries()
		claimed, err := q.GetClaimedRun(in, params)
		row, err := revisions.LoadRunOf(in, q, claimed, err)
		if errors.Is(err, pgx.ErrNoRows) {
			return row, false, nil
		}
		return row, err == nil, err
	})
	switch {
	case walk.found:
		s.runPlaces.remember(walk.in, id)
		return walk.in, walk.value, nil
	case len(walk.failures) > 0:
		return ctx, revisions.Run{}, walk.err()
	}
	return ctx, revisions.Run{}, ErrNotYourRun
}

type runDeadline struct {
	at      pgtype.Timestamptz
	limited bool
}

func (d runDeadline) passed() bool {
	return !d.at.Valid || d.limited && !d.at.Time.After(time.Now())
}

func (s *Service) runDeadline(ctx context.Context, row revisions.Run) (runDeadline, error) {
	got, err := s.db.Queries().GetRunTokenDeadline(ctx, dbsqlc.GetRunTokenDeadlineParams{RunID: row.ID, Attempt: row.Attempts, ClaimEpoch: row.ClaimEpoch})
	if err != nil {
		return runDeadline{}, err
	}
	return runDeadline{at: got.Deadline, limited: got.TimeLimited}, nil
}

func (s *Service) renewTokens(ctx context.Context, row revisions.Run) error {
	return s.db.Queries().RenewRunTokens(ctx, dbsqlc.RenewRunTokensParams{
		RunID: row.ID, Attempt: row.Attempts, ClaimEpoch: row.ClaimEpoch, ExpiresAt: pgtype.Timestamptz{Time: tokenExpiry(0), Valid: true},
	})
}

func (s *Service) timeOut(ctx context.Context, row revisions.Run) (ReportAnswer, error) {
	ended, err := s.runs.End(ctx, row, revisions.Ending{Failure: revisions.FailureRunTimeout, Message: timeLimitMessage})
	if errors.Is(err, revisions.ErrLeaseLost) {
		return s.stopped(ctx, row)
	}
	if err != nil {
		return ReportAnswer{}, err
	}
	s.DropTokens(ctx, row)
	return ReportAnswer{State: ended.State, Stop: true}, nil
}

func (s *Service) stopped(ctx context.Context, row revisions.Run) (ReportAnswer, error) {
	stored, err := s.runs.GetByID(ctx, row.ID)
	if err != nil {
		return ReportAnswer{}, err
	}
	return ReportAnswer{State: stored.State, Stop: true}, nil
}

func (s *Service) DropTokens(ctx context.Context, row revisions.Run) {
	if err := s.db.Queries().DeleteRunTokens(ctx, row.ID); err != nil {
		s.logger.WarnContext(ctx, "delete run sessions; prune will remove them", logattrs.Failure("run_session_delete_failed", err, slog.String("agent_request_id", row.ID.String()))...)
	}
}

func (s *Service) recordNote(ctx context.Context, row revisions.Run, note string) {
	note = CleanText(note, maxNoteRunes)
	if note == "" {
		return
	}
	s.RecordStep(ctx, revisions.RequestOf(row), revisions.Step{At: time.Now(), Phase: "discover", Tool: "report_run", Status: "ok", Message: note})
}
