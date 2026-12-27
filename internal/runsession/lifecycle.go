package runsession

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/brief"
	"github.com/observebase/observebase/internal/agent/route"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/auditsource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/transcript"
)

const (
	stopTool      = "agent"
	internalStep  = "internal error"
	conflictNote  = "The dashboard changed while you were revising it, so your build was discarded. Read the dashboard again and make the change again on its latest version."
	outcomeFailed = "failed"
	outcomeDone   = "succeeded"

	maxStepToolRunes = 64
)

var (
	loopFailures = []revisions.FailureCode{
		revisions.FailureCallTimeout, revisions.FailureRateLimited, revisions.FailureProviderAuth, revisions.FailureProviderError, revisions.FailureOutputLimit,
		revisions.FailureNoToolCall, revisions.FailureNoFinding, revisions.FailureRefused, revisions.FailureNoFixture, revisions.FailureInternal,
		revisions.FailureModelCallLimit,
	}
	guardFailures = []revisions.FailureCode{revisions.FailureValidationExhausted, revisions.FailureNoProgress, revisions.FailureNothingNew, revisions.FailureRestrictedAnswer, revisions.FailureCallCeiling}
)

type endSpec struct {
	failure revisions.FailureCode
	message string
	step    string
}

func (sess *session) end(ctx context.Context, e endSpec) error {
	if e.step != "" {
		sess.record(revisions.Step{At: time.Now(), Phase: tools.PhaseSave, Tool: stopTool, Status: "error", Message: e.step})
	}
	if e.message == "" {
		e.message = revisions.FailureMessage(e.failure, sess.req.Source)
		if e.failure == revisions.FailureValidationExhausted {
			e.message = revisions.ValidationExhaustedMessage(sess.req.Source, sess.state.rejection())
		}
	}
	row, err := sess.currentRow(ctx)
	if err == nil {
		err = sess.finish(ctx, row, revisions.Ending{Failure: e.failure, Message: e.message, Usage: sess.state.storedUsage(sess.s.prices)}, &e)
	}
	if errors.Is(err, revisions.ErrLeaseLost) {
		return sess.markEnded(ctx, row, &e)
	}
	return err
}

func (sess *session) currentRow(ctx context.Context) (revisions.Run, error) {
	row, err := sess.s.runs.GetByID(ctx, sess.id)
	if err != nil {
		return row, err
	}
	if int(row.ClaimEpoch) != sess.req.ClaimEpoch {
		return row, revisions.ErrLeaseLost
	}
	return row, nil
}

func (sess *session) finish(ctx context.Context, row revisions.Run, final revisions.Ending, e *endSpec) error {
	for _, step := range sess.steps {
		sess.s.steps.RecordStep(context.WithoutCancel(ctx), sess.req, step)
	}
	sess.steps = nil
	ended, err := sess.s.runs.End(ctx, row, final)
	if err != nil {
		return err
	}
	if revisions.State(ended.State) != revisions.StateCanceled {
		sess.seen = sess.state.Seen
	}
	sess.s.claims.DropTokens(ctx, row)
	sess.markDone(ended, e)
	return nil
}

func (sess *session) markEnded(ctx context.Context, row revisions.Run, e *endSpec) error {
	stored, err := sess.s.runs.GetByID(ctx, row.ID)
	if err != nil {
		return err
	}
	sess.markDone(stored, e)
	return nil
}

func (sess *session) markDone(row revisions.Run, e *endSpec) {
	sess.ended, sess.endedBy, sess.endedRow = true, e, row
	sess.state.Settled = Settled{Kind: settledEnded}
}

func (sess *session) endForLoad(ctx context.Context, err error) error {
	var load *brief.LoadError
	switch {
	case errors.Is(err, dashboards.ErrNotFound):
		return sess.end(ctx, endSpec{failure: revisions.FailureNotFound})
	case errors.Is(err, brief.ErrDraftInvalid):
		return sess.end(ctx, endSpec{failure: revisions.FailureDraftInvalid, message: err.Error()})
	case errors.Is(err, brief.ErrInvalidTask):
		return sess.end(ctx, endSpec{failure: revisions.FailureInvalidTask, message: err.Error()})
	case errors.As(err, &load):
		return sess.end(ctx, endSpec{failure: load.Code, message: load.Message})
	}
	return err
}

