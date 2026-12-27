package observations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/placement"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/timeline"
	"github.com/observebase/observebase/pkg/spec"
)

const maxFolderRetries = 5

var errFolderMoved = errors.New("the observation moved to another folder")

type Frozen struct {
	Data        json.RawMessage
	UserScoped  bool
	Datasources []string
}

type Freezer interface {
	Freeze(ctx context.Context, by auth.Principal, d *spec.Dashboard, panelID string, from, to time.Time) (Frozen, error)
}

type Service struct {
	store   *store
	access  *folders.Access
	freezer Freezer
	links   links.Base
	logger  *slog.Logger

	dashboards  Dashboards
	annotations Annotations
	guard       *placement.Guard
	answers     AnswerReader
}

type AnswerReader func(ctx context.Context, by auth.Principal, runID pgtype.UUID) (answers.Answer, bool, error)

func (s *Service) ReadAnswersWith(read AnswerReader) {
	s.answers = read
}

func New(database *db.DB, access *folders.Access, freezer Freezer, base links.Base, logger *slog.Logger, options ...Option) *Service {
	s := &Service{store: &store{db: database}, access: access, freezer: freezer, links: base, logger: logger, guard: placement.New(nil)}
	for _, option := range options {
		option(s)
	}
	return s
}

func (s *Service) URL(ctx context.Context, id string) string {
	return links.Observation(s.links.For(ctx), id)
}

func (s *Service) locate(ctx context.Context, by auth.Principal, folderID pgtype.UUID) (folders.Folder, folders.Abilities, error) {
	folder, abilities, err := s.access.Folder(ctx, by, folderID)
	switch {
	case errors.Is(err, folders.ErrNotFound), errors.Is(err, folders.ErrForbidden), err == nil && !abilities.View:
		return folders.Folder{}, folders.Abilities{}, ErrNotFound
	case err != nil:
		return folders.Folder{}, folders.Abilities{}, err
	}
	return folder, abilities, nil
}

func (s *Service) open(ctx context.Context, by auth.Principal, id pgtype.UUID) (dbsqlc.Observation, folders.Folder, folders.Abilities, error) {
	row, err := s.store.observation(ctx, id)
	if err != nil {
		return dbsqlc.Observation{}, folders.Folder{}, folders.Abilities{}, err
	}
	folder, abilities, err := s.locate(ctx, by, row.FolderID)
	return row, folder, abilities, err
}

type writeFunc func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, by actor.Actor) error

func placedForRun(ctx context.Context, fn writeFunc) writeFunc {
	return func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if err := placement.RunWrite(ctx, q, who, row.FolderID); err != nil {
			return err
		}
		return fn(q, row, abilities, who)
	}
}

func (s *Service) writeContent(ctx context.Context, by auth.Principal, id, runID pgtype.UUID, fn writeFunc) error {
	return s.write(ctx, by, id, runID, placedForRun(ctx, fn))
}

func (s *Service) write(ctx context.Context, by auth.Principal, id, runID pgtype.UUID, fn writeFunc) error {
	for range maxFolderRetries {
		seen, _, abilities, err := s.open(ctx, by, id)
		if err != nil {
			return err
		}
		err = s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
			locked, err := q.LockObservation(ctx, id)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				return ErrNotFound
			case err != nil:
				return fmt.Errorf("lock observation: %w", err)
			case locked.FolderID != seen.FolderID:
				return errFolderMoved
			}
			return fn(q, locked, abilities, actor.In(ctx, by, runID.String()))
		})
		if !errors.Is(err, errFolderMoved) {
			return err
		}
	}
	return fmt.Errorf("observation %s changed folders %d times in a row: %w", id, maxFolderRetries, errFolderMoved)
}

func (s *Service) Create(ctx context.Context, by auth.Principal, in CreateInput) (Observation, error) {
	return s.CreateWith(ctx, by, in, nil)
}

