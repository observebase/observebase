package answers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
)

type store struct {
	db *db.DB
}

type conclude func(q *dbsqlc.Queries) (id pgtype.UUID, created bool, err error)

type hold func(q *dbsqlc.Queries, runID, observationID pgtype.UUID) error

type answerParts struct {
	claims, windows, coverage, hypotheses, existing []byte
}

func encodeParts(in SaveInput) (answerParts, error) {
	var out answerParts
	var err error
	if out.claims, err = encodeClaims(in.Claims); err != nil {
		return answerParts{}, err
	}
	if out.windows, err = encodeWindows(in.Windows); err != nil {
		return answerParts{}, err
	}
	if out.coverage, err = encodeCoverage(in.Coverage); err != nil {
		return answerParts{}, err
	}
	if out.hypotheses, err = encodeHypotheses(in.Structured.Hypotheses); err != nil {
		return answerParts{}, err
	}
	if out.existing, err = encodeExisting(in.Existing); err != nil {
		return answerParts{}, err
	}
	return out, nil
}

func announce(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, in SaveInput, row dbsqlc.InsertFindingRow) error {
	if in.Verdict != nil {
		if err := alerts.GiveVerdict(ctx, q, by, *in.Verdict, row.RunID, row.ObservationID); err != nil {
			return err
		}
	}
	return appendCreated(ctx, q, by, row)
}

func (s *store) insert(ctx context.Context, by actor.Actor, in SaveInput, conclude conclude, hold hold) (Answer, bool, error) {
	cols, err := by.Columns()
	if err != nil {
		return Answer{}, false, err
	}
	evidence, err := json.Marshal(in.Evidence)
	if err != nil {
		return Answer{}, false, fmt.Errorf("encode evidence: %w", err)
	}
	cause := rootCauseColumns(in.Structured.RootCause)
	unverified, causes, err := encodeChecks(in)
	if err != nil {
		return Answer{}, false, err
	}
	parts, err := encodeParts(in)
	if err != nil {
		return Answer{}, false, err
	}
	var row dbsqlc.InsertFindingRow
	insert := func(q *dbsqlc.Queries) error {
		observationID, created, err := conclude(q)
		if err != nil {
			return err
		}
		var id pgtype.UUID
		if created {
			id = observationID
		}
		row, err = q.InsertFinding(ctx, dbsqlc.InsertFindingParams{
			ID:             id,
			RunID:          in.AgentRequestID,
			DashboardID:    in.DashboardID,
			AskDashboardID: in.AskDashboardID,
			ObservationID:  observationID,
			Title:          in.Title,
			Markdown:       in.Markdown,
			Evidence:       evidence,
			TimeFrom:       pgtype.Timestamptz{Time: in.From, Valid: true},
			TimeTo:         pgtype.Timestamptz{Time: in.To, Valid: true},
			CreatedByKind:  cols.Kind,
			CreatedByID:    cols.ID,
			CreatedByName:  cols.Name,
			Origin:         cols.Origin,
			OriginClient:   cols.Client,

			SuggestedChange: pgtype.Text{String: in.SuggestedChange, Valid: in.SuggestedChange != ""},
			ObserveWorthy:   in.ObserveWorthy,
			AsOf:            optionalTimestamp(in.AsOf),

			RootCauseComponent: cause.component,
			RootCauseKind:      cause.kind,
			RootCauseSummary:   cause.summary,
			Onset:              optionalTimestamp(in.Structured.Onset),
			Impact:             optionalText(in.Structured.Impact),
			Confidence:         optionalText(in.Structured.Confidence),
			RuledOut:           in.Structured.RuledOut,
			NextSteps:          in.Structured.NextSteps,
			NoIncident:         pgtype.Bool{Bool: true, Valid: in.Structured.NoIncident},
			Unverified:         unverified,
			Causes:             causes,
			Claims:             parts.claims,
			EvidenceWindows:    parts.windows,
			Coverage:           parts.coverage,
			Hypotheses:         parts.hypotheses,
			Existing:           parts.existing,
			ThreadIds:          in.Threads,
		})
		if err != nil {
			return err
		}
		if err := holdSaved(q, hold, row); err != nil {
			return err
		}
		return announce(ctx, q, by, in, row)
	}
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := insert(q); err != nil {
			return err
		}
		return recordRun(ctx, q, in)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		existing, found, err := s.forRequest(ctx, in.AgentRequestID)
		if err == nil && !found {
			err = fmt.Errorf("read the finding saved first for agent request %s: %w", in.AgentRequestID.String(), ErrNotFound)
		}
		return existing, true, err
	case db.IsForeignKeyViolation(err):
		return Answer{}, false, ErrNotFound
	case err != nil:
		return Answer{}, false, fmt.Errorf("insert finding: %w", err)
	}
	f, err := s.get(ctx, row.AnswerID)
	return f, false, err
}