func (sess *session) dashboardID() (id pgtype.UUID, ok bool, err error) {
	if sess.req.DashboardID == "" {
		return id, false, nil
	}
	id, err = db.ParseUUID(sess.req.DashboardID)
	return id, err == nil, err
}

func (sess *session) loadCurrent(ctx context.Context) (*brief.Revision, error) {
	id, has, err := sess.dashboardID()
	if err != nil {
		return nil, fmt.Errorf("run session: dashboard id: %w", err)
	}
	var current *brief.Revision
	switch sess.state.Mode {
	case tools.ModeCreate:
		if sess.state.Settled.Kind == settledSaved {
			var saved pgtype.UUID
			if saved, err = db.ParseUUID(sess.state.Committed); err == nil {
				current, err = sess.s.loader.Latest(ctx, saved, sess.req.ID)
			}
		}
	case tools.ModeRevise:
		current, err = sess.s.loader.Latest(ctx, id, sess.req.ID)
	case tools.ModeSuggest:
		current, err = sess.s.loader.Base(ctx, id, sess.req.BaseVersion, sess.req.PanelID, sess.req.Draft, sess.req.ID)
	case tools.ModeInvestigate:
		if has {
			current, err = sess.s.loader.Latest(ctx, id, sess.req.ID)
		}
	}
	if err != nil {
		return nil, sess.endForLoad(ctx, err)
	}
	return current, nil
}

func (sess *session) loadBuild(ctx context.Context) (*dashboards.Build, error) {
	if sess.state.Mode != tools.ModeCreate && sess.state.Mode != tools.ModeRevise {
		return nil, nil
	}
	build, found, err := sess.s.builds.Build(ctx, sess.id)
	if err != nil || !found {
		return nil, sess.failed(ctx, "could not load the build", err)
	}
	return &build, nil
}

func (sess *session) failed(ctx context.Context, what string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, dashboards.ErrNotFound) {
		return sess.end(ctx, endSpec{failure: revisions.FailureNotFound})
	}
	sess.s.failure(ctx, "run session build store failed", "run_session_build_failed", err, sess.req)
	return fmt.Errorf("%s: %w", what, err)
}

func (sess *session) refreshBuild(ctx context.Context) {
	build, found, err := sess.s.builds.Build(ctx, sess.id)
	switch {
	case err != nil:
		sess.s.failure(ctx, "run session could not read the build", "run_session_build_failed", err, sess.req)
	case found:
		sess.state.Build = buildProgress(build)
	default:
		sess.state.Build = nil
	}
}

func (sess *session) rebase(ctx context.Context) (bool, error) {
	done := sess.rebased
	if done == nil || done.used {
		if sess.mayRebase {
			return false, errRebaseOutside
		}
		return false, nil
	}
	done.used = true
	if errors.Is(done.err, dashboards.ErrBuildChanged) {
		return false, nil
	}
	if done.err != nil {
		return false, sess.failed(ctx, "could not rebase the build", done.err)
	}
	if done.rebased {
		sess.recordRebase(done.onto)
	}
	return done.rebased, nil
}

func (sess *session) noteUnusedRebase() {
	if done := sess.rebased; done != nil && !done.used && done.err == nil && done.rebased {
		done.used = true
		sess.recordRebase(done.onto)
	}
}

func (sess *session) recordRebase(onto int) {
	sess.record(revisions.Step{At: time.Now(), Phase: tools.PhaseSave, Tool: stopTool, Status: "ok", Message: fmt.Sprintf("Rebased onto version %d", onto)})
}