func (s *Service) CreateWith(ctx context.Context, by auth.Principal, in CreateInput, alsoInTx func(q *dbsqlc.Queries, id pgtype.UUID) error) (Observation, error) {
	title, err := validateTitle(in.Title)
	if err != nil {
		return Observation{}, err
	}
	if err := validateRange(in.From, in.To); err != nil {
		return Observation{}, err
	}
	prepared := make([]preparedBlock, len(in.Blocks))
	for i, b := range in.Blocks {
		block, err := s.prepare(ctx, by, folders.Folder{}, pgtype.UUID{}, b, anyBlock)
		if err != nil {
			return Observation{}, &BlockError{Index: i, Err: err}
		}
		prepared[i] = block
	}
	folder, err := s.access.CreationFolder(ctx, by, in.FolderID)
	switch {
	case errors.Is(err, folders.ErrNotFound):
		return Observation{}, ErrFolderNotFound
	case err != nil:
		return Observation{}, err
	}
	who := actor.In(ctx, by, in.RunID.String())
	cols, err := who.Columns()
	if err != nil {
		return Observation{}, err
	}
	var row dbsqlc.Observation
	var alsoErr error
	err = s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		row, err = s.createRow(ctx, q, who, cols, folder.ID, title, in, prepared)
		if err != nil || alsoInTx == nil {
			return err
		}
		alsoErr = alsoInTx(q, row.ID)
		return alsoErr
	})
	var refused *BlockError
	switch {
	case alsoErr != nil:
		return Observation{}, alsoErr
	case errors.As(err, &refused):
		return Observation{}, err
	case db.IsForeignKeyViolation(err):
		return Observation{}, ErrFolderNotFound
	case err != nil:
		return Observation{}, fmt.Errorf("create observation: %w", err)
	}
	s.logger.InfoContext(ctx, "observation created",
		slog.String("actor_id", by.ID), slog.String("observation_id", row.ID.String()), slog.String("folder_id", folder.ID.String()))
	return s.Get(ctx, by, row.ID)
}

func (s *Service) createRow(ctx context.Context, q *dbsqlc.Queries, who actor.Actor, cols actor.Columns, folderID pgtype.UUID, title string, in CreateInput, prepared []preparedBlock) (dbsqlc.Observation, error) {
	if err := placement.RunWrite(ctx, q, who, folderID); err != nil {
		return dbsqlc.Observation{}, err
	}
	row, err := s.createObservation(ctx, q, dbsqlc.CreateObservationParams{
		FolderID:      folderID,
		Title:         title,
		TimeFrom:      timestamptz(in.From),
		TimeTo:        timestamptz(in.To),
		CreatedByKind: cols.Kind,
		CreatedByID:   cols.ID,
		CreatedByName: cols.Name,
		Origin:        cols.Origin,
		OriginClient:  cols.Client,
		RunID:         cols.RunID,
	})
	if err != nil {
		return dbsqlc.Observation{}, err
	}
	if err := appendEvent(ctx, q, activity.TypeObservationCreated, who, row.ID, eventData{Title: row.Title}); err != nil {
		return dbsqlc.Observation{}, err
	}
	if err := s.insertCreatedBlocks(ctx, q, row, prepared, who); err != nil {
		return dbsqlc.Observation{}, err
	}
	return row, nil
}

func (s *Service) insertCreatedBlocks(ctx context.Context, q *dbsqlc.Queries, row dbsqlc.Observation, blocks []preparedBlock, who actor.Actor) error {
	for i, block := range blocks {
		if _, err := s.insertBlock(ctx, q, row, block, BlockLive, who); err != nil {
			return &BlockError{Index: i, Err: err}
		}
	}
	return nil
}

func (s *Service) Chat(ctx context.Context, id pgtype.UUID) (string, error) {
	chat, err := s.store.chat(ctx, id)
	if err != nil || !chat.Valid {
		return "", err
	}
	return chat.String(), nil
}

