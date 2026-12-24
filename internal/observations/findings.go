package observations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/revisions"
)

var _ answers.Observations = (*Service)(nil)

func conclusionOf(c answers.Conclusion) (conclusion, error) {
	evidence := make([]json.RawMessage, len(c.Evidence))
	windows := make([]answers.Window, len(c.Evidence))
	for i, panel := range c.Evidence {
		raw, err := json.Marshal(panel)
		if err != nil {
			return conclusion{}, fmt.Errorf("encode evidence panel: %w", err)
		}
		evidence[i] = raw
		windows[i] = c.WindowOf(panel.ID)
	}
	return conclusion{runID: c.RunID, title: c.Title, markdown: answers.WithCauses(c.Markdown, c.Causes), evidence: evidence, windows: windows, from: c.From, to: c.To}, nil
}

func (s *Service) WriteConclusion(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, c answers.Conclusion) (pgtype.UUID, bool, error) {
	who := actor.In(ctx, by, c.RunID.String())
	if c.Into.Valid {
		return c.Into, false, s.writeIntoObservation(ctx, q, by, c.Into, c.RunID)
	}
	if c.RunID.Valid {
		id, err := s.store.db.Queries().RunObservation(ctx, c.RunID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return pgtype.UUID{}, false, fmt.Errorf("read run observation: %w", err)
		case id.Valid:
			return id, false, s.writeIntoObservation(ctx, q, by, id, c.RunID)
		}
	}
	id, err := s.createForConclusion(ctx, q, by, who, c)
	return id, err == nil, err
}

func (s *Service) HoldAnswer(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, runID, observationID pgtype.UUID) error {
	parent, err := lockForAnswer(ctx, q, observationID)
	if err != nil {
		return err
	}
	copied, err := q.RunHasTextBlock(ctx, dbsqlc.RunHasTextBlockParams{ObservationID: parent.ID, RunID: runID})
	if err != nil {
		return fmt.Errorf("check run result: %w", err)
	}
	if copied {
		return nil
	}
	_, err = q.RunBlockOfRun(ctx, dbsqlc.RunBlockOfRunParams{ObservationID: parent.ID, RunID: runID})
	switch {
	case err == nil:
		return s.reindexTerms(ctx, q, parent)
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("read run block: %w", err)
	}
	_, abilities, err := s.locate(ctx, by, parent.FolderID)
	if err != nil {
		return err
	}
	state, ok := addedState(abilities)
	if !ok {
		return folders.ErrForbidden
	}
	run, err := revisions.LoadRun(ctx, q, runID)
	if err != nil {
		return fmt.Errorf("read the run of the answer: %w", err)
	}
	under, err := positionUnder(ctx, q, parent.ID, run.Input.BlockID)
	if err != nil {
		return err
	}
	who := actor.In(ctx, by, runID.String())
	if run.RunOrigin == "system" {
		who = actor.In(ctx, by, "")
	}
	err = s.insertRunBlock(ctx, q, parent, runID, under, state, who)
	if errors.Is(err, ErrTooManyBlocks) {
		s.logger.WarnContext(ctx, "run block not added: the observation is full",
			slog.String("agent_request_id", runID.String()), slog.String("observation_id", parent.ID.String()))
		return nil
	}
	return err
}