func (sess *session) rebaseAndCommit(ctx context.Context) (commit dashboards.Commit, committed bool, err error) {
	rebased, err := sess.rebase(ctx)
	if err != nil || sess.ended || !rebased {
		return dashboards.Commit{}, false, err
	}
	commit, err = sess.s.builds.CommitBuild(ctx, sess.req.RequestedBy, sess.id, sess.req.ClaimEpoch)
	var conflict *dashboards.ConflictError
	var required *dashboards.ProposalRequiredError
	switch {
	case errors.As(err, &conflict):
		return dashboards.Commit{}, false, nil
	case errors.As(err, &required):
		return dashboards.Commit{}, false, err
	case err != nil:
		return dashboards.Commit{}, false, sess.failed(ctx, "could not save the build", err)
	}
	return commit, true, nil
}

func (sess *session) settleByCommit(commit dashboards.Commit) {
	switch {
	case commit.Draft != nil:
		sess.state.Settled = Settled{Kind: settledDrafted}
		return
	case commit.Proposal != nil:
		sess.state.Settled = Settled{Kind: settledProposed}
		return
	}
	sess.state.Settled = Settled{Kind: settledSaved, Version: commit.Version.Number}
	sess.state.Committed = commit.Dashboard.ID
}

func (sess *session) restartFromLatest(ctx context.Context) error {
	if held, err := sess.holdsDraft(ctx); err != nil || held {
		if err != nil {
			return sess.failed(ctx, "could not read the build", err)
		}
		return sess.end(ctx, endSpec{failure: revisions.FailureDraftConflict, step: "Stopped: " + revisions.FailureMessage(revisions.FailureDraftConflict, sess.req.Source)})
	}
	if err := sess.s.builds.DiscardBuild(ctx, sess.id, sess.req.ClaimEpoch); err != nil {
		return sess.failed(ctx, "could not discard the build", err)
	}
	if sess.state.Restarts >= maxRestarts {
		return sess.end(ctx, endSpec{failure: revisions.FailureConflict, step: "Stopped: " + revisions.FailureMessage(revisions.FailureConflict, sess.req.Source)})
	}
	id, _, err := sess.dashboardID()
	if err != nil {
		return fmt.Errorf("run session: dashboard id: %w", err)
	}
	latest, err := sess.s.dashboards.LatestVersion(ctx, id)
	if err != nil {
		return sess.failed(ctx, "could not read the latest version", err)
	}
	sess.state.Restarts++
	sess.state.restart()
	sess.state.beginSession(latest)
	sess.state.Build = nil
	return nil
}

func (sess *session) holdsDraft(ctx context.Context) (bool, error) {
	build, found, err := sess.s.builds.Build(ctx, sess.id)
	return found && build.Unsaved, err
}

func (sess *session) resolveConflict(ctx context.Context) (restarted bool, err error) {
	commit, committed, err := sess.rebaseAndCommit(ctx)
	if err != nil || sess.ended {
		return false, err
	}
	if committed {
		sess.settleByCommit(commit)
		sess.state.Build = nil
		return false, nil
	}
	if err := sess.restartFromLatest(ctx); err != nil {
		return false, err
	}
	return !sess.ended, nil
}

func (sess *session) commit(ctx context.Context) (restarted bool, err error) {
	commit, err := sess.s.builds.CommitBuild(ctx, sess.req.RequestedBy, sess.id, sess.req.ClaimEpoch)
	var conflict *dashboards.ConflictError
	var required *dashboards.ProposalRequiredError
	switch {
	case err == nil:
		sess.settleByCommit(commit)
		sess.state.Build = nil
		return false, nil
	case errors.Is(err, dashboards.ErrBuildNotFound):
		return false, nil
	case errors.As(err, &required):
		return false, err
	case !errors.As(err, &conflict):
		return false, sess.failed(ctx, "could not save the build", err)
	}
	return sess.resolveConflict(ctx)
}