func (s *Service) Get(ctx context.Context, by auth.Principal, id pgtype.UUID) (Observation, error) {
	row, folder, abilities, err := s.open(ctx, by, id)
	if err != nil {
		return Observation{}, err
	}
	thread, err := s.store.thread(ctx, id)
	if err != nil {
		return Observation{}, err
	}
	counts, err := s.store.messageCounts(ctx, []pgtype.UUID{id})
	if err != nil {
		return Observation{}, err
	}
	blocks, err := s.store.blocks(ctx, id)
	if err != nil {
		return Observation{}, err
	}
	viewer := actor.Of(by, origin.Origin{}, "")
	sight := s.access.Sight(by)
	o := observationOf(row, folder, abilities, viewer, thread, counts[id])
	about, err := s.runDashboard(ctx, id)
	if err != nil {
		return Observation{}, err
	}
	if about.Valid {
		on, err := s.abilitiesOn(ctx, by, about)
		if err != nil {
			return Observation{}, err
		}
		if on.View {
			o.DashboardID, o.CanPin = about.String(), on.Edit
			if o.Pinned, err = s.pinned(ctx, id, about); err != nil {
				return Observation{}, err
			}
		}
	}
	var fields []RunFields
	if o.Blocks, err = shownBlocks(ctx, s.store.db.Queries(), sight, blocks, abilities, viewer); err == nil {
		fields, err = s.store.findingFields(ctx, id)
	}
	if err != nil {
		return Observation{}, err
	}
	o.Findings = fieldsOfShownAnswers(fields, o.Blocks, viewer)
	if o.Confinement, err = placement.ObservationConfinement(ctx, s.store.db.Queries(), id); err != nil {
		return Observation{}, err
	}
	err = actor.Resolve(ctx, s.store.db.Queries(), sight, &o.Actor)
	return o, err
}

func (s *Service) List(ctx context.Context, by auth.Principal, filter ListFilter, page httpapi.PageRequest) (Listing, error) {
	after, ok := httpapi.DecodeTimeCursor(page.Cursor)
	if !ok {
		return Listing{}, ErrInvalidCursor
	}
	if after != nil && !filter.newestFirst() {
		return Listing{}, ErrCursorOrder
	}
	rows, total, err := s.list(ctx, by, filter, page.Limit+1, page.Offset, after)
	if err != nil {
		return Listing{}, err
	}
	listing := Listing{Observations: rows, Total: total}
	if len(rows) > page.Limit {
		listing.Observations = rows[:page.Limit]
		if filter.newestFirst() {
			last := listing.Observations[page.Limit-1]
			listing.NextCursor = httpapi.EncodeTimeCursor(last.UpdatedAt, last.ID)
		}
	}
	return listing, nil
}

func (f ListFilter) newestFirst() bool {
	return (f.Sort == "" || f.Sort == SortUpdated) && !f.Ascending
}

func likePattern(query string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(query))
}

func (f ListFilter) where(folderIDs []pgtype.UUID, viewer actor.Actor) (dbsqlc.CountObservationsParams, error) {
	where := dbsqlc.CountObservationsParams{Folders: folderIDs, FolderID: f.FolderID, IncludeAgents: f.IncludeAgents}
	if f.State != "" {
		where.State = pgtype.Text{String: string(f.State), Valid: true}
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		where.TitleQuery = pgtype.Text{String: likePattern(q), Valid: true}
	}
	if f.CreatedByMe {
		cols, err := viewer.Columns()
		if err != nil {
			return where, err
		}
		where.CreatedByID = cols.ID
		where.CreatedByKind = pgtype.Text{String: cols.Kind, Valid: true}
	}
	return where, nil
}