func (s *store) checkThreads(ctx context.Context, run pgtype.UUID, threads []pgtype.UUID) error {
	if len(threads) == 0 {
		return nil
	}
	found, err := s.db.Queries().CountThreadsInChatOfRun(ctx, dbsqlc.CountThreadsInChatOfRunParams{RunID: run, ThreadIds: threads})
	if err != nil {
		return fmt.Errorf("read the threads an answer used: %w", err)
	}
	if int(found) != len(threads) {
		return ErrThreadNotInChat
	}
	return nil
}

func threadsOf(ids []pgtype.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

func holdSaved(q *dbsqlc.Queries, hold hold, row dbsqlc.InsertFindingRow) error {
	if !row.ObservationID.Valid || !row.RunID.Valid {
		return nil
	}
	return hold(q, row.RunID, row.ObservationID)
}

func appendCreated(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, row dbsqlc.InsertFindingRow) error {
	if !row.ObservationID.Valid {
		return audit.RecordCall(ctx, q, audit.Event{})
	}
	data := map[string]string{"title": row.Title}
	if row.RunID.Valid {
		data["agent_request_id"] = row.RunID.String()
	}
	owner, err := createdOwner(ctx, q, row)
	if err != nil {
		return err
	}
	_, err = activity.Append(ctx, q, activity.Entry{
		Type:     activity.TypeFindingCreated,
		TargetID: row.AnswerID,
		Owner:    owner,
		Actor:    by,
		Data:     data,
	}, nil)
	return err
}

func recordRun(ctx context.Context, q *dbsqlc.Queries, in SaveInput) error {
	if !in.AgentRequestID.Valid || in.ClaimEpoch == 0 {
		return nil
	}
	n, err := q.MarkRunFindingCommitted(ctx, dbsqlc.MarkRunFindingCommittedParams{ID: in.AgentRequestID, ClaimEpoch: httpapi.Int32(in.ClaimEpoch)})
	if err != nil {
		return fmt.Errorf("mark the run's answer committed: %w", err)
	}
	if n == 0 {
		return ErrRunLost
	}
	return nil
}

func (s *store) runObservation(ctx context.Context, requestID pgtype.UUID) (pgtype.UUID, error) {
	id, err := s.db.Queries().RunObservation(ctx, requestID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, fmt.Errorf("read run observation: %w", err)
	}
	return id, nil
}

func (s *store) observationAskedIn(ctx context.Context, requestID pgtype.UUID) (pgtype.UUID, error) {
	id, err := s.db.Queries().ObservationRunIsAskedIn(ctx, requestID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, fmt.Errorf("read the observation the run is asked in: %w", err)
	}
	return id, nil
}

func (s *store) keepInObservation(ctx context.Context, id, runID pgtype.UUID, conclude conclude, hold hold) (SaveOutcome, error) {
	var outcome SaveOutcome
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		keptAt, err := q.LockFinding(ctx, id)
		if err != nil {
			return err
		}
		if keptAt.Valid {
			outcome = SaveUnchanged
			return nil
		}
		observationID, _, err := conclude(q)
		if err != nil {
			return err
		}
		outcome = SaveCreated
		if err := q.KeepFindingInObservation(ctx, dbsqlc.KeepFindingInObservationParams{ID: id, ObservationID: observationID}); err != nil {
			return err
		}
		return hold(q, runID, observationID)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", ErrNotFound
	case err != nil:
		return "", fmt.Errorf("save finding as observation: %w", err)
	}
	return outcome, nil
}