func briefTask(req revisions.Request, mode tools.Mode) brief.Task {
	var observations []string
	if run, err := tools.RunFor(req); err == nil {
		observations = run.Observations
	}
	return brief.Task{
		Observations: observations,
		Mode:         mode, Source: req.Source, Prompt: strings.TrimSpace(req.Prompt), PanelID: req.PanelID,
		From: req.From, To: req.To, ContinueNote: req.ContinueNote, Continues: req.Continues, Attempt: req.Attempt,
		Investigation: req.Investigation, TimeZone: req.TimeZone, AsOf: req.AsOf,
		Pointer:     brief.Pointer{Anchor: req.Anchor, BlockID: req.BlockID, ObservationID: observationOf(req), ThreadAsk: req.ThreadAsk},
		Datasources: req.DatasourceUIDs, Services: req.Services, BuildNew: req.BuildNew, KindChanges: req.KindChanges(), StartsThreads: req.MayStartThreads(), Context: req.Context, MayAsk: req.MayAsk,
	}
}

func observationOf(req revisions.Request) string {
	if req.SubjectObservationID != "" {
		return req.SubjectObservationID
	}
	return req.ObservationID
}

func (s *Service) Brief(ctx context.Context, req revisions.Request, reason string) (tools.BriefAnswer, error) {
	why, ok := brief.ParseReason(reason)
	if !ok {
		return tools.BriefAnswer{}, tools.ErrInvalidReason
	}
	writes, err := s.runWrites(ctx, req)
	if err != nil {
		return tools.BriefAnswer{}, err
	}
	access := tools.RunAccess(req, writes)
	health := s.statuses.Health(datasource.WithAccess(ctx, access))
	everyone := s.everyoneReads(datasource.WithAccess(ctx, access))
	var answer tools.BriefAnswer
	ended := false
	err = s.with(ctx, req, func(ctx context.Context, sess *session) error {
		var err error
		answer, err = sess.brief(ctx, why, health, everyone)
		ended = sess.ended
		return err
	})
	if errors.Is(err, errRunNotRunning) || (err == nil && ended) {
		return tools.BriefAnswer{}, tools.ErrRunEnded
	}
	if err == nil && answer.Brief != nil {
		answer.Brief.RunInput = s.inputOf(ctx, req, writes, access)
		answer.Brief.Request.ThreadContext = transcript.ThreadContextOf(answer.Brief.RunInput)
	}
	return answer, err
}

func (s *Service) Input(ctx context.Context, req revisions.Request) *transcript.RunInput {
	writes, err := s.runWrites(ctx, req)
	if err != nil {
		s.failure(ctx, "run session could not read where the run writes, so its input is left out", "run_input_unbuilt", err, req)
		return nil
	}
	return s.inputOf(ctx, req, writes, tools.RunAccess(req, writes))
}

func (s *Service) inputOf(ctx context.Context, req revisions.Request, writes tools.RunWrites, access datasource.Access) *transcript.RunInput {
	in := s.runInput(ctx, req, writes, access)
	s.keepSeen(ctx, req, in)
	return in
}

func (s *Service) keepSeen(ctx context.Context, req revisions.Request, in *transcript.RunInput) {
	if in == nil || in.Seen == nil {
		return
	}
	err := s.with(context.WithoutCancel(ctx), req, func(_ context.Context, sess *session) error {
		sess.state.Seen = in.Seen
		return nil
	})
	if err != nil && !errors.Is(err, errRunNotRunning) {
		s.failure(ctx, "run session could not keep what the run has seen", "run_seen_unkept", err, req)
	}
}

func (s *Service) runInput(ctx context.Context, req revisions.Request, writes tools.RunWrites, access datasource.Access) *transcript.RunInput {
	if s.input == nil {
		return nil
	}
	in, err := s.buildInput(datasource.WithAccess(auth.WithPrincipal(ctx, req.RequestedBy), access), req, writes, access)
	if errors.Is(err, transcript.ErrNoInput) {
		return nil
	}
	if err != nil {
		s.logger.WarnContext(ctx, "the run's input could not be built, so its brief carries the request alone", logattrs.Failure("run_input_unbuilt", err, slog.String("agent_request_id", req.ID))...)
		return nil
	}
	return &in
}

