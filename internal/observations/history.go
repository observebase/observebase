package observations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/placement"
)

const (
	DefaultHistoryLimit = 50
	MaxHistoryLimit     = 100
)

type BlockVersion struct {
	BlockID    string
	Version    int
	Kind       Kind
	State      BlockState
	Body       json.RawMessage
	Position   int
	Width      Width
	SnapshotID string
	RunID      string
	AgentText  bool
	Removed    bool
	Author     actor.Actor
	Suggested  *actor.Actor
	CreatedAt  time.Time
}

type History struct {
	Versions  []BlockVersion
	Next      string
	UpdatedAt time.Time
}

type BlockRestore struct {
	Version   int
	ToVersion int
}

type PageRestore struct {
	At        time.Time
	UpdatedAt time.Time
}

func (s *Service) History(ctx context.Context, by auth.Principal, id pgtype.UUID, cursor string, limit int) (History, error) {
	after, ok := httpapi.DecodeTimeCursor(cursor)
	if !ok {
		return History{}, ErrInvalidCursor
	}
	parent, _, abilities, err := s.open(ctx, by, id)
	if err != nil {
		return History{}, err
	}
	params := dbsqlc.ListBlockVersionsParams{ObservationID: id, CanEdit: abilities.Edit, ViewerKind: string(by.Kind), RowLimit: httpapi.Int32(limit + 1)}
	if err := params.ViewerID.Scan(by.ID); err != nil {
		return History{}, fmt.Errorf("reader id: %w", err)
	}
	if after != nil {
		params.CursorTime, params.CursorID = pgtype.Timestamptz{Time: after.Time, Valid: true}, after.ID
	}
	q := s.store.db.Queries()
	rows, err := q.ListBlockVersions(ctx, params)
	if err != nil {
		return History{}, fmt.Errorf("read the history of an observation: %w", err)
	}
	history := History{UpdatedAt: parent.UpdatedAt.Time.UTC()}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1].ObservationBlockVersion
		history.Next = httpapi.EncodeTimeCursor(last.CreatedAt.Time, last.BlockID.String())
	}
	history.Versions = make([]BlockVersion, len(rows))
	authors := make([]*actor.Actor, 0, 2*len(rows))
	for i, row := range rows {
		version := &history.Versions[i]
		*version = blockVersionOf(row.ObservationBlockVersion)
		authors = append(authors, &version.Author)
		if row.SuggestedByKind.Valid {
			version.Suggested = new(actorOf(row.SuggestedByKind.String, row.SuggestedByID, row.SuggestedByName.String, row.SuggestedOrigin, row.SuggestedOriginClient, row.SuggestedByRun))
			authors = append(authors, version.Suggested)
		}
	}
	return history, actor.Resolve(ctx, q, s.access.Sight(by), authors...)
}

func blockVersionOf(row dbsqlc.ObservationBlockVersion) BlockVersion {
	return BlockVersion{
		BlockID:    row.BlockID.String(),
		Version:    int(row.Version),
		Kind:       Kind(row.Kind),
		State:      BlockState(row.State),
		Body:       row.Body,
		Position:   int(row.Position),
		Width:      Width(row.Width),
		SnapshotID: row.SnapshotID.String(),
		RunID:      row.RunID.String(),
		AgentText:  row.AgentText,
		Removed:    row.Removed,
		Author:     actorOf(row.AuthorKind, row.AuthorID, row.AuthorName, row.Origin, row.OriginClient, row.EditedByRun),
		CreatedAt:  row.CreatedAt.Time.UTC(),
	}
}

func addVersion(ctx context.Context, q *dbsqlc.Queries, blockID pgtype.UUID, by actor.Actor) error {
	return insertVersion(ctx, q, blockID, by, pgtype.Int4{})
}

func addRemovedVersion(ctx context.Context, q *dbsqlc.Queries, blockID pgtype.UUID, by actor.Actor, positionBeforeSave int32) error {
	return insertVersion(ctx, q, blockID, by, pgtype.Int4{Int32: positionBeforeSave, Valid: true})
}

func insertVersion(ctx context.Context, q *dbsqlc.Queries, blockID pgtype.UUID, by actor.Actor, removedFrom pgtype.Int4) error {
	cols, err := by.Columns()
	if err != nil {
		return err
	}
	err = q.AddBlockVersion(ctx, dbsqlc.AddBlockVersionParams{
		BlockID: blockID, RemovedFrom: removedFrom,
		AuthorKind: cols.Kind, AuthorID: cols.ID, AuthorName: cols.Name, Origin: cols.Origin, OriginClient: cols.Client, EditedByRun: cols.RunID,
	})
	if err != nil {
		return fmt.Errorf("add a block version: %w", err)
	}
	return nil
}