func (s *Service) list(ctx context.Context, by auth.Principal, filter ListFilter, limit, offset int, after *httpapi.TimeCursor) ([]Observation, int, error) {
	levels, err := s.access.Levels(ctx, by)
	if errors.Is(err, folders.ErrForbidden) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	visible := levels.Folders()
	if filter.Commentable {
		visible = slices.DeleteFunc(visible, func(f folders.Folder) bool { return !levels.Of(f.ID).Comment })
	}
	byID := make(map[pgtype.UUID]folders.Folder, len(visible))
	ids := make([]pgtype.UUID, len(visible))
	for i, f := range visible {
		byID[f.ID] = f
		ids[i] = f.ID
	}
	if _, seen := byID[filter.FolderID]; filter.FolderID.Valid && !seen {
		return nil, 0, ErrFolderNotFound
	}
	viewer := actor.Of(by, origin.Origin{}, "")
	sort := filter.Sort
	if sort == "" {
		sort = SortUpdated
	}
	where, err := filter.where(ids, viewer)
	if err != nil {
		return nil, 0, err
	}
	params := dbsqlc.ListObservationsParams{
		Folders: where.Folders, FolderID: where.FolderID, State: where.State, TitleQuery: where.TitleQuery,
		CreatedByID: where.CreatedByID, CreatedByKind: where.CreatedByKind, IncludeAgents: where.IncludeAgents,
		Sort: string(sort), Descending: !filter.Ascending, RowLimit: httpapi.Int32(limit), RowOffset: httpapi.Int32(offset),
	}
	if after != nil {
		params.CursorUpdatedAt = pgtype.Timestamptz{Time: after.Time, Valid: true}
		params.CursorID = after.ID
	}
	queries := s.store.db.Queries()
	rows, err := queries.ListObservations(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("list observations: %w", err)
	}
	n, err := queries.CountObservations(ctx, where)
	if err != nil {
		return nil, 0, fmt.Errorf("count observations: %w", err)
	}
	out, err := s.render(ctx, rows, byID, levels, viewer, s.access.Sight(by))
	return out, int(n), err
}

func (s *Service) render(ctx context.Context, rows []dbsqlc.Observation, byID map[pgtype.UUID]folders.Folder, levels folders.Levels, viewer actor.Actor, sight *actor.Sight) ([]Observation, error) {
	rowIDs := make([]pgtype.UUID, len(rows))
	for i, row := range rows {
		rowIDs[i] = row.ID
	}
	threads, err := s.store.threads(ctx, rowIDs)
	if err != nil {
		return nil, err
	}
	counts, err := s.store.messageCounts(ctx, rowIDs)
	if err != nil {
		return nil, err
	}
	out := make([]Observation, len(rows))
	authors := make([]*actor.Actor, len(rows))
	for i, row := range rows {
		out[i] = observationOf(row, byID[row.FolderID], levels.Of(row.FolderID), viewer, threads[row.ID], counts[row.ID])
		authors[i] = &out[i].Actor
	}
	return out, actor.Resolve(ctx, s.store.db.Queries(), sight, authors...)
}