func (s *store) get(ctx context.Context, id pgtype.UUID) (Answer, error) {
	row, err := s.db.Queries().GetFinding(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Answer{}, ErrNotFound
	case err != nil:
		return Answer{}, fmt.Errorf("get finding: %w", err)
	}
	f, err := answerOf(row.Answer, row.ObservationFolderID, row.RequestTo, requester(row.RequestedByKind.String, row.RequestedByID))
	f.SharedIn, f.Restricted = row.RequestThreadMessageID, row.KeptWithAdmins
	return withAskOn(f, row.Answer.AskDashboardID, row.AskDashboardTitle), err
}

func (s *store) forRequest(ctx context.Context, requestID pgtype.UUID) (Answer, bool, error) {
	found, err := s.forRequests(ctx, []pgtype.UUID{requestID})
	if err != nil || len(found) == 0 {
		return Answer{}, false, err
	}
	return found[0], true, nil
}

func (s *store) forRequests(ctx context.Context, requestIDs []pgtype.UUID) ([]Answer, error) {
	rows, err := s.db.Queries().ListFindingsByAgentRequest(ctx, requestIDs)
	if err != nil {
		return nil, fmt.Errorf("list findings of agent requests: %w", err)
	}
	found := make([]Answer, len(rows))
	for i, row := range rows {
		f, err := answerOf(row.Answer, row.ObservationFolderID, pgtype.Timestamptz{}, requester(row.RequestedByKind, row.RequestedByID))
		if err != nil {
			return nil, err
		}
		f.SharedIn, f.Restricted = row.RequestThreadMessageID, row.KeptWithAdmins
		found[i] = withAskOn(f, row.Answer.AskDashboardID, row.AskDashboardTitle)
	}
	return found, nil
}

func withAskOn(f Answer, id pgtype.UUID, title pgtype.Text) Answer {
	if id.Valid && title.Valid {
		f.AskOnID, f.AskOnTitle = id.String(), title.String
	}
	return f
}

func createdOwner(ctx context.Context, q *dbsqlc.Queries, row dbsqlc.InsertFindingRow) (activity.Owner, error) {
	kept, err := folders.RunAnswerKeptWithAdmins(ctx, q, row.RunID)
	if err != nil || !kept {
		return activityOwner(row.DashboardID, row.ObservationID), err
	}
	return activity.OnObservation(row.ObservationID), nil
}

func activityOwner(dashboardID, observationID pgtype.UUID) activity.Owner {
	if dashboardID.Valid {
		return activity.OnDashboard(dashboardID)
	}
	return activity.OnObservation(observationID)
}

func requester(kind string, id pgtype.UUID) Author {
	if !id.Valid {
		return Author{}
	}
	return Author{Kind: kind, ID: id.String()}
}

