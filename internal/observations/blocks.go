package observations

import (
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
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/placement"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

type preparedBlock struct {
	kind     Kind
	body     json.RawMessage
	width    Width
	height   *int
	position *int
	snapshot *frozenSnapshot
	run      pgtype.UUID
}

type frozenSnapshot struct {
	panel, query, frames json.RawMessage
	userScoped           bool
	from, to             time.Time
	datasources          []string
}

var widths = []Width{WidthThird, WidthHalf, WidthTwoThirds, WidthFull}

func validateWidth(w Width) error {
	if !slices.Contains(widths, w) {
		return invalid(CodeInvalidBlock, "width must be third, half, two_thirds or full")
	}
	return nil
}

func normalBody(kind Kind, raw json.RawMessage) (json.RawMessage, error) {
	switch kind {
	case KindText:
		body, err := textBody(raw)
		if err != nil {
			return nil, err
		}
		return json.Marshal(body)
	case KindPanel:
		body, err := panelBody(raw)
		if err != nil {
			return nil, err
		}
		return json.Marshal(body)
	}
	return nil, invalid(CodeBodyNotEditable, "only the body of a text or panel block can be changed")
}

func (s *Service) prepare(ctx context.Context, by auth.Principal, folder folders.Folder, observationID pgtype.UUID, in BlockInput, readable blockFilter) (preparedBlock, error) {
	width := in.Width
	if width == "" {
		width = WidthFull
	}
	if err := validateWidth(width); err != nil {
		return preparedBlock{}, err
	}
	if err := validateHeight(in.Height); err != nil {
		return preparedBlock{}, err
	}
	prepared := preparedBlock{kind: in.Kind, width: width, height: in.Height, position: in.Position}
	switch in.Kind {
	case KindText, KindPanel:
		body, err := normalBody(in.Kind, in.Body)
		if err != nil {
			return preparedBlock{}, err
		}
		prepared.body = body
	case KindSnapshot:
		if len(in.Body) > 0 {
			return preparedBlock{}, invalid(CodeInvalidBlock, "a snapshot block takes no body; name the panel block with from_block_id")
		}
		frozen, err := s.freeze(ctx, by, folder, observationID, in.FromBlockID, readable)
		if err != nil {
			return preparedBlock{}, err
		}
		prepared.snapshot = &frozen
	case KindRun:
		return preparedBlock{}, invalid(CodeKindNotAddable, "run blocks are added by agent runs, not through the API")
	default:
		return preparedBlock{}, invalid(CodeInvalidBlock, "kind must be text, panel or snapshot")
	}
	if err := refuseHeight(in.Kind, in.Height); err != nil {
		return preparedBlock{}, err
	}
	return prepared, nil
}

type blockFilter func(dbsqlc.ObservationBlock) bool

func anyBlock(dbsqlc.ObservationBlock) bool { return true }

func (s *Service) freeze(ctx context.Context, by auth.Principal, folder folders.Folder, observationID, sourceID pgtype.UUID, readable blockFilter) (frozenSnapshot, error) {
	notPanel := invalid(CodeInvalidBlock, "from_block_id must name a panel block of this observation")
	if !sourceID.Valid || !observationID.Valid {
		return frozenSnapshot{}, notPanel
	}
	source, err := s.store.block(ctx, sourceID)
	switch {
	case errors.Is(err, ErrNotFound):
		return frozenSnapshot{}, notPanel
	case err != nil:
		return frozenSnapshot{}, err
	case source.ObservationID != observationID || Kind(source.Kind) != KindPanel || !readable(source):
		return frozenSnapshot{}, notPanel
	}
	parent, err := s.store.observation(ctx, observationID)
	if err != nil {
		return frozenSnapshot{}, err
	}
	var body PanelBody
	if err := json.Unmarshal(source.Body, &body); err != nil {
		return frozenSnapshot{}, fmt.Errorf("decode panel block: %w", err)
	}
	return s.freezeBody(ctx, by, folder, parent, body)
}

func (s *Service) freezeBody(ctx context.Context, by auth.Principal, folder folders.Folder, parent dbsqlc.Observation, body PanelBody) (frozenSnapshot, error) {
	d, from, to, err := wrapBody(parent, body)
	if err != nil {
		return frozenSnapshot{}, err
	}
	frozen, err := s.freezer.Freeze(folders.ReadingIn(ctx, folder), by, d, BlockPanelID, from, to)
	if err != nil {
		return frozenSnapshot{}, err
	}
	if len(frozen.Data) > MaxSnapshotBytes {
		return frozenSnapshot{}, ErrSnapshotTooLarge
	}
	panel, query, err := splitQueries(body.Panel)
	if err != nil {
		return frozenSnapshot{}, err
	}
	return frozenSnapshot{panel: panel, query: query, frames: frozen.Data, userScoped: frozen.UserScoped, from: from, to: to, datasources: frozenRefs(d, frozen)}, nil
}

func frozenRefs(d *spec.Dashboard, frozen Frozen) []string {
	refs := queryproxy.DatasourceRefs(d)
	for _, uid := range frozen.Datasources {
		if !slices.Contains(refs, uid) {
			refs = append(refs, uid)
		}
	}
	return refs
}

func splitQueries(panel json.RawMessage) (json.RawMessage, json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(panel, &fields); err != nil {
		return nil, nil, fmt.Errorf("decode panel: %w", err)
	}
	query := fields["queries"]
	if len(query) == 0 || string(query) == "null" {
		query = json.RawMessage("[]")
	}
	delete(fields, "queries")
	rest, err := json.Marshal(fields)
	if err != nil {
		return nil, nil, fmt.Errorf("encode panel: %w", err)
	}
	return rest, query, nil
}

func wrapBlock(parent dbsqlc.Observation, block dbsqlc.ObservationBlock) (*spec.Dashboard, time.Time, time.Time, error) {
	var body PanelBody
	if err := json.Unmarshal(block.Body, &body); err != nil {
		return nil, time.Time{}, time.Time{}, fmt.Errorf("decode panel block: %w", err)
	}
	return wrapBody(parent, body)
}

func wrapBody(parent dbsqlc.Observation, body PanelBody) (*spec.Dashboard, time.Time, time.Time, error) {
	from, to := blockRange(body, timePtr(parent.TimeFrom), timePtr(parent.TimeTo), time.Now().UTC())
	from, to = from.Truncate(storedPrecision), to.Truncate(storedPrecision)
	d, err := answers.EvidenceSpecWith(parent.Title, from, to, []json.RawMessage{body.Panel}, body.Variables)
	if err != nil {
		return nil, time.Time{}, time.Time{}, fmt.Errorf("wrap panel block: %w", err)
	}
	d.Panels[0].ID = BlockPanelID
	return d, from, to, nil
}

func blockRange(body PanelBody, observationFrom, observationTo *time.Time, now time.Time) (time.Time, time.Time) {
	switch {
	case body.From != nil && body.To != nil:
		return *body.From, *body.To
	case observationFrom != nil && observationTo != nil:
		return *observationFrom, *observationTo
	}
	return now.Add(-defaultPanelRange), now
}

func (s *Service) PanelDashboard(ctx context.Context, by auth.Principal, blockID pgtype.UUID) (*spec.Dashboard, time.Time, time.Time, error) {
	parent, _, block, err := s.panelBlock(ctx, by, blockID)
	if err != nil {
		return nil, time.Time{}, time.Time{}, err
	}
	return wrapBlock(parent, block)
}

func (s *Service) PanelData(ctx context.Context, by auth.Principal, blockID pgtype.UUID) (*spec.Dashboard, folders.Folder, error) {
	parent, folder, block, err := s.panelBlock(ctx, by, blockID)
	if err != nil {
		return nil, folders.Folder{}, err
	}
	d, _, _, err := wrapBlock(parent, block)
	return d, folder, err
}

func (s *Service) DraftPanelData(ctx context.Context, by auth.Principal, observationID, blockID pgtype.UUID, panel json.RawMessage) (*spec.Dashboard, folders.Folder, error) {
	parent, folder, abilities, err := s.open(ctx, by, observationID)
	if err != nil {
		return nil, folders.Folder{}, err
	}
	if _, ok := addedState(abilities); !ok {
		return nil, folders.Folder{}, folders.ErrForbidden
	}
	var draft PanelBody
	if blockID.Valid {
		if draft, err = s.draftBase(ctx, by, abilities, observationID, blockID); err != nil {
			return nil, folders.Folder{}, err
		}
	}
	draft.Panel = panel
	raw, err := json.Marshal(draft)
	if err != nil {
		return nil, folders.Folder{}, fmt.Errorf("encode draft panel body: %w", err)
	}
	body, err := panelBody(raw)
	if err != nil {
		return nil, folders.Folder{}, err
	}
	d, _, _, err := wrapBody(parent, body)
	return d, folder, err
}

func (s *Service) draftBase(ctx context.Context, by auth.Principal, abilities folders.Abilities, observationID, blockID pgtype.UUID) (PanelBody, error) {
	block, err := s.store.block(ctx, blockID)
	if err != nil {
		return PanelBody{}, err
	}
	if block.ObservationID != observationID || Kind(block.Kind) != KindPanel || !visibleTo(block, abilities, actor.Of(by, origin.Origin{}, "")) {
		return PanelBody{}, ErrNotFound
	}
	var base PanelBody
	if err := json.Unmarshal(block.Body, &base); err != nil {
		return PanelBody{}, fmt.Errorf("decode panel block: %w", err)
	}
	return base, nil
}

func (s *Service) panelBlock(ctx context.Context, by auth.Principal, blockID pgtype.UUID) (dbsqlc.Observation, folders.Folder, dbsqlc.ObservationBlock, error) {
	block, err := s.store.block(ctx, blockID)
	if err != nil {
		return dbsqlc.Observation{}, folders.Folder{}, dbsqlc.ObservationBlock{}, err
	}
	parent, folder, abilities, err := s.open(ctx, by, block.ObservationID)
	if err != nil {
		return dbsqlc.Observation{}, folders.Folder{}, dbsqlc.ObservationBlock{}, err
	}
	if Kind(block.Kind) != KindPanel || !visibleTo(block, abilities, actor.Of(by, origin.Origin{}, "")) {
		return dbsqlc.Observation{}, folders.Folder{}, dbsqlc.ObservationBlock{}, ErrNotFound
	}
	return parent, folder, block, nil
}

func (s *Service) AddBlock(ctx context.Context, by auth.Principal, observationID pgtype.UUID, in BlockInput) (Block, error) {
	_, folder, abilities, err := s.open(ctx, by, observationID)
	if err != nil {
		return Block{}, err
	}
	if _, ok := addedState(abilities); !ok {
		return Block{}, folders.ErrForbidden
	}
	viewer := actor.Of(by, origin.Origin{}, "")
	prepared, err := s.prepare(ctx, by, folder, observationID, in, func(b dbsqlc.ObservationBlock) bool { return visibleTo(b, abilities, viewer) })
	if err != nil {
		return Block{}, err
	}
	var added dbsqlc.ObservationBlock
	var held folders.Abilities
	var who actor.Actor
	var readerAt int
	err = s.writeContent(ctx, by, observationID, in.RunID, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, by actor.Actor) error {
		state, ok := addedState(abilities)
		if !ok {
			return folders.ErrForbidden
		}
		rows, err := q.BlocksOfObservation(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("list observation blocks: %w", err)
		}
		placed := prepared
		placed.position = storedPosition(readableBlocks(rows, abilities, by), prepared.position)
		if added, err = s.insertBlock(ctx, q, row, placed, state, by); err != nil {
			return err
		}
		held, who = abilities, by
		if rows, err = q.BlocksOfObservation(ctx, row.ID); err != nil {
			return fmt.Errorf("list observation blocks: %w", err)
		}
		readerAt = readerPosition(readableBlocks(rows, abilities, by), added.Position)
		return nil
	})
	if err != nil {
		return Block{}, err
	}
	shown := blockOf(added, held, who)
	shown.Position = readerAt
	return s.resolved(ctx, s.access.Sight(by), shown)
}

