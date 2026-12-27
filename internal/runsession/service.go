package runsession

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/brief"
	"github.com/observebase/observebase/internal/agent/route"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/llm/pricing"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/transcript"
)

const (
	maxRestarts = 1
	maxRebases  = 3
)

var (
	errRunNotRunning = errors.New("the run is not running at this attempt")
	errRebaseOutside = errors.New("the build needs a rebase outside the session transaction")
)

type slots chan struct{}

func (l slots) acquire(ctx context.Context) (release func(), err error) {
	select {
	case l <- struct{}{}:
		return sync.OnceFunc(func() { <-l }), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type Builds interface {
	Build(ctx context.Context, requestID pgtype.UUID) (dashboards.Build, bool, error)
	CommitBuild(ctx context.Context, by auth.Principal, requestID pgtype.UUID, claimEpoch int) (dashboards.Commit, error)
	DiscardBuild(ctx context.Context, requestID pgtype.UUID, claimEpoch int) error
	RebaseBuildOutsideTransactions(ctx context.Context, by auth.Principal, requestID pgtype.UUID, claimEpoch int) (int, bool, error)
}

type Dashboards interface {
	brief.DashboardReader
	LatestVersion(ctx context.Context, id pgtype.UUID) (int, error)
}

type Statuses interface {
	Health(ctx context.Context) []datasource.Status
}

type Datasources interface {
	Visible(ctx context.Context) []datasource.Instance
}

type Config struct {
	DB          *db.DB
	Runs        *revisions.Service
	Claims      *claims.Service
	Builds      Builds
	Dashboards  Dashboards
	Imports     brief.ImportReader
	Statuses    Statuses
	Datasources Datasources
	Steps       revisions.StepRecorder
	Prices      pricing.Table
	Settings    Settings
	Input       *transcript.Builder
	Knowledge   Knowledge
	Logger      *slog.Logger
}

type Knowledge interface {
	Relevant(ctx context.Context, by auth.Principal, services []string, text string) ([]knowledge.Summary, error)
}

type Settings interface {
	For(ctx context.Context) (config.WorkspaceSettings, error)
}

type Service struct {
	db          *db.DB
	runs        *revisions.Service
	claims      *claims.Service
	builds      Builds
	dashboards  Dashboards
	loader      brief.Loader
	statuses    Statuses
	datasources Datasources
	steps       revisions.StepRecorder
	prices      pricing.Table
	settings    Settings
	input       *transcript.Builder
	knowledge   Knowledge
	logger      *slog.Logger
	inFlight    slots
	runLocks    runLocks
}

func New(c Config) *Service {
	if c.DB == nil || c.Runs == nil || c.Claims == nil || c.Builds == nil || c.Dashboards == nil || c.Statuses == nil || c.Steps == nil {
		panic("runsession.New needs a database, the runs and claims services, builds, dashboards, datasource statuses and a step recorder")
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return &Service{
		db: c.DB, runs: c.Runs, claims: c.Claims, builds: c.Builds, dashboards: c.Dashboards,
		loader:   brief.Loader{Dashboards: c.Dashboards, Imports: c.Imports, Logger: c.Logger},
		statuses: c.Statuses, datasources: c.Datasources, steps: c.Steps, prices: c.Prices, settings: c.Settings, input: c.Input, knowledge: c.Knowledge, logger: c.Logger,
		inFlight: make(slots, max(1, c.DB.Stat().MaxConns()/2)),
	}
}

type session struct {
	s        *Service
	q        *dbsqlc.Queries
	req      revisions.Request
	id       pgtype.UUID
	state    State
	loaded   []byte
	steps    []revisions.Step
	evidence []revisions.EvidenceQuery
	ended    bool
	endedBy  *endSpec
	endedRow revisions.Run
	access   datasource.Access
	writes   tools.RunWrites
	seen     *transcript.Bookmark

	rebased   *rebaseResult
	mayRebase bool
}

type rebaseResult struct {
	onto    int
	rebased bool
	err     error
	used    bool
}

func (s *Service) with(ctx context.Context, req revisions.Request, fn func(ctx context.Context, sess *session) error) error {
	id, err := db.ParseUUID(req.ID)
	if err != nil {
		return fmt.Errorf("run session: run id: %w", err)
	}
	unlock, err := s.runLocks.acquire(ctx, runKey{id: id.Bytes, attempt: req.Attempt})
	if err != nil {
		return err
	}
	defer unlock()
	releaseSlot, err := s.inFlight.acquire(ctx)
	if err != nil {
		return err
	}
	defer releaseSlot()
	ctx = origin.With(auth.WithPrincipal(ctx, req.RequestedBy), req.WriteOrigin(origin.From(ctx)))
	writes, err := s.runWrites(ctx, req)
	if err != nil {
		return err
	}
	access := tools.RunAccess(req, writes)
	runCtx := datasource.WithAccess(ctx, access)
	var steps []revisions.Step
	var evidence []revisions.EvidenceQuery
	var done *rebaseResult
	var seen *transcript.Bookmark
	for rebases := 0; ; rebases++ {
		err = s.db.InTx(runCtx, func(q *dbsqlc.Queries) error {
			sess, err := s.open(runCtx, q, req, id)
			if err != nil {
				return err
			}
			sess.access, sess.writes = access, writes
			sess.rebased, sess.mayRebase = done, rebases < maxRebases
			if err := fn(runCtx, sess); err != nil {
				return err
			}
			sess.noteUnusedRebase()
			steps, evidence, seen = sess.steps, sess.evidence, sess.seen
			return sess.store(runCtx)
		})
		if !errors.Is(err, errRebaseOutside) {
			break
		}
		done = s.rebaseOutside(runCtx, req, id)
	}
	if err != nil {
		return err
	}
	if seen != nil {
		if err := transcript.MoveBookmark(context.WithoutCancel(runCtx), s.db.Queries(), *seen); err != nil {
			s.failure(ctx, "run session could not move the bookmark", "run_bookmark_unmoved", err, req)
		}
	}
	releaseSlot()
	unlock()
	for _, step := range steps {
		s.steps.RecordStep(context.WithoutCancel(ctx), req, step)
	}
	s.steps.LinkEvidence(context.WithoutCancel(ctx), req, evidence)
	return nil
}

func (s *Service) rebaseOutside(ctx context.Context, req revisions.Request, id pgtype.UUID) *rebaseResult {
	onto, rebased, err := s.builds.RebaseBuildOutsideTransactions(ctx, req.RequestedBy, id, req.ClaimEpoch)
	return &rebaseResult{onto: onto, rebased: rebased, err: err}
}

func (s *Service) open(ctx context.Context, q *dbsqlc.Queries, req revisions.Request, id pgtype.UUID) (*session, error) {
	if err := q.LockRunSession(ctx, id); err != nil {
		return nil, fmt.Errorf("lock run session: %w", err)
	}
	stored, err := q.GetRunSession(ctx, dbsqlc.GetRunSessionParams{ID: id, Attempt: httpapi.Int32(req.Attempt)})
	created := errors.Is(err, pgx.ErrNoRows)
	if created {
		stored, err = s.create(ctx, q, req, id)
	}
	if err != nil {
		return nil, err
	}
	if stored.Waits || int(stored.ClaimEpoch) != req.ClaimEpoch {
		return nil, errRunNotRunning
	}
	sess := &session{s: s, q: q, req: req, id: id}
	if !created {
		sess.loaded = stored.State
	}
	if err := json.Unmarshal(stored.State, &sess.state); err != nil {
		return nil, fmt.Errorf("decode run session: %w", err)
	}
	if sess.state.Settled.Kind == settledEnded {
		return nil, errRunNotRunning
	}
	sess.state.heldBy(req.ClaimEpoch)
	return sess, nil
}

func (s *Service) create(ctx context.Context, q *dbsqlc.Queries, req revisions.Request, id pgtype.UUID) (dbsqlc.GetRunSessionRow, error) {
	var none dbsqlc.GetRunSessionRow
	row, err := revisions.LoadRun(ctx, q, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (revisions.State(row.State).Terminal() || int(row.ClaimEpoch) != req.ClaimEpoch)) {
		return none, errRunNotRunning
	}
	if err != nil {
		return none, fmt.Errorf("get run for its session: %w", err)
	}
	initial, err := s.initialWithLimits(ctx, req, id)
	if err != nil {
		return none, err
	}
	attempt := httpapi.Int32(req.Attempt)
	before, err := priorSession(ctx, q, id, attempt)
	if err != nil {
		return none, err
	}
	initial.Agent = before.carried()
	initial.Reactions = before.Reactions
	initial.Before = before.Before
	initial.Resumes = before.Resumes
	initial.Wrote = before.Wrote || before.Writing > 0
	initial.Created = before.Created
	initial.Calls, initial.Earlier = before.Calls, before.Earlier
	if row.SavedVersion() {
		initial.Settled = Settled{Kind: settledSaved, Version: int(row.CommittedVersion.Int32)}
		initial.Committed = row.CommittedDashboardID.String()
	}
	if req.Attempt == 1 && req.Continues && seedsFromContinued(revisions.SourceOf(row), initial.Build) {
		if err := continuedFrom(ctx, q, id, &initial); err != nil {
			return none, err
		}
	}
	raw, err := json.Marshal(initial)
	if err != nil {
		return none, fmt.Errorf("encode run session: %w", err)
	}
	return dbsqlc.GetRunSessionRow{State: raw, ClaimEpoch: row.ClaimEpoch}, nil
}

func (s *Service) initialWithLimits(ctx context.Context, req revisions.Request, id pgtype.UUID) (State, error) {
	state, err := s.initial(ctx, req, id)
	if err != nil {
		return State{}, err
	}
	if _, err := s.runCostLimit(ctx, &state); err != nil {
		return State{}, err
	}
	return state, nil
}

func (s *Service) runCostLimit(ctx context.Context, state *State) (float64, error) {
	if state.MaxRunCostUSD != nil {
		return *state.MaxRunCostUSD, nil
	}
	limit := 0.0
	if s.settings != nil {
		workspace, err := s.settings.For(ctx)
		if err != nil {
			return 0, fmt.Errorf("read the run's workspace settings: %w", err)
		}
		limit = workspace.AgentRunMaxCostUSD
	}
	state.MaxRunCostUSD = &limit
	return limit, nil
}

func (s *Service) initial(ctx context.Context, req revisions.Request, id pgtype.UUID) (State, error) {
	run, err := tools.RunFor(req)
	if err != nil {
		return State{}, err
	}
	state := State{Mode: run.Mode}
	parent := 0
	switch {
	case run.Mode == tools.ModeSuggest:
		parent = req.BaseVersion
	case run.DashboardID != "":
		dashboardID, err := db.ParseUUID(run.DashboardID)
		if err != nil {
			return State{}, fmt.Errorf("run session: dashboard id: %w", err)
		}
		if parent, err = s.dashboards.LatestVersion(ctx, dashboardID); err != nil {
			return State{}, err
		}
	}
	if run.Build {
		build, found, err := s.builds.Build(ctx, id)
		if err != nil {
			return State{}, fmt.Errorf("get the run's build: %w", err)
		}
		if found {
			state.Build = buildProgress(build)
		}
	}
	state.beginSession(parent)
	return state, nil
}

func buildProgress(b dashboards.Build) *tools.BuildProgress {
	p := b.Progress()
	return &tools.BuildProgress{Saves: b.Saves, Panels: p.Panels, PlannedPanels: p.PlannedPanels}
}

func (sess *session) store(ctx context.Context) error {
	if err := sess.dropUsedConversation(ctx); err != nil {
		return err
	}
	sess.state.Live = sess.state.storedUsage(sess.s.prices)
	raw, err := json.Marshal(sess.state)
	if err != nil {
		return fmt.Errorf("encode run session: %w", err)
	}
	if bytes.Equal(raw, sess.loaded) {
		return nil
	}
	stored, err := sess.q.StoreRunSession(ctx, dbsqlc.StoreRunSessionParams{ID: sess.id, Attempt: httpapi.Int32(sess.req.Attempt), ClaimEpoch: httpapi.Int32(sess.req.ClaimEpoch), State: raw})
	if err != nil {
		return fmt.Errorf("store run session: %w", err)
	}
	if stored == 0 {
		return errRunNotRunning
	}
	return nil
}

func (sess *session) record(step revisions.Step) {
	sess.steps = append(sess.steps, step)
}

func (s *Service) Scope(ctx context.Context, req revisions.Request) (tools.Run, error) {
	run, err := tools.RunFor(req)
	if err != nil {
		return tools.Run{}, err
	}
	ended := false
	err = s.with(ctx, req, func(ctx context.Context, sess *session) error {
		run.ParentVersion = sess.state.ParentVersion
		run.Task, run.AllTools = sess.state.Task, sess.state.AllTools
		if run.Search {
			run.Task, run.AllTools = route.Search, false
		}
		run.ExistingChecked, run.Existing = sess.state.ExistingChecked, sess.state.Existing
		run.Access, run.WriteFolders = sess.access, sess.writes.Folders
		if run.Mode != tools.ModeSuggest {
			return nil
		}
		current, err := sess.loadCurrent(ctx)
		if err != nil || sess.ended {
			ended = sess.ended
			return err
		}
		run.Base = current.Spec
		return nil
	})
	if errors.Is(err, errRunNotRunning) || (err == nil && ended) {
		return tools.Run{}, tools.ErrRunEnded
	}
	return run, err
}

func (s *Service) Progress(ctx context.Context, req revisions.Request) (*tools.BuildProgress, error) {
	run, err := tools.RunFor(req)
	if err != nil || !run.Build {
		return nil, err
	}
	id, err := db.ParseUUID(req.ID)
	if err != nil {
		return nil, fmt.Errorf("run session: run id: %w", err)
	}
	build, found, err := s.builds.Build(ctx, id)
	if err != nil || !found {
		return nil, err
	}
	return buildProgress(build), nil
}

func (s *Service) failure(ctx context.Context, message string, code string, err error, req revisions.Request) {
	s.logger.ErrorContext(ctx, message, logattrs.Failure(code, err, slog.String("agent_request_id", req.ID))...)
}
