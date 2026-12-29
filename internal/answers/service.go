package answers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	savedDashboardSummary = "Saved from a finding"

	actionRunView audit.Action = "run.view"
)

var ErrNoObservations = errors.New("findings need an observation service")

type Service struct {
	store        *store
	access       *folders.Access
	dashboards   *dashboards.Service
	observations Observations
	threads      ThreadReader
	answerReads  AnswerReadRecorder
	names        DatasourceNames
	existing     ExistingResolver
	logger       *slog.Logger
}

func New(database *db.DB, access *folders.Access, dash *dashboards.Service, observations Observations, logger *slog.Logger) (*Service, error) {
	if observations == nil {
		return nil, ErrNoObservations
	}
	return &Service{store: &store{db: database}, access: access, dashboards: dash, observations: observations, logger: logger}, nil
}

func (s *Service) ReadThreadsWith(read ThreadReader) {
	s.threads = read
}

func (s *Service) RecordAnswerReadsWith(record AnswerReadRecorder) {
	s.answerReads = record
}

func (s *Service) NameDatasourcesWith(names DatasourceNames) {
	s.names = names
}

func (s *Service) readableNames(ctx context.Context, by auth.Principal, found ...Answer) map[string]string {
	if s.names == nil || !slices.ContainsFunc(found, func(f Answer) bool { return len(f.Coverage.datasources()) > 0 }) {
		return nil
	}
	return s.names(ctx, by)
}

type SaveInput struct {
	AgentRequestID  pgtype.UUID
	DashboardID     pgtype.UUID
	AskDashboardID  pgtype.UUID
	Existing        []ExistingItem
	FolderID        pgtype.UUID
	Title, Markdown string
	Evidence        []spec.Panel
	From, To        time.Time
	AsOf            *time.Time
	SuggestedChange string
	ObserveWorthy   bool
	Structured      Structured
	Unverified      []Unverified
	Claims          []Claim
	Coverage        Coverage
	Windows         map[string]Window
	ClaimEpoch      int
	Verdict         *alerts.VerdictOn
	Threads         []pgtype.UUID
}

func (s *Service) Save(ctx context.Context, by auth.Principal, in SaveInput) (Answer, bool, error) {
	if in.DashboardID.Valid && in.FolderID.Valid {
		return Answer{}, false, ErrPlacement
	}
	if in.DashboardID.Valid && in.AskDashboardID.Valid {
		return Answer{}, false, ErrAskPlacement
	}
	for _, id := range []pgtype.UUID{in.DashboardID, in.AskDashboardID} {
		if !id.Valid {
			continue
		}
		if err := s.viewable(ctx, by, id); err != nil {
			return Answer{}, false, err
		}
	}
	if err := s.store.checkThreads(ctx, in.AgentRequestID, in.Threads); err != nil {
		return Answer{}, false, err
	}
	if in.Evidence == nil {
		in.Evidence = []spec.Panel{}
	}
	conclusion := Conclusion{
		RunID: in.AgentRequestID, DashboardID: in.DashboardID, FolderID: in.FolderID,
		Title: in.Title, Markdown: in.Markdown, Evidence: in.Evidence, From: in.From, To: in.To, Windows: in.Windows, Causes: in.Structured.Causes,
	}
	conclude := func(q *dbsqlc.Queries) (pgtype.UUID, bool, error) {
		return s.observations.WriteConclusion(ctx, q, by, conclusion)
	}
	chatOnly, err := s.answersWithoutObservation(ctx, in.AgentRequestID)
	if err != nil {
		return Answer{}, false, err
	}
	if chatOnly {
		conclude = func(*dbsqlc.Queries) (pgtype.UUID, bool, error) { return pgtype.UUID{}, false, nil }
	}
	f, existing, err := s.store.insert(ctx, actor.In(ctx, by, in.AgentRequestID.String()), in, inheritingRestricted(ctx, in.AgentRequestID, conclude), s.holding(ctx, by))
	err = cmp.Or(err, actor.Resolve(ctx, s.store.db.Queries(), s.access.Sight(by), &f.Actor))
	return f, existing, err
}

func (s *Service) holding(ctx context.Context, by auth.Principal) hold {
	return func(q *dbsqlc.Queries, runID, observationID pgtype.UUID) error {
		return s.observations.HoldAnswer(ctx, q, by, runID, observationID)
	}
}

func inheritingRestricted(ctx context.Context, runID pgtype.UUID, next conclude) conclude {
	if !runID.Valid {
		return next
	}
	return func(q *dbsqlc.Queries) (pgtype.UUID, bool, error) {
		row, err := revisions.LoadRun(ctx, q, runID)
		if err != nil {
			return pgtype.UUID{}, false, fmt.Errorf("read the run of the answer: %w", err)
		}
		if _, err := revisions.InheritRestricted(ctx, q, row); err != nil {
			return pgtype.UUID{}, false, err
		}
		return next(q)
	}
}