func readableBlocks(rows []dbsqlc.ObservationBlock, abilities folders.Abilities, viewer actor.Actor) []dbsqlc.ObservationBlock {
	return slices.DeleteFunc(slices.Clone(rows), func(b dbsqlc.ObservationBlock) bool { return !visibleTo(b, abilities, viewer) })
}

func storedPosition(shown []dbsqlc.ObservationBlock, reader *int) *int {
	if reader == nil || *reader >= len(shown) {
		return nil
	}
	stored := int(shown[max(0, *reader)].Position)
	return &stored
}

func readerPosition(shown []dbsqlc.ObservationBlock, stored int32) int {
	return len(slices.DeleteFunc(slices.Clone(shown), func(b dbsqlc.ObservationBlock) bool { return b.Position >= stored }))
}

func (s *Service) insertBlock(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, p preparedBlock, state BlockState, by actor.Actor) (dbsqlc.ObservationBlock, error) {
	position, err := makeRoom(ctx, q, parent.ID, p.kind, p.position)
	if err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	row, err := s.putBlock(ctx, q, parent, p, position, state, by, agentWriter(by))
	if err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	return row, s.blockChanged(ctx, q, parent, row, by, activity.TypeObservationBlockAdded)
}

func (s *Service) putBlock(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, p preparedBlock, position int32, state BlockState, by actor.Actor, agentText bool) (dbsqlc.ObservationBlock, error) {
	if err := s.placeBlock(ctx, q, parent, p.kind, p.body, p.snapshot); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	cols, err := by.Columns()
	if err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	body, snapshotID, err := insertBlockSnapshot(ctx, q, parent, p, cols)
	if err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	row, err := q.InsertBlock(ctx, dbsqlc.InsertBlockParams{
		ObservationID: parent.ID,
		Kind:          string(p.kind),
		State:         string(state),
		Position:      position,
		Width:         string(p.width),
		Height:        pgInt4(p.height),
		Body:          body,
		SnapshotID:    snapshotID,
		CreatedByKind: cols.Kind,
		CreatedByID:   cols.ID,
		CreatedByName: cols.Name,
		Origin:        cols.Origin,
		OriginClient:  cols.Client,
		RunID:         blockRun(p, cols),
		AgentText:     agentText,
	})
	if err != nil {
		return dbsqlc.ObservationBlock{}, fmt.Errorf("insert observation block: %w", err)
	}
	return row, addVersion(ctx, q, row.ID, by)
}

