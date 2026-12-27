package observations

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/placement"
)

const (
	MaxPageChanges = 2 * MaxBlocks

	maxTempIDBytes = 64

	auditEdited audit.Action = "observation.edit"
)

var errTooManyChanges = invalid(CodeInvalidBlock, fmt.Sprintf("one request makes at most %d changes", MaxPageChanges))

type PageEdit struct {
	Changes []PageChange
	Layout  []PageLayout
}

type PageChange struct {
	Action  BlockAction
	BlockID pgtype.UUID
	Update  BlockChange
	TempID  string
	Add     BlockInput
	After   string
	add     preparedBlock
}

type PageLayout struct {
	ID     string
	Width  *Width
	Height HeightChange
}

type EditedPage struct {
	Blocks    []Block
	IDs       map[string]string
	UpdatedAt time.Time
}

func (s *Service) prepareChanges(ctx context.Context, by auth.Principal, changes []PageChange) ([]PageChange, error) {
	switch {
	case len(changes) == 0:
		return nil, ErrNothingToUpdate
	case len(changes) > MaxPageChanges:
		return nil, errTooManyChanges
	}
	prepared := slices.Clone(changes)
	named := make(map[string]bool, len(changes))
	for i := range prepared {
		change := &prepared[i]
		name := change.BlockID.String()
		if change.Action == BlockAdd {
			name = change.TempID
		}
		err := s.prepareChange(ctx, by, change)
		if err == nil && named[name] {
			err = invalid(CodeInvalidBlock, "one request changes a block once, and gives each new block its own temp_id")
		}
		if err != nil {
			return nil, &BlockError{Index: i, Err: err}
		}
		named[name] = true
	}
	return prepared, nil
}

func (s *Service) prepareChange(ctx context.Context, by auth.Principal, change *PageChange) error {
	switch change.Action {
	case BlockUpdate:
		return checkChange(change.Update)
	case BlockRemove:
		return nil
	case BlockAdd:
	default:
		return invalid(CodeInvalidBlock, "action must be add, update or remove")
	}
	switch {
	case change.TempID == "" || len(change.TempID) > maxTempIDBytes:
		return invalid(CodeInvalidBlock, fmt.Sprintf("temp_id must be 1 to %d bytes long", maxTempIDBytes))
	case change.After != "" && change.Add.Position != nil:
		return invalid(CodeInvalidBlock, "give either after or position, not both")
	case change.Add.Kind == KindSnapshot:
		return invalid(CodeKindNotAddable, "a snapshot reads its data first, so add it with POST /observations/{id}/blocks")
	}
	var err error
	change.add, err = s.prepare(ctx, by, folders.Folder{}, pgtype.UUID{}, change.Add, anyBlock)
	return err
}

func (s *Service) EditPage(ctx context.Context, by auth.Principal, observationID pgtype.UUID, in PageEdit) (EditedPage, error) {
	changes, err := s.prepareChanges(ctx, by, in.Changes)
	if err != nil {
		return EditedPage{}, err
	}
	var edited EditedPage
	sight := s.access.Sight(by)
	err = s.write(ctx, by, observationID, pgtype.UUID{}, func(q *dbsqlc.Queries, parent dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		w := &pageWriter{service: s, q: q, sight: sight, parent: parent, abilities: abilities, who: who, ids: map[string]pgtype.UUID{}}
		var err error
		edited, err = w.write(ctx, changes, in.Layout)
		return err
	})
	return edited, err
}

type pageWriter struct {
	service   *Service
	q         *dbsqlc.Queries
	sight     *actor.Sight
	parent    dbsqlc.Observation
	abilities folders.Abilities
	who       actor.Actor
	ids       map[string]pgtype.UUID
	moves     textMoves

	positionsBefore map[pgtype.UUID]int32
}

type changedRow struct {
	action BlockAction
	block  dbsqlc.ObservationBlock
}

func (w *pageWriter) write(ctx context.Context, changes []PageChange, layout []PageLayout) (EditedPage, error) {
	before, err := w.rows(ctx)
	if err != nil {
		return EditedPage{}, err
	}
	w.moves = possibleTextMoves(before, changes)
	w.positionsBefore = make(map[pgtype.UUID]int32, len(before))
	for _, block := range before {
		w.positionsBefore[block.ID] = block.Position
	}
	changed := make([]changedRow, len(changes))
	for i, change := range changes {
		block, err := w.apply(ctx, change)
		if err != nil {
			return EditedPage{}, &BlockError{Index: i, Err: err}
		}
		changed[i] = changedRow{action: change.Action, block: block}
	}
	if err := w.refuseOverfull(ctx, changes); err != nil {
		return EditedPage{}, err
	}
	arranged, err := w.arrange(ctx, layout)
	if err != nil {
		return EditedPage{}, err
	}
	if err := w.record(ctx, changed, arranged); err != nil {
		return EditedPage{}, err
	}
	return w.result(ctx, changed)
}