func (s *Service) buildInput(ctx context.Context, req revisions.Request, writes tools.RunWrites, access datasource.Access) (transcript.RunInput, error) {
	id, err := db.ParseUUID(req.ID)
	if err != nil {
		return transcript.RunInput{}, err
	}
	q := s.db.Queries()
	run, err := revisions.LoadRun(ctx, q, id)
	if err != nil {
		return transcript.RunInput{}, fmt.Errorf("read the run: %w", err)
	}
	src, err := transcript.SourceOf(run, req, writes.Folders, access)
	if err != nil {
		return transcript.RunInput{}, err
	}
	return s.input.Build(ctx, q, src)
}

func (s *Service) everyoneReads(ctx context.Context) func(uid string) bool {
	if s.datasources == nil {
		return nil
	}
	shared := map[string]bool{}
	for _, in := range s.datasources.Visible(ctx) {
		shared[in.UID] = in.UID != auditsource.UID && in.Audience != datasource.AudienceAdmins
	}
	return func(uid string) bool { return shared[uid] }
}

func (sess *session) brief(ctx context.Context, why brief.Reason, health []datasource.Status, everyone func(string) bool) (tools.BriefAnswer, error) {
	mode := sess.state.Mode
	task := briefTask(sess.req, mode)
	task.Withheld = tools.Withheld(sess.access)
	task.Knowledge = sess.knowledge(ctx, task)
	var err error
	if task.Questions, err = sess.settledQuestions(ctx); err != nil {
		return tools.BriefAnswer{}, err
	}
	current, build, restarted, err := sess.settleBuildOnLatest(ctx)
	if err != nil || sess.ended {
		return tools.BriefAnswer{}, err
	}
	switch {
	case sess.state.Settled.Kind == settledSaved:
		why = brief.Saved
	case restarted:
		why = brief.Conflict
	case sess.state.Resumes && why == brief.Fresh:
		why = brief.Answered
	case build != nil && why == brief.Fresh:
		why = brief.ResumeReason(task, build.CarriedFrom.Valid)
	}
	parent := 0
	if current != nil {
		parent = current.Number
	}
	sess.state.beginSession(parent)
	sess.state.Build = nil
	if build != nil {
		sess.state.Build = buildProgress(*build)
	}
	view := brief.View{Current: current, Build: build}
	structured := brief.Structured(health, everyone, task, view, sess.req.Draft)
	resume, err := sess.savedConversation(ctx, why)
	if err != nil {
		return tools.BriefAnswer{}, err
	}
	return tools.BriefAnswer{Reason: string(why), Build: sess.state.Build, Brief: &structured, AgentState: sess.state.Agent, Resume: resume}, nil
}

func (sess *session) knowledge(ctx context.Context, task brief.Task) []tools.BriefKnowledge {
	if sess.s.knowledge == nil || task.Mode == tools.ModeSuggest {
		return nil
	}
	found, err := sess.s.knowledge.Relevant(ctx, sess.access.By, task.Services, task.Prompt)
	if err != nil {
		if ctx.Err() == nil {
			sess.s.logger.WarnContext(ctx, "run starts without knowledge", logattrs.Failure("knowledge_read_failed", err, slog.String("agent_request_id", sess.req.ID))...)
		}
		return nil
	}
	out := make([]tools.BriefKnowledge, 0, len(found))
	for _, k := range found {
		out = append(out, tools.BriefKnowledge{ID: k.ID, Kind: k.Kind, Title: k.Title, Services: k.Services})
	}
	return out
}

func (sess *session) settleBuildOnLatest(ctx context.Context) (current *brief.Revision, build *dashboards.Build, restarted bool, err error) {
	for {
		if current, err = sess.loadCurrent(ctx); err != nil || sess.ended {
			return nil, nil, false, err
		}
		if build, err = sess.loadBuild(ctx); err != nil || sess.ended {
			return nil, nil, false, err
		}
		if sess.state.Mode != tools.ModeRevise || build == nil || current == nil || build.BaseVersion == current.Number {
			return current, build, restarted, nil
		}
		rebased, err := sess.rebase(ctx)
		if err != nil || sess.ended {
			return nil, nil, false, err
		}
		if rebased {
			continue
		}
		if err := sess.restartFromLatest(ctx); err != nil || sess.ended {
			return nil, nil, false, err
		}
		restarted = true
	}
}