func makeRoom(ctx context.Context, q *dbsqlc.Queries, observationID pgtype.UUID, kind Kind, requested *int) (int32, error) {
	counts, err := q.CountBlocks(ctx, observationID)
	if err != nil {
		return 0, fmt.Errorf("count observation blocks: %w", err)
	}
	total := int(counts.Total)
	counts.Total++
	if kind == KindPanel || kind == KindSnapshot {
		counts.Panels++
	}
	if err := overfull(counts); err != nil {
		return 0, err
	}
	return openGap(ctx, q, observationID, total, requested)
}

func overfull(counts dbsqlc.CountBlocksRow) error {
	if counts.Total > MaxBlocks {
		return ErrTooManyBlocks
	}
	if counts.Panels > MaxPanelBlocks {
		return ErrTooManyPanels
	}
	return nil
}

func openGap(ctx context.Context, q *dbsqlc.Queries, observationID pgtype.UUID, total int, requested *int) (int32, error) {
	position := httpapi.Int32(clamp(requested, total, total))
	if int(position) < total {
		err := q.ShiftBlocks(ctx, dbsqlc.ShiftBlocksParams{ObservationID: observationID, Delta: 1, FromPosition: position, ToPosition: math.MaxInt32})
		if err != nil {
			return 0, fmt.Errorf("make room for a block: %w", err)
		}
	}
	return position, nil
}