func (s *Service) Delete(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	var pinned []pgtype.UUID
	err := s.write(ctx, by, id, pgtype.UUID{}, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if !mayDelete(row, abilities, who) {
			return folders.ErrForbidden
		}
		cols, err := who.Columns()
		if err != nil {
			return err
		}
		if pinned, err = q.ListObservationPinAnnotations(ctx, id); err != nil {
			return fmt.Errorf("list the pins of an observation: %w", err)
		}
		active, err := q.ObservationHasActiveRun(ctx, id)
		switch {
		case err != nil:
			return fmt.Errorf("check the observation's runs: %w", err)
		case active:
			return ErrRunInProgress
		}
		if err := appendEvent(ctx, q, activity.TypeObservationDeleted, who, id, eventData{Title: row.Title}); err != nil {
			return err
		}
		n, err := q.TrashObservation(ctx, dbsqlc.TrashObservationParams{ID: id, DeletedByKind: cols.Kind, DeletedByID: cols.ID, DeletedByName: cols.Name})
		switch {
		case err != nil:
			return fmt.Errorf("move the observation to the trash: %w", err)
		case n != 1:
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.unpin(ctx, by, id, pinned)
	s.logger.InfoContext(ctx, "observation deleted", slog.String("actor_id", by.ID), slog.String("observation_id", id.String()))
	return nil
}

func updatedEvent(before, after string) any {
	if before == after {
		return eventData{Title: after}
	}
	return renamedEventData{Title: after, FromTitle: before}
}

func (s *Service) Update(ctx context.Context, by auth.Principal, id pgtype.UUID, in UpdateInput) (Observation, error) {
	if in.Title == nil && in.From == nil && in.To == nil && !in.ClearRange {
		return Observation{}, ErrNothingToUpdate
	}
	title, err := checkedUpdate(in)
	if err != nil {
		return Observation{}, err
	}
	var chat revisions.SharedTitle
	err = s.writeContent(ctx, by, id, in.RunID, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if err := permit(Machine, State(row.State), ActionUpdate, can(abilities, false)); err != nil {
			return err
		}
		params := dbsqlc.UpdateObservationParams{ID: id, Title: row.Title, TimeFrom: row.TimeFrom, TimeTo: row.TimeTo}
		if in.Title != nil {
			params.Title = title
		}
		switch {
		case in.ClearRange:
			params.TimeFrom, params.TimeTo = pgtype.Timestamptz{}, pgtype.Timestamptz{}
		case in.From != nil:
			params.TimeFrom, params.TimeTo = timestamptz(in.From), timestamptz(in.To)
		}
		if err := s.saveUpdate(ctx, q, row, who, params); err != nil {
			return err
		}
		if in.Title == nil {
			return nil
		}
		var err error
		chat, err = renameChat(ctx, q, by, id, title)
		return err
	})
	if err != nil {
		return Observation{}, err
	}
	o, err := s.Get(ctx, by, id)
	o.ChatRename = chat
	return o, err
}

func (s *Service) saveUpdate(ctx context.Context, q *dbsqlc.Queries, row dbsqlc.Observation, who actor.Actor, params dbsqlc.UpdateObservationParams) error {
	updated, err := q.UpdateObservation(ctx, params)
	if err != nil {
		return fmt.Errorf("update observation: %w", err)
	}
	return appendEvent(ctx, q, activity.TypeObservationUpdated, who, row.ID, updatedEvent(row.Title, updated.Title))
}

func checkedUpdate(in UpdateInput) (string, error) {
	var title string
	if in.Title != nil {
		var err error
		if title, err = validateTitle(*in.Title); err != nil {
			return "", err
		}
	}
	if in.ClearRange && (in.From != nil || in.To != nil) {
		return "", invalid(CodeInvalidRange, "a range is cleared or set, not both")
	}
	return title, validateRange(in.From, in.To)
}

func (s *Service) Move(ctx context.Context, by auth.Principal, id, folderID pgtype.UUID) (Observation, error) {
	moved, err := s.move(ctx, by, id, folderID)
	if err != nil {
		return Observation{}, err
	}
	if moved {
		s.logger.InfoContext(ctx, "observation moved",
			slog.String("actor_id", by.ID), slog.String("observation_id", id.String()), slog.String("folder_id", folderID.String()))
	}
	return s.Get(ctx, by, id)
}

func (s *Service) move(ctx context.Context, by auth.Principal, id, folderID pgtype.UUID) (bool, error) {
	current, _, abilities, err := s.open(ctx, by, id)
	if err != nil {
		return false, err
	}
	if err := permit(Machine, State(current.State), ActionMove, can(abilities, false)); err != nil {
		return false, err
	}
	target, targetAbilities, err := s.access.Folder(ctx, by, folderID)
	switch {
	case errors.Is(err, folders.ErrNotFound):
		return false, ErrFolderNotFound
	case err != nil:
		return false, err
	case !targetAbilities.Edit:
		return false, folders.ErrForbidden
	case !folders.MayMoveInto(target):
		return false, folders.ErrMoveIntoPersonal
	case current.FolderID == target.ID:
		return false, nil
	}
	err = s.write(ctx, by, id, pgtype.UUID{}, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if err := permit(Machine, State(row.State), ActionMove, can(abilities, false)); err != nil {
			return err
		}
		if err := placement.RunWrite(ctx, q, who, target.ID); err != nil {
			return err
		}
		if err := s.guard.MoveObservation(ctx, q, id, target.ID); err != nil {
			return err
		}
		moved, err := q.MoveObservation(ctx, dbsqlc.MoveObservationParams{ID: id, FolderID: target.ID})
		switch {
		case db.IsForeignKeyViolation(err):
			return ErrFolderNotFound
		case err != nil:
			return fmt.Errorf("move observation: %w", err)
		}
		if err := activity.Move(ctx, q, activity.OnObservation(id), target.ID); err != nil {
			return err
		}
		return appendEvent(ctx, q, activity.TypeObservationMoved, who, id,
			movedEventData{Title: moved.Title, FromFolderID: row.FolderID.String(), ToFolderID: target.ID.String()})
	})
	return err == nil, err
}