func (s *Service) answersWithoutObservation(ctx context.Context, requestID pgtype.UUID) (bool, error) {
	if !requestID.Valid {
		return false, nil
	}
	observationID, err := s.store.runObservation(ctx, requestID)
	return !observationID.Valid, err
}

type SaveOutcome string

const (
	SaveCreated   SaveOutcome = "created"
	SaveUnchanged SaveOutcome = "unchanged"
)

func (s *Service) SaveAsObservation(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (Answer, SaveOutcome, error) {
	f, found, err := s.store.forRequest(ctx, requestID)
	if err == nil && !found {
		err = ErrNotFound
	}
	if err != nil {
		return Answer{}, "", err
	}
	id, err := db.ParseUUID(f.RowID)
	if err != nil {
		return Answer{}, "", err
	}
	public, err := db.ParseUUID(f.ID)
	if err != nil {
		return Answer{}, "", err
	}
	if _, _, err := s.pageOf(ctx, by, f).place(f); err != nil {
		return Answer{}, "", err
	}
	if !mayFile(by, f) {
		if f.Saved() {
			f, err = s.Get(ctx, by, public)
			return f, SaveUnchanged, err
		}
		return Answer{}, "", ErrRequesterOnly
	}
	conclusion, err := s.conclusionOf(ctx, f, requestID)
	if err != nil {
		return Answer{}, "", err
	}
	outcome, err := s.store.keepInObservation(ctx, id, requestID, func(q *dbsqlc.Queries) (pgtype.UUID, bool, error) {
		kept, err := folders.RunAnswerKeptWithAdmins(ctx, q, requestID)
		if err != nil {
			return pgtype.UUID{}, false, err
		}
		if kept && !conclusion.Into.Valid {
			if conclusion.FolderID, err = restrictedAnswerFolder(ctx, q, requestID); err != nil {
				return pgtype.UUID{}, false, err
			}
		}
		return s.observations.WriteConclusion(ctx, q, by, conclusion)
	}, s.holding(ctx, by))
	if err != nil {
		return Answer{}, "", err
	}
	f, err = s.Get(ctx, by, public)
	return f, outcome, err
}

func (s *Service) conclusionOf(ctx context.Context, f Answer, requestID pgtype.UUID) (Conclusion, error) {
	conclusion := Conclusion{RunID: requestID, Title: f.Title, Markdown: f.Markdown, Evidence: f.Evidence, From: f.From, To: f.To, Windows: f.Windows, Causes: f.Structured.Causes}
	var err error
	if f.DashboardID != "" {
		if conclusion.DashboardID, err = db.ParseUUID(f.DashboardID); err != nil {
			return Conclusion{}, err
		}
	}
	if conclusion.Into, err = s.store.observationAskedIn(ctx, requestID); err != nil {
		return Conclusion{}, err
	}
	return conclusion, nil
}

func restrictedAnswerFolder(ctx context.Context, q *dbsqlc.Queries, runID pgtype.UUID) (pgtype.UUID, error) {
	audit, err := folders.AuditFolderIn(ctx, q)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("find the Audit folder: %w", err)
	}
	folder, err := q.RestrictedAnswerFolder(ctx, dbsqlc.RestrictedAnswerFolderParams{RunID: runID, AuditFolderID: audit})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("read the folder only Admins read for an answer that read Admin-only data: %w", err)
	}
	if !folder.Valid {
		return pgtype.UUID{}, folders.ErrRestrictedAnswer
	}
	return folder, nil
}

func (s *Service) Get(ctx context.Context, by auth.Principal, id pgtype.UUID) (Answer, error) {
	f, err := s.load(ctx, by, id)
	if err != nil {
		return Answer{}, err
	}
	return f, nil
}

func (s *Service) load(ctx context.Context, by auth.Principal, id pgtype.UUID) (Answer, error) {
	f, err := s.store.get(ctx, id)
	if err != nil {
		return Answer{}, err
	}
	page := s.pageOf(ctx, by, f)
	placed, folder, abilities, err := page.readPlace(f)
	if err != nil {
		return f, err
	}
	if placed.Saved() {
		placed.Folder = &folder
	}
	placed.Abilities = abilities
	resolved, err := page.resolved(ctx, placed)
	if err != nil {
		return f, err
	}
	return resolved[0], nil
}