func blockRun(p preparedBlock, cols actor.Columns) pgtype.UUID {
	if p.run.Valid {
		return p.run
	}
	return cols.RunID
}

func insertBlockSnapshot(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, p preparedBlock, cols actor.Columns) (json.RawMessage, pgtype.UUID, error) {
	if p.snapshot == nil {
		return p.body, pgtype.UUID{}, nil
	}
	snap, err := q.InsertSnapshot(ctx, dbsqlc.InsertSnapshotParams{
		ObservationID:  parent.ID,
		Panel:          p.snapshot.panel,
		Query:          p.snapshot.query,
		Frames:         p.snapshot.frames,
		UserScoped:     p.snapshot.userScoped,
		DatasourceUids: p.snapshot.datasources,
		TimeFrom:       pgtype.Timestamptz{Time: p.snapshot.from, Valid: true},
		TimeTo:         pgtype.Timestamptz{Time: p.snapshot.to, Valid: true},
		CreatedByKind:  cols.Kind,
		CreatedByID:    cols.ID,
		CreatedByName:  cols.Name,
		Origin:         cols.Origin,
		OriginClient:   cols.Client,
		RunID:          cols.RunID,
	})
	if err != nil {
		return nil, pgtype.UUID{}, fmt.Errorf("insert snapshot: %w", err)
	}
	body, err := json.Marshal(map[string]string{"snapshot_id": snap.ID.String()})
	if err != nil {
		return nil, pgtype.UUID{}, fmt.Errorf("encode snapshot block body: %w", err)
	}
	return body, snap.ID, nil
}