func (w *pageWriter) rows(ctx context.Context) ([]dbsqlc.ObservationBlock, error) {
	rows, err := w.q.BlocksOfObservation(ctx, w.parent.ID)
	if err != nil {
		return nil, fmt.Errorf("list observation blocks: %w", err)
	}
	return rows, nil
}

type textMoves struct {
	betweenBlocks bool
	fromAgent     bool
}

func possibleTextMoves(before []dbsqlc.ObservationBlock, changes []PageChange) textMoves {
	current := make(map[pgtype.UUID]dbsqlc.ObservationBlock, len(before))
	for _, block := range before {
		current[block.ID] = block
	}
	var moves textMoves
	texts := 0
	for _, change := range changes {
		if change.Action == BlockAdd {
			if change.Add.Kind == KindText {
				texts++
			}
			continue
		}
		block, onPage := current[change.BlockID]
		if !onPage || Kind(block.Kind) != KindText || change.Action == BlockUpdate && resendsStoredText(block, change.Update.Body) {
			continue
		}
		texts++
		moves.fromAgent = moves.fromAgent || block.AgentText
	}
	moves.betweenBlocks = texts > 1
	return moves
}

func (w *pageWriter) agentText(kind Kind) bool {
	return agentWriter(w.who) || kind == KindText && w.moves.fromAgent
}

type versionFunc func(ctx context.Context, q *dbsqlc.Queries, blockID pgtype.UUID, by actor.Actor) error

func (s *Service) changeRow(ctx context.Context, q *dbsqlc.Queries, sight *actor.Sight, parent dbsqlc.Observation, current dbsqlc.ObservationBlock, in BlockChange, abilities folders.Abilities, by actor.Actor, agentText bool, keepVersion versionFunc) (dbsqlc.ObservationBlock, error) {
	if err := blockPermit(current, BlockUpdate, abilities, by); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	if err := staleVersion(ctx, q, sight, current, in.Version, abilities, by); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	if err := refuseHeight(Kind(current.Kind), in.Height.Pixels); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	params, err := changedBlock(ctx, q, current, in)
	if err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	params.AgentText = agentText && !bytes.Equal(params.Body, current.Body)
	if err := s.placeBlock(ctx, q, parent, Kind(current.Kind), params.Body, nil); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	row, err := q.UpdateBlock(ctx, params)
	if err != nil {
		return dbsqlc.ObservationBlock{}, fmt.Errorf("update observation block: %w", err)
	}
	if bytes.Equal(row.Body, current.Body) {
		return row, nil
	}
	return row, keepVersion(ctx, q, row.ID, by)
}

func (w *pageWriter) apply(ctx context.Context, change PageChange) (dbsqlc.ObservationBlock, error) {
	if change.Action == BlockAdd {
		return w.add(ctx, change)
	}
	current, err := w.shownBlock(ctx, change.BlockID)
	if err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	if change.Action == BlockRemove {
		return current, dropRow(ctx, w.q, w.sight, current, w.positionsBefore[current.ID], BlockRemove, &change.Update.Version, w.abilities, w.who)
	}
	if err := placement.RunWrite(ctx, w.q, w.who, w.parent.FolderID); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	keepVersion := addOrExtendVersion
	if w.moves.betweenBlocks {
		keepVersion = addVersion
	}
	return w.service.changeRow(ctx, w.q, w.sight, w.parent, current, change.Update, w.abilities, w.who, w.agentText(Kind(current.Kind)), keepVersion)
}

func (w *pageWriter) add(ctx context.Context, change PageChange) (dbsqlc.ObservationBlock, error) {
	state, ok := addedState(w.abilities)
	if !ok {
		return dbsqlc.ObservationBlock{}, folders.ErrForbidden
	}
	if err := placement.RunWrite(ctx, w.q, w.who, w.parent.FolderID); err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	rows, err := w.rows(ctx)
	if err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	requested := storedPosition(readableBlocks(rows, w.abilities, w.who), change.add.position)
	if change.After != "" {
		id, _ := w.blockNamed(change.After)
		previous, err := w.shownBlock(ctx, id)
		if err != nil {
			return dbsqlc.ObservationBlock{}, err
		}
		requested = new(int(previous.Position) + 1)
	}
	position, err := openGap(ctx, w.q, w.parent.ID, len(rows), requested)
	if err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	block, err := w.service.putBlock(ctx, w.q, w.parent, change.add, position, state, w.who, w.agentText(change.add.kind))
	w.ids[change.TempID] = block.ID
	return block, err
}

func (w *pageWriter) blockNamed(name string) (pgtype.UUID, bool) {
	if id, added := w.ids[name]; added {
		return id, true
	}
	id, err := db.ParseUUID(name)
	return id, err == nil
}