func answerOf(r dbsqlc.Answer, observationFolder pgtype.UUID, requestTo pgtype.Timestamptz, requestedBy Author) (Answer, error) {
	f := Answer{
		ID:          r.AnswerID.String(),
		RowID:       r.ID.String(),
		Title:       r.Title,
		Markdown:    r.Markdown,
		From:        r.TimeFrom.Time.UTC(),
		To:          r.TimeTo.Time.UTC(),
		AsOf:        timeOf(r.AsOf),
		CreatedAt:   r.CreatedAt.Time.UTC(),
		CreatedBy:   Author{Kind: r.CreatedByKind, ID: r.CreatedByID.String(), Name: r.CreatedByName},
		RequestedBy: requestedBy,

		SuggestedChange: r.SuggestedChange.String,
		ObserveWorthy:   r.ObserveWorthy,
		Structured:      StructuredOf(r),
		Unverified:      UnverifiedOf(r.Unverified),
		Claims:          claimsOf(r.Claims),
		Coverage:        coverageOf(r.Coverage),
		Windows:         windowsOf(r.EvidenceWindows),
		Existing:        existingOf(r.Existing),
		Threads:         threadsOf(r.ThreadIds),
		Actor: actor.FromColumns(actor.Columns{
			Kind: r.CreatedByKind, ID: r.CreatedByID, Name: r.CreatedByName,
			Origin: r.Origin, Client: r.OriginClient, RunID: r.RunID,
		}),
	}
	if err := json.Unmarshal(r.Evidence, &f.Evidence); err != nil {
		return Answer{}, fmt.Errorf("decode evidence of finding %s: %w", f.RowID, err)
	}
	if r.ObservationID.Valid {
		f.ObservationID = r.ObservationID.String()
	}
	if r.RunID.Valid {
		f.AgentRequestID = r.RunID.String()
	}
	if r.DashboardID.Valid {
		f.DashboardID = r.DashboardID.String()
	} else if observationFolder.Valid {
		f.FolderID = observationFolder.String()
	}
	if requestTo.Valid {
		t := requestTo.Time.UTC()
		f.RequestTo = &t
	}
	return f, nil
}

func (s *store) attachChat(ctx context.Context, by auth.Principal, runID, dashboardID string) error {
	run, err := db.ParseUUID(runID)
	if err != nil {
		return nil
	}
	dashboard, err := db.ParseUUID(dashboardID)
	if err != nil {
		return fmt.Errorf("read the made dashboard id: %w", err)
	}
	owner, err := db.ParseUUID(by.ID)
	if err != nil {
		return fmt.Errorf("read the caller id: %w", err)
	}
	err = s.db.Queries().AttachRunChatToDashboard(ctx, dbsqlc.AttachRunChatToDashboardParams{
		DashboardID: dashboard, RunID: run, OwnerKind: string(by.Kind), OwnerID: owner,
	})
	if err != nil {
		return fmt.Errorf("attach the chat to the dashboard made from its answer: %w", err)
	}
	return nil
}

func optionalTimestamp(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}

func timeOf(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	at := t.Time.UTC()
	return &at
}

func optionalText(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}

func encodeChecks(in SaveInput) (unverified, causes []byte, err error) {
	if unverified, err = encodeUnverified(in.Unverified); err != nil {
		return nil, nil, err
	}
	causes, err = encodeCauses(in.Structured.Causes)
	return unverified, causes, err
}

type causeColumns struct{ component, kind, summary pgtype.Text }

func rootCauseColumns(c *RootCause) causeColumns {
	if c == nil {
		return causeColumns{}
	}
	return causeColumns{component: optionalText(c.Component), kind: optionalText(c.Kind), summary: optionalText(c.Summary)}
}

func StructuredOf(r dbsqlc.Answer) Structured {
	s := Structured{
		Onset:      timeOf(r.Onset),
		Impact:     r.Impact.String,
		Confidence: r.Confidence.String,
		RuledOut:   r.RuledOut,
		NextSteps:  r.NextSteps,
		NoIncident: r.NoIncident.Bool,
	}
	if r.RootCauseKind.Valid {
		s.RootCause = &RootCause{Component: r.RootCauseComponent.String, Kind: r.RootCauseKind.String, Summary: r.RootCauseSummary.String}
	}
	s.Causes = causesOf(r.Causes)
	s.Hypotheses = hypothesesOf(r.Hypotheses)
	return s
}