func clamp(requested *int, fallback, ceiling int) int {
	if requested == nil {
		return fallback
	}
	return max(0, min(*requested, ceiling))
}

type blockFunc func(q *dbsqlc.Queries, parent dbsqlc.Observation, current dbsqlc.ObservationBlock, abilities folders.Abilities, by actor.Actor) error

func (s *Service) changeBlock(ctx context.Context, by auth.Principal, blockID, runID pgtype.UUID, fn blockFunc) error {
	located, err := s.store.block(ctx, blockID)
	if err != nil {
		return err
	}
	return s.write(ctx, by, located.ObservationID, runID, func(q *dbsqlc.Queries, parent dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		current, err := currentBlock(ctx, q, blockID)
		if err != nil {
			return err
		}
		return fn(q, parent, current, abilities, who)
	})
}

func currentBlock(ctx context.Context, q *dbsqlc.Queries, blockID pgtype.UUID) (dbsqlc.ObservationBlock, error) {
	current, err := q.BlockByID(ctx, blockID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dbsqlc.ObservationBlock{}, ErrNotFound
	case err != nil:
		return dbsqlc.ObservationBlock{}, fmt.Errorf("lock observation block: %w", err)
	}
	return current, nil
}

func (s *Service) changeContentBlock(ctx context.Context, by auth.Principal, blockID, runID pgtype.UUID, fn blockFunc) error {
	return s.changeBlock(ctx, by, blockID, runID, func(q *dbsqlc.Queries, parent dbsqlc.Observation, current dbsqlc.ObservationBlock, abilities folders.Abilities, who actor.Actor) error {
		if err := placement.RunWrite(ctx, q, who, parent.FolderID); err != nil {
			return err
		}
		return fn(q, parent, current, abilities, who)
	})
}