func addOrExtendVersion(ctx context.Context, q *dbsqlc.Queries, blockID pgtype.UUID, by actor.Actor) error {
	cols, err := by.Columns()
	if err != nil {
		return err
	}
	if cols.RunID.Valid {
		return addVersion(ctx, q, blockID, by)
	}
	extended, err := q.ExtendBlockVersion(ctx, dbsqlc.ExtendBlockVersionParams{
		BlockID: blockID, AuthorKind: cols.Kind, AuthorID: cols.ID, Origin: cols.Origin, OriginClient: cols.Client,
	})
	if err != nil {
		return fmt.Errorf("extend a block version: %w", err)
	}
	if extended > 0 {
		return nil
	}
	return addVersion(ctx, q, blockID, by)
}

func mayRestoreVersions(abilities folders.Abilities) error {
	return permit(BlockMachine, BlockLive, BlockUpdate, can(abilities, false))
}

func (s *Service) RestoreBlock(ctx context.Context, by auth.Principal, blockID pgtype.UUID, in BlockRestore) (Block, error) {
	located, err := latestVersion(ctx, s.store.db.Queries(), blockID)
	if err != nil {
		return Block{}, err
	}
	var restored dbsqlc.ObservationBlock
	var held folders.Abilities
	var who actor.Actor
	sight := s.access.Sight(by)
	err = s.writeContent(ctx, by, located.ObservationID, pgtype.UUID{}, func(q *dbsqlc.Queries, parent dbsqlc.Observation, abilities folders.Abilities, by actor.Actor) error {
		if err := mayRestoreVersions(abilities); err != nil {
			return err
		}
		target, err := versionToRestore(ctx, q, blockID, in.ToVersion)
		if err != nil {
			return err
		}
		current, err := q.BlockByID(ctx, blockID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			restored, err = s.returnRemovedAt(ctx, q, parent, target, in.Version, by)
		case err != nil:
			err = fmt.Errorf("lock observation block: %w", err)
		default:
			if err = staleVersion(ctx, q, sight, current, in.Version, abilities, by); err == nil {
				restored, err = s.rewriteBlock(ctx, q, parent, current, target)
			}
		}
		if err != nil {
			return err
		}
		if err := addVersion(ctx, q, blockID, by); err != nil {
			return err
		}
		held, who = abilities, by
		return s.blockChanged(ctx, q, parent, restored, by, activity.TypeObservationVersionRestored)
	})
	if err != nil {
		return Block{}, err
	}
	return s.resolved(ctx, sight, blockOf(restored, held, who))
}

func latestVersion(ctx context.Context, q *dbsqlc.Queries, blockID pgtype.UUID) (dbsqlc.ObservationBlockVersion, error) {
	row, err := q.LatestBlockVersion(ctx, blockID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dbsqlc.ObservationBlockVersion{}, ErrNotFound
	case err != nil:
		return dbsqlc.ObservationBlockVersion{}, fmt.Errorf("read the latest block version: %w", err)
	}
	return row, nil
}

func versionToRestore(ctx context.Context, q *dbsqlc.Queries, blockID pgtype.UUID, version int) (dbsqlc.ObservationBlockVersion, error) {
	if version < 1 || version > math.MaxInt32 {
		return dbsqlc.ObservationBlockVersion{}, ErrVersionNotFound
	}
	row, err := q.BlockVersion(ctx, dbsqlc.BlockVersionParams{BlockID: blockID, Version: httpapi.Int32(version)})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dbsqlc.ObservationBlockVersion{}, ErrVersionNotFound
	case err != nil:
		return dbsqlc.ObservationBlockVersion{}, fmt.Errorf("read a block version: %w", err)
	case row.Removed:
		return dbsqlc.ObservationBlockVersion{}, invalid(CodeInvalidBlock, "this version records that the block was removed; restore an earlier version")
	}
	return row, nil
}

func refuseSkippingKeep(target dbsqlc.ObservationBlockVersion, state string) error {
	if BlockState(target.State) == BlockRequested && BlockState(state) == BlockLive {
		return invalid(CodeInvalidBlock, "this version was only requested and never kept; restore a version from after the block was kept")
	}
	return nil
}