func (s *Service) Read(ctx context.Context, by auth.Principal, id pgtype.UUID) (Answer, error) {
	f, err := s.load(ctx, by, id)
	if errors.Is(err, ErrNotFound) {
		s.recordRefusedRead(ctx, f, id)
	}
	if err != nil {
		return Answer{}, err
	}
	if f.Saved() || s.answerReads == nil {
		return f, nil
	}
	run, err := db.ParseUUID(f.AgentRequestID)
	if err != nil {
		return Answer{}, fmt.Errorf("answer run id: %w", err)
	}
	s.answerReads(ctx, run)
	return f, nil
}

func refusedReadTarget(loaded Answer, asked pgtype.UUID) audit.Target {
	return audit.Target{Kind: "run", ID: cmp.Or(loaded.ID, asked.String())}
}

func (s *Service) recordRefusedRead(ctx context.Context, loaded Answer, asked pgtype.UUID) {
	target := refusedReadTarget(loaded, asked)
	err := audit.RecordNow(ctx, audit.Event{
		Action:  actionRunView,
		Outcome: audit.OutcomeDenied,
		Reason:  "not_found",
		Status:  http.StatusNotFound,
		Target:  target,
	})
	if err != nil && !errors.Is(err, audit.ErrNotInstalled) {
		s.logger.WarnContext(ctx, "refused read not recorded", logattrs.Failure("audit_record_failed", err, slog.String("answer_id", target.ID))...)
	}
}

func (s *Service) EvidenceDashboard(ctx context.Context, by auth.Principal, id pgtype.UUID) (Evidence, error) {
	f, err := s.Get(ctx, by, id)
	if err != nil {
		return Evidence{}, err
	}
	return Evidence{Dashboard: f.Spec(), Windows: f.Windows}, nil
}

func (s *Service) SaveAsDashboard(ctx context.Context, by auth.Principal, id pgtype.UUID) (dashboards.Dashboard, dashboards.Version, error) {
	f, err := s.Get(ctx, by, id)
	if err != nil {
		return dashboards.Dashboard{}, dashboards.Version{}, err
	}
	if !f.Saved() && !isRequester(by, f) && !by.Superuser() {
		return dashboards.Dashboard{}, dashboards.Version{}, ErrRequesterOnly
	}
	if len(f.Evidence) == 0 {
		return dashboards.Dashboard{}, dashboards.Version{}, ErrNoEvidence
	}
	run, err := runOf(f)
	if err != nil {
		return dashboards.Dashboard{}, dashboards.Version{}, err
	}
	raw, err := json.Marshal(f.Spec())
	if err != nil {
		return dashboards.Dashboard{}, dashboards.Version{}, fmt.Errorf("encode evidence dashboard: %w", err)
	}
	made, version, err := s.dashboards.CreateFromAnswer(ctx, by, raw, savedDashboardSummary, run)
	if err != nil {
		return dashboards.Dashboard{}, dashboards.Version{}, err
	}
	if err := s.store.attachChat(ctx, by, f.AgentRequestID, made.ID); err != nil {
		s.logger.WarnContext(ctx, "attach the chat to the dashboard made from its answer", logattrs.Failure("chat_attach_failed", err, slog.String("finding_id", f.RowID), slog.String("dashboard_id", made.ID))...)
	}
	return s.dashboards.Named(ctx, by, made, version, nil)
}

func runOf(f Answer) (pgtype.UUID, error) {
	if f.AgentRequestID == "" {
		return pgtype.UUID{}, nil
	}
	return db.ParseUUID(f.AgentRequestID)
}

func (f Answer) SavableBy(by auth.Principal) bool {
	return !f.Saved() && !f.observationHidden && !f.dashboardPurged && mayFile(by, f)
}

func mayFile(by auth.Principal, f Answer) bool {
	return isRequester(by, f) || (f.DashboardID != "" && by.Superuser())
}

func isRequester(by auth.Principal, f Answer) bool {
	return string(by.Kind) == f.RequestedBy.Kind && by.ID == f.RequestedBy.ID
}

func (s *Service) viewable(ctx context.Context, by auth.Principal, dashboardID pgtype.UUID) error {
	_, err := s.dashboardAccess(ctx, by, dashboardID)
	return err
}

func (s *Service) dashboardAccess(ctx context.Context, by auth.Principal, dashboardID pgtype.UUID) (folders.DashboardAccess, error) {
	access, err := s.access.Dashboard(ctx, by, dashboardID)
	switch {
	case errors.Is(err, folders.ErrNotFound), errors.Is(err, folders.ErrNoAccess), errors.Is(err, folders.ErrForbidden):
		return folders.DashboardAccess{}, ErrNotFound
	case err != nil:
		return folders.DashboardAccess{}, err
	case !access.Abilities.View:
		return folders.DashboardAccess{}, ErrNotFound
	}
	return access, nil
}