func (s *Service) NoteAgent(ctx context.Context, req revisions.Request, in tools.AgentReport) error {
	err := s.with(ctx, req, func(ctx context.Context, sess *session) error {
		if in.State != nil {
			sess.state.Agent = keptAgentState(*in.State)
			if err := sess.noteResumed(ctx); err != nil {
				return err
			}
		}
		if in.Task != nil && sess.state.Mode == tools.ModeInvestigate && sess.state.Task == route.Full {
			sess.state.Task = *in.Task
		}
		for _, step := range in.Steps {
			if message := claims.CleanText(step.Message, maxMessageRunes); message != "" {
				tool := cmp.Or(claims.CleanText(step.Tool, maxStepToolRunes), stopTool)
				sess.record(revisions.Step{At: time.Now(), Phase: step.Phase, Tool: tool, Status: step.Status, Message: message, Budget: keptBudget(step.Budget)})
			}
		}
		return nil
	})
	if errors.Is(err, errRunNotRunning) {
		return tools.ErrRunEnded
	}
	return err
}

func keptBudget(in *tools.StepBudget) *revisions.StepBudget {
	if in == nil || in.From < 0 || in.To <= in.From || in.Ceiling < in.To || in.Ceiling > maxReportedCallLimit {
		return nil
	}
	kept := &revisions.StepBudget{From: in.From, To: in.To, Ceiling: in.Ceiling}
	for _, id := range in.Hypotheses {
		if id = claims.CleanText(id, tools.MaxHypothesisIDRunes); id != "" && len(kept.Hypotheses) < tools.MaxHypotheses {
			kept.Hypotheses = append(kept.Hypotheses, id)
		}
	}
	return kept
}

func keptAgentState(in tools.AgentState) *tools.AgentState {
	var kept tools.AgentState
	if !isNull(in.Session) {
		kept.Session = in.Session
	}
	if !isNull(in.Carry) {
		kept.Carry = in.Carry
	}
	if kept.Session == nil && kept.Carry == nil {
		return nil
	}
	return &kept
}

func (s *Service) NoteUsage(ctx context.Context, req revisions.Request, u revisions.Usage) (stop bool, err error) {
	err = s.with(ctx, req, func(ctx context.Context, sess *session) error {
		sess.state.noteModel(u)
		limit, err := s.runCostLimit(ctx, &sess.state)
		if err != nil || !s.overCostLimit(agentCapped(limit, req), sess.state.spentBefore(), sess.state.usage()) {
			return err
		}
		stop = true
		return sess.end(ctx, endSpec{failure: revisions.FailureBudgetExhausted, step: "Stopped: " + revisions.FailureMessage(revisions.FailureBudgetExhausted, req.Source)})
	})
	if errors.Is(err, errRunNotRunning) {
		return true, nil
	}
	return stop, err
}

func (s *Service) Finish(ctx context.Context, req revisions.Request, in tools.RunFinish) (tools.RunFinished, error) {
	failure := revisions.FailureCode(in.FailureCode)
	switch {
	case in.Outcome != outcomeDone && in.Outcome != outcomeFailed:
		return tools.RunFinished{}, claims.ErrInvalidOutcome
	case failure != "" && (in.Outcome != outcomeFailed || !slices.Contains(loopFailures, failure) && !slices.Contains(guardFailures, failure)):
		return tools.RunFinished{}, tools.ErrInvalidFailureCode
	case in.Commit && in.Outcome != outcomeDone:
		return tools.RunFinished{}, tools.ErrCommitNeedsSuccess
	}
	var out tools.RunFinished
	err := s.with(ctx, req, func(ctx context.Context, sess *session) error {
		var err error
		out, err = sess.finishRun(ctx, failure, in)
		return err
	})
	if errors.Is(err, errRunNotRunning) {
		return s.settledAnswer(ctx, req)
	}
	return out, err
}