func agentWriter(who actor.Actor) bool {
	return who.RunID != "" || who.Origin.Kind == origin.MCP || who.Kind == auth.KindServiceAccount
}

func authored(row dbsqlc.ObservationBlock, who actor.Actor) bool {
	return row.CreatedByKind == string(who.Kind) && row.CreatedByID.String() == who.ID
}

func blockPermit(current dbsqlc.ObservationBlock, a BlockAction, abilities folders.Abilities, who actor.Actor) error {
	return permit(BlockMachine, BlockState(current.State), a, can(abilities, authored(current, who)))
}

func staleVersion(ctx context.Context, q *dbsqlc.Queries, sight *actor.Sight, current dbsqlc.ObservationBlock, version int, abilities folders.Abilities, who actor.Actor) error {
	if int(current.Version) == version {
		return nil
	}
	block := blockOf(current, abilities, who)
	err := actor.Resolve(ctx, q, sight, &block.Actor)
	if err == nil {
		err = &ConflictError{Current: block}
	}
	return err
}

func blockEvent(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, block dbsqlc.ObservationBlock) (blockEventData, error) {
	title, err := blockTitle(ctx, q, block)
	return blockEventData{Title: parent.Title, BlockID: block.ID.String(), BlockKind: Kind(block.Kind), BlockTitle: title}, err
}

func blockTitle(ctx context.Context, q *dbsqlc.Queries, block dbsqlc.ObservationBlock) (string, error) {
	switch Kind(block.Kind) {
	case KindPanel:
		var body PanelBody
		if json.Unmarshal(block.Body, &body) != nil {
			return "", nil
		}
		return panelTitle(body.Panel), nil
	case KindSnapshot:
		snap, err := q.SnapshotByID(ctx, block.SnapshotID)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("read the snapshot of a block: %w", err)
		}
		return panelTitle(snap.Panel), nil
	}
	return "", nil
}

func (s *Service) UpdateBlock(ctx context.Context, by auth.Principal, blockID pgtype.UUID, in BlockChange) (Block, error) {
	if err := checkChange(in); err != nil {
		return Block{}, err
	}
	if err := validateHeight(in.Height.Pixels); err != nil {
		return Block{}, err
	}
	var updated dbsqlc.ObservationBlock
	var held folders.Abilities
	var who actor.Actor
	sight := s.access.Sight(by)
	err := s.changeContentBlock(ctx, by, blockID, in.RunID, func(q *dbsqlc.Queries, parent dbsqlc.Observation, current dbsqlc.ObservationBlock, abilities folders.Abilities, by actor.Actor) error {
		row, err := s.changeRow(ctx, q, sight, parent, current, in, abilities, by, agentWriter(by), addOrExtendVersion)
		if err != nil {
			return err
		}
		updated, held, who = row, abilities, by
		return s.blockChanged(ctx, q, parent, row, by, activity.TypeObservationBlockUpdated)
	})
	if err != nil {
		return Block{}, err
	}
	return s.resolved(ctx, sight, blockOf(updated, held, who))
}

func checkChange(in BlockChange) error {
	if len(in.Body) == 0 && in.Width == nil && !in.Height.Set && in.Position == nil && !in.FollowPage {
		return ErrNothingToUpdate
	}
	if in.FollowPage && len(in.Body) > 0 {
		return invalid(CodeInvalidBlock, "follow_page clears the panel's own range; send it without a body")
	}
	if in.Width != nil {
		return validateWidth(*in.Width)
	}
	return nil
}