func (s *Service) returnRemovedAt(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, target dbsqlc.ObservationBlockVersion, version int, by actor.Actor) (dbsqlc.ObservationBlock, error) {
	removal, err := latestVersion(ctx, q, target.BlockID)
	if err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	if int(removal.Version) != version {
		return dbsqlc.ObservationBlock{}, ErrHistoryChanged
	}
	if err := refuseReturningRequestOfAnother(ctx, q, removal, by); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	if err := refuseSkippingKeep(target, removal.State); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	return s.returnRemoved(ctx, q, parent, target, new(int(removal.Position)))
}

func refuseReturningRequestOfAnother(ctx context.Context, q *dbsqlc.Queries, removal dbsqlc.ObservationBlockVersion, by actor.Actor) error {
	if BlockState(removal.State) != BlockRequested {
		return nil
	}
	first, err := q.FirstBlockVersion(ctx, removal.BlockID)
	if err != nil {
		return fmt.Errorf("read the first block version: %w", err)
	}
	if first.AuthorKind != string(by.Kind) || first.AuthorID.String() != by.ID {
		return folders.ErrForbidden
	}
	return nil
}

func (s *Service) returnRemoved(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, target dbsqlc.ObservationBlockVersion, at *int) (dbsqlc.ObservationBlock, error) {
	if err := s.placeVersion(ctx, q, parent, target); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	position, err := makeRoom(ctx, q, parent.ID, Kind(target.Kind), at)
	if err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	row, err := q.ReturnRemovedBlock(ctx, dbsqlc.ReturnRemovedBlockParams{BlockID: target.BlockID, Version: target.Version, Position: position})
	if err != nil {
		return dbsqlc.ObservationBlock{}, fmt.Errorf("return a removed block: %w", err)
	}
	return row, nil
}

func (s *Service) rewriteBlock(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, current dbsqlc.ObservationBlock, target dbsqlc.ObservationBlockVersion) (dbsqlc.ObservationBlock, error) {
	if bytes.Equal(current.Body, target.Body) {
		return dbsqlc.ObservationBlock{}, ErrNothingToUpdate
	}
	if err := refuseSkippingKeep(target, current.State); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	if err := s.placeVersion(ctx, q, parent, target); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	row, err := q.RestoreBlockContent(ctx, dbsqlc.RestoreBlockContentParams{ID: current.ID, Body: target.Body, AgentText: target.AgentText})
	if err != nil {
		return dbsqlc.ObservationBlock{}, fmt.Errorf("restore the content of a block: %w", err)
	}
	return row, nil
}

func (s *Service) placeVersion(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, target dbsqlc.ObservationBlockVersion) error {
	for _, run := range []pgtype.UUID{target.RunID, target.EditedByRun} {
		if err := placement.Answer(ctx, q, run, parent.FolderID); err != nil {
			return err
		}
	}
	var frozen *frozenSnapshot
	if target.SnapshotID.Valid {
		snap, err := q.SnapshotByID(ctx, target.SnapshotID)
		if err != nil {
			return fmt.Errorf("read the snapshot of a block version: %w", err)
		}
		frozen = &frozenSnapshot{panel: snap.Panel, query: snap.Query, datasources: snap.DatasourceUids}
	}
	return s.placeBlock(ctx, q, parent, Kind(target.Kind), target.Body, frozen)
}

type pageChanges struct {
	drop    []dbsqlc.ObservationBlock
	rewrite []blockRewrite
	restore []dbsqlc.ObservationBlockVersion
}

type blockRewrite struct {
	current dbsqlc.ObservationBlock
	target  dbsqlc.ObservationBlockVersion
}

func (c pageChanges) none() bool {
	return len(c.drop) == 0 && len(c.rewrite) == 0 && len(c.restore) == 0
}

func changesToReach(then []dbsqlc.ObservationBlockVersion, now []dbsqlc.ObservationBlock) pageChanges {
	onPage := make(map[pgtype.UUID]dbsqlc.ObservationBlockVersion, len(then))
	for _, version := range then {
		if !version.Removed && BlockState(version.State) == BlockLive {
			onPage[version.BlockID] = version
		}
	}
	var changes pageChanges
	present := make(map[pgtype.UUID]bool, len(now))
	for _, block := range now {
		present[block.ID] = true
		target, wasOnPage := onPage[block.ID]
		switch {
		case BlockState(block.State) == BlockRequested:
		case !wasOnPage:
			changes.drop = append(changes.drop, block)
		case !bytes.Equal(block.Body, target.Body):
			changes.rewrite = append(changes.rewrite, blockRewrite{current: block, target: target})
		}
	}
	for _, version := range then {
		if target, wasOnPage := onPage[version.BlockID]; wasOnPage && !present[version.BlockID] {
			changes.restore = append(changes.restore, target)
		}
	}
	return changes
}