func (s *Service) settledAnswer(ctx context.Context, req revisions.Request) (tools.RunFinished, error) {
	id, err := db.ParseUUID(req.ID)
	if err != nil {
		return tools.RunFinished{}, claims.ErrNotYourRun
	}
	row, err := s.runs.GetByID(ctx, id)
	if err != nil {
		return tools.RunFinished{}, err
	}
	if !revisions.State(row.State).Terminal() || int(row.ClaimEpoch) != req.ClaimEpoch {
		return tools.RunFinished{}, claims.ErrNotYourRun
	}
	return finishedOf(row, false), nil
}

func (sess *session) finishRun(ctx context.Context, failure revisions.FailureCode, in tools.RunFinish) (tools.RunFinished, error) {
	row, err := sess.currentRow(ctx)
	if errors.Is(err, revisions.ErrLeaseLost) {
		return sess.settled(ctx)
	}
	if err != nil {
		return tools.RunFinished{}, err
	}
	if in.Usage != nil {
		sess.state.noteModel(*in.Usage)
	}
	if in.Commit && sess.state.Mode != tools.ModeInvestigate && sess.state.Mode != tools.ModeSuggest {
		restarted, err := sess.commit(ctx)
		switch {
		case err != nil:
			return tools.RunFinished{}, err
		case sess.ended:
			return finishedOf(sess.endedRow, false), nil
		case restarted:
			return finishedOf(row, true), nil
		}
	}
	if err := sess.finish(ctx, row, sess.endingOf(failure, in), nil); err != nil {
		if errors.Is(err, revisions.ErrLeaseLost) {
			return sess.settled(ctx)
		}
		return tools.RunFinished{}, err
	}
	return finishedOf(sess.endedRow, false), nil
}

func (sess *session) endingOf(failure revisions.FailureCode, in tools.RunFinish) revisions.Ending {
	ending := revisions.Ending{Usage: sess.state.storedUsage(sess.s.prices), Wrote: sess.state.Wrote}
	switch {
	case in.Outcome == outcomeFailed && slices.Contains(guardFailures, failure):
		ending.Failure, ending.Message = failure, revisions.FailureMessage(failure, sess.req.Source)
		if failure == revisions.FailureValidationExhausted {
			ending.Message = revisions.ValidationExhaustedMessage(sess.req.Source, sess.state.rejection())
		}
		if message := claims.CleanText(in.Message, maxMessageRunes); message != "" {
			ending.Message = message
		}
	case in.Outcome == outcomeFailed && failure != "":
		ending.Failure, ending.Message = failure, revisions.FailureMessage(failure, sess.req.Source)
	case in.Outcome == outcomeFailed:
		ending.Failure = revisions.FailureAgentFailed
		if ending.Message = claims.CleanText(in.Message, maxMessageRunes); ending.Message == "" {
			ending.Message = silentFailure
		}
	case sess.state.Mode == tools.ModeSuggest:
		ending.Suggestion = sess.state.Suggestion
	}
	return ending
}

func (sess *session) settled(ctx context.Context) (tools.RunFinished, error) {
	out, err := sess.s.settledAnswer(ctx, sess.req)
	if err == nil {
		sess.ended = true
	}
	return out, err
}

func finishedOf(row revisions.Run, restarted bool) tools.RunFinished {
	out := tools.RunFinished{State: row.State, ResultKind: string(revisions.ReportedResultKind(row.ResultKind, row.ObservationID)), Restarted: restarted}
	if row.ResultVersion.Valid {
		version := int(row.ResultVersion.Int32)
		out.ResultVersion = &version
	}
	if row.FailureCode.Valid {
		out.FailureCode = &row.FailureCode.String
	}
	return out
}