func changedBlock(ctx context.Context, q *dbsqlc.Queries, current dbsqlc.ObservationBlock, in BlockChange) (dbsqlc.UpdateBlockParams, error) {
	params := dbsqlc.UpdateBlockParams{
		ID: current.ID, Version: current.Version, FromStates: BlockMachine.From(BlockUpdate),
		Body: current.Body, Width: current.Width, Height: current.Height, Position: current.Position,
	}
	if len(in.Body) > 0 && !resendsStoredText(current, in.Body) {
		body, err := normalBody(Kind(current.Kind), in.Body)
		if err != nil {
			return params, err
		}
		params.Body = body
	}
	if in.FollowPage {
		body, err := followingPage(current)
		if err != nil {
			return params, err
		}
		params.Body = body
	}
	if in.Width != nil {
		params.Width = string(*in.Width)
	}
	if in.Height.Set {
		params.Height = pgInt4(in.Height.Pixels)
	}
	if in.Position != nil {
		position, err := moveBlock(ctx, q, current, *in.Position)
		if err != nil {
			return params, err
		}
		params.Position = position
	}
	return params, nil
}

func followingPage(current dbsqlc.ObservationBlock) (json.RawMessage, error) {
	if Kind(current.Kind) != KindPanel {
		return nil, invalid(CodeInvalidBlock, "follow_page applies only to a panel block")
	}
	var body PanelBody
	if err := json.Unmarshal(current.Body, &body); err != nil {
		return nil, fmt.Errorf("decode stored panel body: %w", err)
	}
	body.From, body.To = nil, nil
	return json.Marshal(body)
}

func resendsStoredText(current dbsqlc.ObservationBlock, raw json.RawMessage) bool {
	if Kind(current.Kind) != KindText {
		return false
	}
	var stored, sent struct {
		Markdown *string `json:"markdown"`
	}
	if json.Unmarshal(current.Body, &stored) != nil || decodeStrict(raw, &sent) != nil {
		return false
	}
	return stored.Markdown != nil && sent.Markdown != nil && *stored.Markdown == *sent.Markdown
}

func moveBlock(ctx context.Context, q *dbsqlc.Queries, current dbsqlc.ObservationBlock, requested int) (int32, error) {
	counts, err := q.CountBlocks(ctx, current.ObservationID)
	if err != nil {
		return 0, fmt.Errorf("count observation blocks: %w", err)
	}
	target := httpapi.Int32(clamp(&requested, 0, int(counts.Total)-1))
	shift := dbsqlc.ShiftBlocksParams{ObservationID: current.ObservationID, ExceptID: current.ID}
	switch {
	case target < current.Position:
		shift.Delta, shift.FromPosition, shift.ToPosition = 1, target, current.Position-1
	case target > current.Position:
		shift.Delta, shift.FromPosition, shift.ToPosition = -1, current.Position+1, target
	default:
		return target, nil
	}
	if err := q.ShiftBlocks(ctx, shift); err != nil {
		return 0, fmt.Errorf("reorder observation blocks: %w", err)
	}
	return target, nil
}

func (s *Service) KeepBlock(ctx context.Context, by auth.Principal, blockID pgtype.UUID, version int, runID pgtype.UUID) (Block, error) {
	var kept dbsqlc.ObservationBlock
	var held folders.Abilities
	var who actor.Actor
	sight := s.access.Sight(by)
	err := s.changeContentBlock(ctx, by, blockID, runID, func(q *dbsqlc.Queries, parent dbsqlc.Observation, current dbsqlc.ObservationBlock, abilities folders.Abilities, by actor.Actor) error {
		if err := blockPermit(current, BlockKeep, abilities, by); err != nil {
			return err
		}
		if err := staleVersion(ctx, q, sight, current, version, abilities, by); err != nil {
			return err
		}
		row, err := q.KeepBlock(ctx, dbsqlc.KeepBlockParams{ID: blockID, Version: current.Version, FromStates: BlockMachine.From(BlockKeep)})
		if err != nil {
			return fmt.Errorf("keep observation block: %w", err)
		}
		if err := addVersion(ctx, q, row.ID, by); err != nil {
			return err
		}
		kept, held, who = row, abilities, by
		return s.blockChanged(ctx, q, parent, row, by, activity.TypeObservationBlockKept)
	})
	if err != nil {
		return Block{}, err
	}
	return s.resolved(ctx, sight, blockOf(kept, held, who))
}

