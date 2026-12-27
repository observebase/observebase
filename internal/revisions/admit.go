package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/origin"
)

const (
	maxClaimsPerCall = 8

	actsForAnotherMessage    = "this agent acts for another user"
	modelProviderGoneMessage = "the model provider this run asked for no longer exists"
	noObservationMessage     = "No observation to write into; the answer stays on this run"
	noSaveMessage            = "the agent finished without saving a dashboard"

	messageWroteUnanswered = "the agent made the change it was asked for but ended without an answer naming it"
)

type Claimed struct {
	Row        Run
	Request    Request
	FirstClaim bool
}

type admission int

const (
	admitted admission = iota
	settled
	released
)

type Ending struct {
	Failure    FailureCode
	Message    string
	Usage      *Usage
	Suggestion json.RawMessage
	Wrote      bool
}

func (e Ending) unansweredMessage(fallback string) string {
	if e.Wrote {
		return messageWroteUnanswered
	}
	return fallback
}

func (e Ending) failureMessage() string {
	if e.Failure == FailureNoToolCall || e.Failure == FailureNoFinding {
		return e.unansweredMessage(e.Message)
	}
	return e.Message
}

func (s *Service) Claim(ctx context.Context, c Claimant) (Claimed, bool, error) {
	for range maxClaimsPerCall {
		result, found, err := s.claim(ctx, c)
		if err != nil || !found {
			return Claimed{}, false, err
		}
		if result.firstClaim && result.request.StartedAt.Valid && result.request.CreatedAt.Valid {
			s.metrics.RequestClaimed(string(SourceOf(result.request)), result.request.StartedAt.Time.Sub(result.request.CreatedAt.Time))
		}
		req, outcome := s.admit(ctx, c, result.request)
		switch outcome {
		case admitted:
			if result.firstClaim && InvestigatesWithoutObservation(result.request) {
				s.noteNoObservation(ctx, result.request, req)
			}
			return Claimed{Row: result.request, Request: req, FirstClaim: result.firstClaim}, true, nil
		case released:
			return Claimed{}, false, nil
		}
	}
	return Claimed{}, false, nil
}

func (s *Service) admit(ctx context.Context, c Claimant, row Run) (Request, admission) {
	if verdict, handled := s.settledBefore(ctx, row); handled {
		return Request{}, verdict
	}
	if verdict, handled := s.dailyGate(ctx, c, row); handled {
		return Request{}, verdict
	}
	requester, err := s.Requester(ctx, row)
	switch {
	case errors.Is(err, auth.ErrPrincipalGone):
		s.finishLogged(ctx, row, outcome{message: requesterGoneMessage, code: "agent_requester_gone", failure: FailureRequesterGone})
		return Request{}, settled
	case err != nil:
		s.logger.ErrorContext(ctx, "load agent request requester", logattrs.Failure("agent_requester_load_failed", err, logAttrs(row)...)...)
		return Request{}, s.checkFailedAdmission(ctx, row, checkRequester, err)
	}
	switch err := s.checkRun(ctx, targetOf(row), requester); {
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrDashboardNotFound), errors.Is(err, ErrObservationNotFound):
		s.finishLogged(ctx, row, outcome{message: requesterForbiddenMessage, code: "agent_requester_forbidden", failure: FailureRequesterForbidden})
		return Request{}, settled
	case errors.Is(err, folders.ErrProvisioned):
		s.finishLogged(ctx, row, outcome{message: err.Error(), code: folders.CodeProvisioned, failure: FailureRequesterForbidden})
		return Request{}, settled
	case err != nil:
		s.logger.ErrorContext(ctx, "check agent request requester access", logattrs.Failure("agent_requester_access_failed", err, logAttrs(row)...)...)
		return Request{}, s.checkFailedAdmission(ctx, row, checkRequesterAccess, err)
	}
	switch refused, err := s.admitCustomAgent(ctx, row, requester); {
	case refused != nil:
		s.finishLogged(ctx, row, *refused)
		return Request{}, settled
	case err != nil:
		s.logger.ErrorContext(ctx, "check the custom agent of an agent request", logattrs.Failure("agent_custom_agent_check_failed", err, logAttrs(row)...)...)
		return Request{}, s.checkFailedAdmission(ctx, row, checkCustomAgent, err)
	}
	if !actsFor(c, requester) {
		s.finishLogged(ctx, row, outcome{message: actsForAnotherMessage, code: "agent_acts_for_another", failure: FailureRequesterForbidden})
		return Request{}, settled
	}
	req := RequestOf(row)
	req.RequestedBy = requester
	if row.Model.Valid && c.Kind != AssignA2A {
		return s.admitModel(ctx, row, req)
	}
	return req, admitted
}