func (s *Service) RestorePage(ctx context.Context, by auth.Principal, id pgtype.UUID, in PageRestore) (Observation, error) {
	err := s.writeContent(ctx, by, id, pgtype.UUID{}, func(q *dbsqlc.Queries, parent dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if err := mayRestoreVersions(abilities); err != nil {
			return err
		}
		if !parent.UpdatedAt.Time.Equal(in.UpdatedAt) {
			return ErrHistoryChanged
		}
		then, err := q.BlockVersionsAt(ctx, dbsqlc.BlockVersionsAtParams{ObservationID: id, At: timestamptz(&in.At)})
		if err != nil {
			return fmt.Errorf("read the block versions of a point in time: %w", err)
		}
		if len(then) == 0 {
			return invalid(CodeInvalidRange, "at is before the first version of this page")
		}
		now, err := q.BlocksOfObservation(ctx, id)
		if err != nil {
			return fmt.Errorf("list observation blocks: %w", err)
		}
		changes := changesToReach(then, now)
		if changes.none() {
			return ErrNothingToUpdate
		}
		places, err := q.BlockPlacesChangedSince(ctx, dbsqlc.BlockPlacesChangedSinceParams{ObservationID: id, At: timestamptz(&in.At)})
		if err != nil {
			return fmt.Errorf("read the places of the blocks since a point in time: %w", err)
		}
		if err := s.applyPageChanges(ctx, q, parent, changes, orderBefore(places, now), who); err != nil {
			return err
		}
		if err := q.TouchObservation(ctx, id); err != nil {
			return fmt.Errorf("touch observation: %w", err)
		}
		if err := s.reindexTerms(ctx, q, parent); err != nil {
			return err
		}
		return appendEvent(ctx, q, activity.TypeObservationVersionRestored, who, id, eventData{Title: parent.Title})
	})
	if err != nil {
		return Observation{}, err
	}
	return s.Get(ctx, by, id)
}

func (s *Service) applyPageChanges(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, changes pageChanges, order []pgtype.UUID, who actor.Actor) error {
	for _, block := range slices.Backward(changes.drop) {
		if err := takeOffPage(ctx, q, block, block.Position, BlockMachine.From(BlockRemove), who); err != nil {
			return err
		}
	}
	for _, change := range changes.rewrite {
		if _, err := s.rewriteBlock(ctx, q, parent, change.current, change.target); err != nil {
			return err
		}
		if err := addVersion(ctx, q, change.current.ID, who); err != nil {
			return err
		}
	}
	return s.returnAllRemoved(ctx, q, parent, changes.restore, order, who)
}

func (s *Service) returnAllRemoved(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, targets []dbsqlc.ObservationBlockVersion, order []pgtype.UUID, who actor.Actor) error {
	if len(targets) == 0 {
		return nil
	}
	for _, target := range targets {
		if _, err := s.returnRemoved(ctx, q, parent, target, nil); err != nil {
			return err
		}
	}
	if err := putInOrder(ctx, q, parent.ID, order); err != nil {
		return err
	}
	for _, target := range targets {
		if err := addVersion(ctx, q, target.BlockID, who); err != nil {
			return err
		}
	}
	return nil
}

func orderBefore(newestFirst []dbsqlc.BlockPlacesChangedSinceRow, now []dbsqlc.ObservationBlock) []pgtype.UUID {
	order := make([]pgtype.UUID, len(now))
	for i, block := range now {
		order[i] = block.ID
	}
	for _, change := range newestFirst {
		if change.Removed {
			order = slices.Insert(order, min(int(change.Position), len(order)), change.BlockID)
		} else {
			order = slices.DeleteFunc(order, func(id pgtype.UUID) bool { return id == change.BlockID })
		}
	}
	return order
}

func putInOrder(ctx context.Context, q *dbsqlc.Queries, observationID pgtype.UUID, order []pgtype.UUID) error {
	rows, err := q.BlocksOfObservation(ctx, observationID)
	if err != nil {
		return fmt.Errorf("list observation blocks: %w", err)
	}
	items := make([]BlockLayout, len(order))
	for i, id := range order {
		items[i] = BlockLayout{ID: id}
	}
	params := layoutArrays(arrangedBlocks(rows, items))
	params.ObservationID = observationID
	if err := q.ArrangeBlocks(ctx, params); err != nil {
		return fmt.Errorf("put the restored blocks in order: %w", err)
	}
	return nil
}