func (s *Service) resolved(ctx context.Context, sight *actor.Sight, block Block) (Block, error) {
	err := actor.Resolve(ctx, s.store.db.Queries(), sight, &block.Actor)
	return block, err
}

func (s *Service) RemoveBlock(ctx context.Context, by auth.Principal, blockID pgtype.UUID, version int, runID pgtype.UUID) error {
	return s.deleteBlock(ctx, by, blockID, BlockRemove, &version, runID, activity.TypeObservationBlockRemoved)
}

func (s *Service) DiscardBlock(ctx context.Context, by auth.Principal, blockID pgtype.UUID, runID pgtype.UUID) error {
	return s.deleteBlock(ctx, by, blockID, BlockDiscard, nil, runID, activity.TypeObservationBlockDiscarded)
}

func (s *Service) deleteBlock(ctx context.Context, by auth.Principal, blockID pgtype.UUID, action BlockAction, version *int, runID pgtype.UUID, event string) error {
	sight := s.access.Sight(by)
	return s.changeBlock(ctx, by, blockID, runID, func(q *dbsqlc.Queries, parent dbsqlc.Observation, current dbsqlc.ObservationBlock, abilities folders.Abilities, by actor.Actor) error {
		if err := dropRow(ctx, q, sight, current, current.Position, action, version, abilities, by); err != nil {
			return err
		}
		return s.blockChanged(ctx, q, parent, current, by, event)
	})
}

func dropRow(ctx context.Context, q *dbsqlc.Queries, sight *actor.Sight, current dbsqlc.ObservationBlock, positionBeforeSave int32, action BlockAction, version *int, abilities folders.Abilities, by actor.Actor) error {
	if err := blockPermit(current, action, abilities, by); err != nil {
		return err
	}
	if version != nil {
		if err := staleVersion(ctx, q, sight, current, *version, abilities, by); err != nil {
			return err
		}
	}
	return takeOffPage(ctx, q, current, positionBeforeSave, BlockMachine.From(action), by)
}

func takeOffPage(ctx context.Context, q *dbsqlc.Queries, current dbsqlc.ObservationBlock, positionBeforeSave int32, from []string, by actor.Actor) error {
	if err := addRemovedVersion(ctx, q, current.ID, by, positionBeforeSave); err != nil {
		return err
	}
	n, err := q.DeleteBlock(ctx, dbsqlc.DeleteBlockParams{ID: current.ID, FromStates: from})
	if err != nil {
		return fmt.Errorf("delete observation block: %w", err)
	}
	if n != 1 {
		return ErrNotFound
	}
	err = q.ShiftBlocks(ctx, dbsqlc.ShiftBlocksParams{ObservationID: current.ObservationID, Delta: -1, FromPosition: current.Position + 1, ToPosition: math.MaxInt32})
	if err != nil {
		return fmt.Errorf("close the gap of a deleted block: %w", err)
	}
	return nil
}

func (s *Service) blockChanged(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, changed dbsqlc.ObservationBlock, by actor.Actor, event string) error {
	if err := s.contentChanged(ctx, q, parent, changed); err != nil {
		return err
	}
	return appendBlockEvent(ctx, q, parent, changed, by, event)
}

func (s *Service) contentChanged(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, changed dbsqlc.ObservationBlock) error {
	if err := q.TouchObservation(ctx, parent.ID); err != nil {
		return fmt.Errorf("touch observation: %w", err)
	}
	if inTerms(changed) {
		return s.reindexTerms(ctx, q, parent)
	}
	return nil
}

func appendBlockEvent(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, changed dbsqlc.ObservationBlock, by actor.Actor, event string) error {
	data, err := blockEvent(ctx, q, parent, changed)
	if err != nil {
		return err
	}
	if event == activity.TypeObservationBlockAdded {
		data.State = BlockState(changed.State)
	}
	return appendEvent(ctx, q, event, by, parent.ID, data)
}