func (w *pageWriter) shownBlock(ctx context.Context, id pgtype.UUID) (dbsqlc.ObservationBlock, error) {
	block, err := currentBlock(ctx, w.q, id)
	if err != nil {
		return dbsqlc.ObservationBlock{}, err
	}
	if block.ObservationID != w.parent.ID || !visibleTo(block, w.abilities, w.who) {
		return dbsqlc.ObservationBlock{}, ErrNotFound
	}
	return block, nil
}

func (w *pageWriter) refuseOverfull(ctx context.Context, changes []PageChange) error {
	counts, err := w.q.CountBlocks(ctx, w.parent.ID)
	if err != nil {
		return fmt.Errorf("count observation blocks: %w", err)
	}
	refused := overfull(counts)
	if refused == nil {
		return nil
	}
	for i, change := range slices.Backward(changes) {
		if change.Action == BlockAdd && (counts.Total > MaxBlocks || change.Add.Kind == KindPanel) {
			return &BlockError{Index: i, Err: refused}
		}
	}
	return nil
}

func (w *pageWriter) arrange(ctx context.Context, layout []PageLayout) ([]string, error) {
	if len(layout) == 0 {
		return nil, nil
	}
	items := make([]BlockLayout, len(layout))
	for i, item := range layout {
		id, known := w.blockNamed(item.ID)
		if !known {
			return nil, invalid(CodeInvalidBlock, "the layout names a block that is not on this observation")
		}
		items[i] = BlockLayout{ID: id, Width: item.Width, Height: item.Height}
	}
	if err := validateLayout(items); err != nil {
		return nil, err
	}
	rows, err := w.rows(ctx)
	if err != nil {
		return nil, err
	}
	return arrangeRows(ctx, w.q, w.parent, rows, items, w.abilities, w.who)
}

var editEvents = map[BlockAction]string{
	BlockAdd:    activity.TypeObservationBlockAdded,
	BlockUpdate: activity.TypeObservationBlockUpdated,
	BlockRemove: activity.TypeObservationBlockRemoved,
}

func (w *pageWriter) record(ctx context.Context, changed []changedRow, arranged []string) error {
	if err := w.q.TouchObservation(ctx, w.parent.ID); err != nil {
		return fmt.Errorf("touch observation: %w", err)
	}
	if slices.ContainsFunc(changed, func(c changedRow) bool { return inTerms(c.block) }) {
		if err := w.service.reindexTerms(ctx, w.q, w.parent); err != nil {
			return err
		}
	}
	inboxReadsEach := BlockState(changed[0].block.State) == BlockRequested && changed[0].action == BlockAdd
	if inboxReadsEach || len(changed) == 1 && len(arranged) == 0 {
		for _, c := range changed {
			if err := appendBlockEvent(ctx, w.q, w.parent, c.block, w.who, editEvents[c.action]); err != nil {
				return err
			}
		}
		return nil
	}
	did := slices.Clone(arranged)
	for _, c := range changed {
		did = append(did, string(c.action))
	}
	slices.Sort(did)
	_, err := activity.Append(ctx, w.q, activity.Entry{
		Type:        activity.TypeObservationUpdated,
		TargetID:    w.parent.ID,
		Owner:       activity.OnObservation(w.parent.ID),
		Actor:       w.who,
		Data:        eventData{Title: w.parent.Title},
		AuditAction: auditEdited,
		AuditOnly:   map[string]any{"changed": slices.Compact(did)},
	}, nil)
	return err
}

func (w *pageWriter) result(ctx context.Context, changed []changedRow) (EditedPage, error) {
	rows, err := w.rows(ctx)
	if err != nil {
		return EditedPage{}, err
	}
	shown, err := shownBlocks(ctx, w.q, w.sight, rows, w.abilities, w.who)
	if err != nil {
		return EditedPage{}, err
	}
	parent, err := w.q.ObservationByID(ctx, w.parent.ID)
	if err != nil {
		return EditedPage{}, fmt.Errorf("read the edited observation: %w", err)
	}
	edited := EditedPage{IDs: make(map[string]string, len(w.ids)), UpdatedAt: parent.UpdatedAt.Time.UTC()}
	for temp, id := range w.ids {
		edited.IDs[temp] = id.String()
	}
	edited.Blocks = slices.DeleteFunc(shown, func(b Block) bool {
		return !slices.ContainsFunc(changed, func(c changedRow) bool { return c.block.ID.String() == b.ID })
	})
	return edited, nil
}

func (s *Service) panelRange(ctx context.Context, by auth.Principal, observationID, blockID pgtype.UUID) (*time.Time, *time.Time, error) {
	parent, _, block, err := s.panelBlock(ctx, by, blockID)
	if err != nil {
		return nil, nil, err
	}
	if parent.ID != observationID {
		return nil, nil, ErrNotFound
	}
	_, from, to, err := wrapBlock(parent, block)
	return &from, &to, err
}