func (s *Service) settledBefore(ctx context.Context, row Run) (admission, bool) {
	if SourceOf(row) == SourceSuggest || row.SavedVersion() {
		return admitted, false
	}
	done, progressed := s.settleSaved(ctx, row, nil)
	if progressed {
		return settled, done
	}
	return released, done
}

func (s *Service) admitModel(ctx context.Context, row Run, req Request) (Request, admission) {
	models, err := s.catalogue.For(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "read the model catalogue of an agent request", logattrs.Failure("agent_catalogue_failed", err, logAttrs(row)...)...)
		return Request{}, s.checkFailedAdmission(ctx, row, checkModelCatalogue, err)
	}
	if models.Lost(row.Model.String) {
		s.finishLogged(ctx, row, outcome{message: modelProviderGoneMessage, code: "agent_model_provider_gone", failure: FailureProviderError})
		return Request{}, settled
	}
	req.Model = models.RunModel(row.Model.String)
	req.Effort = models.RunEffort(req.Model, row.Effort.String, req.Investigates())
	return req, admitted
}

func noObservationStep(attempt int) Step {
	return Step{At: time.Now().UTC(), Attempt: attempt, Phase: "save", Tool: "agent", Status: "ok", Message: noObservationMessage}
}

func seedNoObservationStep(ctx context.Context, q *dbsqlc.Queries, row Run) error {
	if row.ObservationID.Valid || row.ThreadMessageID.Valid {
		return nil
	}
	if err := seedStep(ctx, q, row.ID, noObservationStep(1)); err != nil {
		return fmt.Errorf("seed the no observation step: %w", err)
	}
	return nil
}

func (s *Service) saysNoObservation(ctx context.Context, run Run) bool {
	recorded, err := run.Steps(ctx, s.db.Queries())
	if err != nil {
		return false
	}
	return slices.ContainsFunc(recorded, func(st Step) bool { return st.Message == noObservationMessage })
}

func (s *Service) noteNoObservation(ctx context.Context, row Run, req Request) {
	if s.saysNoObservation(ctx, row) {
		return
	}
	NewSteps(s.db, s.logger).RecordStep(ctx, req, noObservationStep(req.Attempt))
}

func (s *Service) Requester(ctx context.Context, row Run) (auth.Principal, error) {
	return s.principals.Principal(ctx, auth.PrincipalKind(row.RequestedByKind), row.RequestedByID.String())
}

func (s *Service) Release(ctx context.Context, row Run) error {
	return s.releaseLogged(ctx, row, false)
}

type Renewal struct {
	Canceled bool
	Conclude bool
}