func lockForAnswer(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (dbsqlc.Observation, error) {
	locked, err := q.LockObservation(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dbsqlc.Observation{}, ErrNotFound
	case err != nil:
		return dbsqlc.Observation{}, fmt.Errorf("lock observation: %w", err)
	}
	return locked, nil
}

func (s *Service) writeIntoObservation(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, id, runID pgtype.UUID) error {
	locked, err := lockForAnswer(ctx, q, id)
	if err != nil {
		return err
	}
	_, abilities, err := s.locate(ctx, by, locked.FolderID)
	if err != nil {
		return err
	}
	return checkConclusion(ctx, q, locked, abilities, runID)
}

func (s *Service) createForConclusion(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, who actor.Actor, c answers.Conclusion) (pgtype.UUID, error) {
	place, err := s.conclusionPlace(ctx, by, c)
	if err != nil {
		return pgtype.UUID{}, err
	}
	state, ok := addedState(place.abilities)
	if !ok {
		return pgtype.UUID{}, folders.ErrForbidden
	}
	cols, err := who.Columns()
	if err != nil {
		return pgtype.UUID{}, err
	}
	title, err := validateTitle(cutRunes(c.Title, MaxTitleRunes))
	if err != nil {
		title = defaultRunTitle
	}
	params := dbsqlc.CreateObservationParams{
		FolderID:      place.folder,
		Title:         title,
		CreatedByKind: cols.Kind,
		CreatedByID:   cols.ID,
		CreatedByName: cols.Name,
		Origin:        cols.Origin,
		OriginClient:  cols.Client,
		RunID:         cols.RunID,
	}
	if params.TimeFrom, params.TimeTo, err = conclusionWindow(ctx, q, c); err != nil {
		return pgtype.UUID{}, err
	}
	created, err := s.createObservation(ctx, q, params)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("create observation: %w", err)
	}
	if err := appendEvent(ctx, q, activity.TypeObservationCreated, who, created.ID, eventData{Title: created.Title}); err != nil {
		return pgtype.UUID{}, err
	}
	if err := s.addConclusionRunBlock(ctx, q, created, c.RunID, state, who); err != nil {
		return pgtype.UUID{}, err
	}
	if err := checkConclusion(ctx, q, created, place.abilities, c.RunID); err != nil {
		return pgtype.UUID{}, err
	}
	if c.RunID.Valid {
		if err := q.SetRunObservation(ctx, dbsqlc.SetRunObservationParams{ID: c.RunID, ObservationID: created.ID}); err != nil {
			return pgtype.UUID{}, fmt.Errorf("link run to observation: %w", err)
		}
	}
	return created.ID, nil
}

func conclusionWindow(ctx context.Context, q *dbsqlc.Queries, c answers.Conclusion) (from, to pgtype.Timestamptz, err error) {
	if validateRange(&c.From, &c.To) == nil {
		return timestamptz(&c.From), timestamptz(&c.To), nil
	}
	if !c.RunID.Valid {
		return from, to, nil
	}
	return runWindow(ctx, q, c.RunID)
}

func (s *Service) addConclusionRunBlock(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, runID pgtype.UUID, state BlockState, who actor.Actor) error {
	if !runID.Valid {
		return nil
	}
	err := s.insertRunBlock(ctx, q, parent, runID, nil, state, who)
	if errors.Is(err, ErrTooManyBlocks) {
		s.logger.WarnContext(ctx, "run block not added: the observation is full",
			slog.String("agent_request_id", runID.String()), slog.String("observation_id", parent.ID.String()))
		return nil
	}
	return err
}

func runWindow(ctx context.Context, q *dbsqlc.Queries, runID pgtype.UUID) (from, to pgtype.Timestamptz, err error) {
	run, err := revisions.LoadRun(ctx, q, runID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return from, to, nil
	case err != nil:
		return from, to, fmt.Errorf("read the run of the conclusion: %w", err)
	}
	if validateRange(timePtr(run.Input.ContextFrom), timePtr(run.Input.ContextTo)) != nil {
		return from, to, nil
	}
	return run.Input.ContextFrom, run.Input.ContextTo, nil
}

func (s *Service) conclusionPlace(ctx context.Context, by auth.Principal, c answers.Conclusion) (runPlace, error) {
	if !c.FolderID.Valid && c.DashboardID.Valid {
		place, ok, err := s.dashboardPlace(ctx, by, c.DashboardID)
		if err != nil || ok {
			return place, err
		}
	}
	folder, err := s.access.CreationFolder(ctx, by, c.FolderID)
	switch {
	case errors.Is(err, folders.ErrNotFound):
		return runPlace{}, answers.ErrFolderNotFound
	case err != nil:
		return runPlace{}, err
	}
	_, abilities, err := s.access.Folder(ctx, by, folder.ID)
	if err != nil {
		return runPlace{}, err
	}
	return runPlace{folder: folder.ID, abilities: abilities}, nil
}

func (s *Service) Placement(ctx context.Context, by auth.Principal, id pgtype.UUID) (folders.Folder, folders.Abilities, error) {
	_, folder, abilities, err := s.open(ctx, by, id)
	if errors.Is(err, ErrNotFound) {
		return folders.Folder{}, folders.Abilities{}, answers.ErrNotFound
	}
	return folder, abilities, err
}