func (s *Service) Resolve(ctx context.Context, by auth.Principal, id pgtype.UUID, summary string) (Observation, error) {
	cleaned, err := validateSummary(summary)
	if err != nil {
		return Observation{}, err
	}
	err = s.write(ctx, by, id, pgtype.UUID{}, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if err := permit(Machine, State(row.State), ActionResolve, can(abilities, false)); err != nil {
			return err
		}
		resolved, err := q.ResolveObservation(ctx, dbsqlc.ResolveObservationParams{
			ID:         id,
			Summary:    pgtype.Text{String: cleaned, Valid: true},
			FromStates: Machine.From(ActionResolve),
		})
		if err != nil {
			return fmt.Errorf("resolve observation: %w", err)
		}
		if err := addStateEntry(ctx, q, timeline.KindResolved, id, resolved.ResolvedAt.Time, cleaned, who); err != nil {
			return err
		}
		return appendEvent(ctx, q, activity.TypeObservationResolved, who, id, eventData{Title: resolved.Title})
	})
	if err != nil {
		return Observation{}, err
	}
	return s.Get(ctx, by, id)
}

func (s *Service) Reopen(ctx context.Context, by auth.Principal, id pgtype.UUID) (Observation, error) {
	err := s.write(ctx, by, id, pgtype.UUID{}, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if err := permit(Machine, State(row.State), ActionReopen, can(abilities, false)); err != nil {
			return err
		}
		reopened, err := q.ReopenObservation(ctx, dbsqlc.ReopenObservationParams{ID: id, FromStates: Machine.From(ActionReopen)})
		if err != nil {
			return fmt.Errorf("reopen observation: %w", err)
		}
		if err := addStateEntry(ctx, q, timeline.KindReopened, id, reopened.UpdatedAt.Time, "", who); err != nil {
			return err
		}
		return appendEvent(ctx, q, activity.TypeObservationReopened, who, id, eventData{Title: reopened.Title})
	})
	if err != nil {
		return Observation{}, err
	}
	return s.Get(ctx, by, id)
}

func addStateEntry(ctx context.Context, q *dbsqlc.Queries, kind timeline.Kind, id pgtype.UUID, at time.Time, text string, who actor.Actor) error {
	return timeline.Add(ctx, q, timeline.Entry{ObservationID: id, Kind: kind, At: at, Text: text, Key: string(kind) + ":" + at.UTC().Format(time.RFC3339Nano), Actor: who})
}

func (s *Service) Access(ctx context.Context, by auth.Principal, id pgtype.UUID) (Placement, error) {
	row, folder, abilities, err := s.open(ctx, by, id)
	if err != nil {
		return Placement{}, err
	}
	return Placement{Folder: row.FolderID, Personal: folder.Personal, AdminsOnly: folder.AdminsOnly, Title: folder.Title, Abilities: abilities, Activity: activity.OnObservation(id)}, nil
}

func (s *Service) Snapshot(ctx context.Context, by auth.Principal, id pgtype.UUID) (Snapshot, error) {
	row, err := s.store.snapshot(ctx, id)
	if err != nil {
		return Snapshot{}, err
	}
	_, _, abilities, err := s.open(ctx, by, row.ObservationID)
	if err != nil {
		return Snapshot{}, err
	}
	blocks, err := s.store.snapshotBlocks(ctx, id)
	if err != nil {
		return Snapshot{}, err
	}
	shown, err := snapshotShown(abilities, actor.Of(by, origin.Origin{}, ""), blocks, func() (bool, error) {
		return s.store.snapshotInRCA(ctx, row.ObservationID, id)
	})
	if err != nil {
		return Snapshot{}, err
	}
	if !shown {
		return Snapshot{}, ErrNotFound
	}
	snapshot := snapshotOf(row)
	err = actor.Resolve(ctx, s.store.db.Queries(), s.access.Sight(by), &snapshot.Actor)
	return snapshot, err
}

func snapshotShown(abilities folders.Abilities, viewer actor.Actor, blocks []dbsqlc.ObservationBlock, inRCA func() (bool, error)) (bool, error) {
	if abilities.Edit || slices.ContainsFunc(blocks, func(b dbsqlc.ObservationBlock) bool { return visibleTo(b, abilities, viewer) }) {
		return true, nil
	}
	return inRCA()
}