func (s *Service) RenewLease(ctx context.Context, row Run) (Renewal, error) {
	renewed, err := s.db.Queries().RenewRunLease(ctx, dbsqlc.RenewRunLeaseParams{
		LeaseSeconds: s.leaseTTL.Seconds(), ID: row.ID, ClaimEpoch: row.ClaimEpoch,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Renewal{}, ErrLeaseLost
	case err != nil:
		return Renewal{}, fmt.Errorf("renew agent request lease: %w", err)
	}
	return Renewal{Canceled: renewed.CancelRequestedAt.Valid, Conclude: renewed.ConcludeRequestedAt.Valid}, nil
}

func (s *Service) End(ctx context.Context, row Run, e Ending) (Run, error) {
	finishCtx, cancel := finishContext(ctx)
	defer cancel()
	o, err := s.endingOutcome(finishCtx, row, e)
	if err != nil {
		return Run{}, err
	}
	finished, err := s.finish(finishCtx, row, o)
	if err != nil {
		return Run{}, err
	}
	if !finished {
		return Run{}, ErrLeaseLost
	}
	stored, err := LoadRun(finishCtx, s.db.Queries(), row.ID)
	if err != nil {
		return Run{}, fmt.Errorf("get ended agent request: %w", err)
	}
	return stored, nil
}

func (s *Service) endingOutcome(ctx context.Context, row Run, e Ending) (outcome, error) {
	if SourceOf(row) != SourceSuggest {
		success, saved, err := s.savedOutcome(ctx, row, e.Usage)
		if err != nil {
			return outcome{}, err
		}
		if saved {
			return success, nil
		}
	}
	current, err := LoadRun(ctx, s.db.Queries(), row.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return outcome{}, ErrRequestNotFound
	}
	if err != nil {
		return outcome{}, fmt.Errorf("get ending agent request: %w", err)
	}
	switch {
	case current.CancelRequestedAt.Valid:
		return canceledOutcome(nil, e.Usage), nil
	case e.Failure != "":
		return outcome{message: e.failureMessage(), code: "agent_run_failed", failure: e.Failure, usage: e.Usage}, nil
	case SourceOf(row) == SourceSuggest:
		return suggestionOutcome(e.Suggestion, e.Usage), nil
	case row.RunKind == KindSearch:
		return outcome{message: e.unansweredMessage(noSearchResultMessage), code: "agent_no_result", failure: FailureNoFinding, usage: e.Usage}, nil
	case SourceOf(row) == SourceInvestigate:
		return outcome{message: e.unansweredMessage(noFindingMessage), code: "agent_no_finding", failure: FailureNoFinding, usage: e.Usage}, nil
	}
	return outcome{message: e.unansweredMessage(noSaveMessage), code: "agent_no_save", failure: FailureNoToolCall, usage: e.Usage}, nil
}

func (s *Service) savedOutcome(ctx context.Context, row Run, usage *Usage) (success outcome, saved bool, err error) {
	if row.RunKind == KindSearch {
		found, err := s.hasResult(ctx, row)
		return outcome{results: true, usage: usage}, found, err
	}
	finding := outcome{finding: true, usage: usage}
	if SourceOf(row) == SourceInvestigate {
		found, err := s.hasFinding(ctx, row)
		return finding, found, err
	}
	proposed, err := s.hasProposal(ctx, row)
	if err != nil {
		return outcome{}, false, err
	}
	if proposed {
		return outcome{proposal: true, usage: usage}, true, nil
	}
	drafted, err := s.hasDraft(ctx, row)
	if err != nil {
		return outcome{}, false, err
	}
	if drafted {
		return outcome{draft: true, usage: usage}, true, nil
	}
	version, found, err := s.existingVersion(ctx, row)
	if err != nil {
		return outcome{}, false, err
	}
	if found {
		return outcome{version: &version, usage: usage}, true, nil
	}
	found, err = s.hasFinding(ctx, row)
	return finding, found, err
}

func (s *Service) settleSaved(ctx context.Context, row Run, usage *Usage) (settled, progressed bool) {
	checkCtx, cancel := finishContext(ctx)
	defer cancel()
	success, saved, err := s.savedOutcome(checkCtx, row, usage)
	return s.settleChecked(ctx, row, err, saved, success)
}

func (s *Service) settleChecked(ctx context.Context, row Run, err error, saved bool, success outcome) (settled, progressed bool) {
	switch {
	case err != nil:
		s.logger.ErrorContext(ctx, "check agent request result", logattrs.Failure("agent_request_check_failed", err, slog.String("agent_request_id", row.ID.String()))...)
		return true, s.failCheck(ctx, row, checkSavedResult, err)
	case saved:
		s.finishLogged(ctx, row, success)
		return true, true
	}
	return false, true
}

func (s *Service) checkFailedAdmission(ctx context.Context, row Run, check admissionCheck, err error) admission {
	if s.failCheck(ctx, row, check, err) {
		return settled
	}
	return released
}

func (s *Service) failCheck(ctx context.Context, row Run, check admissionCheck, err error) (finished bool) {
	if !checksExhausted(row) {
		_ = s.releaseLogged(ctx, row, true)
		return false
	}
	s.finishLogged(ctx, row, checkFailedOutcome(check, err))
	return true
}

func checksExhausted(row Run) bool {
	return int(row.CheckFailures)+1 >= maxCheckFailures
}

func (s *Service) releaseLogged(ctx context.Context, row Run, checkFailed bool) error {
	releaseCtx, cancel := finishContext(ctx)
	defer cancel()
	released, err := s.release(releaseCtx, row, checkFailed)
	attrs := logAttrs(row)
	switch {
	case err != nil:
		s.logger.ErrorContext(ctx, "release agent request; its lease will expire", logattrs.Failure("agent_request_release_failed", err, attrs...)...)
	case !released:
		s.logger.WarnContext(ctx, "agent request was finished elsewhere or has committed its result; not releasing it", attrs...)
	}
	return err
}

func (s *Service) finishLogged(ctx context.Context, row Run, o outcome) {
	finishCtx, cancel := finishContext(ctx)
	defer cancel()
	if o.failure != "" && row.SavedVersion() {
		version := int(row.CommittedVersion.Int32)
		o = outcome{version: &version, usage: o.usage}
	}
	finished, err := s.finish(finishCtx, row, o)
	attrs := logAttrs(row)
	switch {
	case err != nil:
		s.logger.ErrorContext(ctx, "finish agent request", logattrs.Failure("agent_request_finish_failed", err, attrs...)...)
	case !finished:
		s.logger.WarnContext(ctx, "agent request was finished elsewhere; dropping this result", attrs...)
	case o.suggestion != nil, o.finding, o.proposal, o.draft:
		s.logger.InfoContext(ctx, "agent request succeeded", append(attrs, slog.Int("attempt", int(row.Attempts)))...)
	case o.version != nil:
		s.logger.InfoContext(ctx, "agent request succeeded", append(attrs, slog.Int("version", *o.version), slog.Int("attempt", int(row.Attempts)))...)
	default:
		s.logger.WarnContext(ctx, "agent request failed", logattrs.Failure(o.code, o.cause, append(attrs, slog.Int("attempt", int(row.Attempts)))...)...)
	}
}

func logAttrs(row Run) []any {
	attrs := []any{slog.String("agent_request_id", row.ID.String())}
	if row.DashboardID.Valid {
		attrs = append(attrs, slog.String("dashboard_id", row.DashboardID.String()))
	}
	return attrs
}

func RequestOf(row Run) Request {
	scope := decodeScope(row.Input.Scope)
	refs := decodeContext(row.Input.Context)
	from, to := optionalTime(row.Input.ContextFrom), optionalTime(row.Input.ContextTo)
	return Request{
		ID:            row.ID.String(),
		DashboardID:   row.DashboardID.String(),
		Intent:        Intent(row.Intent),
		Source:        SourceOf(row),
		Search:        row.RunKind == KindSearch,
		Investigation: row.Investigation,

		ObservationID:        row.ObservationID.String(),
		SubjectObservationID: row.Input.SubjectObservationID.String(),
		ChatID:               row.ChatID.String(),

		Prompt:       row.Input.Prompt,
		PanelID:      row.Input.PanelID.String,
		BaseVersion:  int(row.Input.BaseVersion.Int32),
		Draft:        row.Draft,
		Attempt:      int(row.Attempts),
		ClaimEpoch:   int(row.ClaimEpoch),
		RequestedBy:  requesterOf(row),
		Origin:       origin.Origin{Kind: origin.Kind(row.Input.Origin.String), Client: row.Input.OriginClient.String},
		Assignee:     AssigneeKind(row.AssignedKind),
		Continues:    row.ContinuesID.Valid,
		ContinueNote: row.Input.ContinueNote.String,
		ExtraCalls:   int(row.Input.ExtraCalls),

		ThreadAsk: row.ThreadMessageID.Valid,
		InThread:  row.ThreadID.Valid,
		ParentID:  row.ParentID.String(),

		Anchor:  anchorOf(row.Input.Anchor),
		BlockID: row.Input.BlockID.String(),

		From: from,
		To:   to,

		TimeZone: row.Input.TimeZone.String,

		AsOf: optionalTime(row.Input.AsOf),

		DatasourceUIDs: scope.Agent.narrow(unionNames(scope.DatasourceUIDs, contextDatasources(refs))),
		Services:       unionNames(scope.Services, contextServices(refs)),
		CustomAgent:    scope.Agent,
		Context:        refs,

		BuildNew: row.Input.BuildNew,
		KindOpen: row.Input.KindOpen && !row.ContinuesID.Valid,
		MayAsk:   row.mayAsk(scope.Agent),
	}
}

func anchorOf(raw []byte) *anchor.Anchor {
	if len(raw) == 0 {
		return nil
	}
	var a anchor.Anchor
	if err := json.Unmarshal(raw, &a); err != nil || a.Validate() != nil {
		return nil
	}
	return &a
}
