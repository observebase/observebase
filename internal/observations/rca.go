package observations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/errgroup"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	MaxRCARevisions = 50

	CodePanelFailed        = "panel_failed"
	CodeRCALimit           = "rca_limit"
	CodeRCAShared          = "rca_shared"
	CodeRCAUnchanged       = "rca_unchanged"
	CodeObservationChanged = "observation_changed"
	codeQueryFailed        = "query_failed"
	panelFailedMessage     = "a panel could not be frozen"

	publishTimeout     = 2 * time.Minute
	publishConcurrency = 4
)

var (
	ErrRevisionNotFound   = errors.New("RCA revision not found")
	ErrRCALimit           = errors.New("an observation keeps at most 50 RCA revisions")
	ErrRCAShared          = errors.New("this revision still has public links; revoke them before withdrawing it")
	ErrObservationChanged = errors.New("the observation changed while it was being published; publish again")
	ErrPublishPersonal    = errors.New("an observation in My Dashboards is private; move it to a shared folder before publishing it")
)

type RCAUnchangedError struct {
	Revision int
}

func (e *RCAUnchangedError) Error() string {
	return fmt.Sprintf("revision %d already holds this page; change the observation before publishing again", e.Revision)
}

type PanelFailedError struct {
	BlockID  string
	Position int
	Err      error
}

func (e *PanelFailedError) Error() string {
	return fmt.Sprintf("%s: block %d", panelFailedMessage, e.Position)
}

func (e *PanelFailedError) Unwrap() error {
	return e.Err
}

func (e *PanelFailedError) Issue() spec.Issue {
	issue := spec.Issue{Path: fmt.Sprintf("/blocks/%d", e.Position), Code: codeQueryFailed, Message: panelFailedMessage}
	if status, code, message := queryproxy.Classify(e.Err); status != http.StatusInternalServerError {
		issue.Code, issue.Message = spec.IssueCode(code), message
	}
	return issue
}

type RCABlock struct {
	Kind       Kind            `json:"kind"`
	Markdown   string          `json:"markdown"`
	AgentText  bool            `json:"agent_text"`
	SnapshotID string          `json:"snapshot_id"`
	Title      string          `json:"title"`
	Panel      json.RawMessage `json:"panel"`
	Width      Width           `json:"width"`
	Height     *int            `json:"height,omitempty"`
}

func (b RCABlock) MarshalJSON() ([]byte, error) {
	if b.Kind == KindText {
		return json.Marshal(struct {
			Kind      Kind   `json:"kind"`
			Markdown  string `json:"markdown"`
			AgentText bool   `json:"agent_text,omitempty"`
			Width     Width  `json:"width"`
		}{b.Kind, b.Markdown, b.AgentText, b.Width})
	}
	return json.Marshal(struct {
		Kind       Kind            `json:"kind"`
		SnapshotID string          `json:"snapshot_id"`
		Title      string          `json:"title"`
		Panel      json.RawMessage `json:"panel"`
		Width      Width           `json:"width"`
		Height     *int            `json:"height,omitempty"`
	}{b.Kind, b.SnapshotID, b.Title, b.Panel, b.Width, b.Height})
}

type rcaContent struct {
	Blocks []RCABlock `json:"blocks"`
}

type RCA struct {
	ID             string
	ObservationID  string
	Revision       int
	Title          string
	Summary        string
	State          State
	RevisionState  RCAState
	AllowedActions []RCAAction
	From, To       *time.Time
	Blocks         []RCABlock
	Actor          actor.Actor
	CreatedAt      time.Time
}

type RCASummary struct {
	ID             string
	Revision       int
	Title          string
	Summary        string
	State          State
	RevisionState  RCAState
	AllowedActions []RCAAction
	Actor          actor.Actor
	CreatedAt      time.Time
}

type publishedEventData struct {
	Title    string `json:"title"`
	Revision int    `json:"revision"`
}

type snapshotRef struct {
	id    pgtype.UUID
	panel json.RawMessage
}

type heldAnswer struct {
	markdown string
	panels   []PanelBody
}

type frozenAnswer struct {
	markdown string
	panels   []frozenSnapshot
}

type heldRefs struct {
	markdown  string
	snapshots []snapshotRef
}

type frozenPage struct {
	panels  map[pgtype.UUID]frozenSnapshot
	answers map[pgtype.UUID]frozenAnswer
}

func publishable(rows []dbsqlc.ObservationBlock) []dbsqlc.ObservationBlock {
	out := make([]dbsqlc.ObservationBlock, 0, len(rows))
	for _, b := range rows {
		if BlockState(b.State) != BlockLive {
			continue
		}
		switch Kind(b.Kind) {
		case KindText, KindPanel, KindSnapshot:
			out = append(out, b)
		case KindRun:
			if _, ok := uncitedRun(b); ok {
				out = append(out, b)
			}
		}
	}
	return out
}

func uncitedRun(b dbsqlc.ObservationBlock) (pgtype.UUID, bool) {
	var body runBody
	if Kind(b.Kind) != KindRun || json.Unmarshal(b.Body, &body) != nil || len(body.Cites) > 0 {
		return pgtype.UUID{}, false
	}
	id, err := db.ParseUUID(body.RunID)
	return id, err == nil
}

func (s *Service) heldAnswers(ctx context.Context, by auth.Principal, parent dbsqlc.Observation, live []dbsqlc.ObservationBlock) (map[pgtype.UUID]heldAnswer, error) {
	held := make(map[pgtype.UUID]heldAnswer)
	if s.answers == nil {
		return held, nil
	}
	for _, b := range live {
		runID, ok := uncitedRun(b)
		if !ok {
			continue
		}
		copied, err := s.store.db.Queries().RunHasTextBlock(ctx, dbsqlc.RunHasTextBlockParams{ObservationID: parent.ID, RunID: runID})
		if err != nil {
			return nil, fmt.Errorf("check run result: %w", err)
		}
		if copied {
			continue
		}
		answer, found, err := s.answers(ctx, by, runID)
		if err != nil {
			return nil, fmt.Errorf("read the answer of run %s: %w", runID, err)
		}
		if !found || answer.ObservationID != parent.ID.String() {
			continue
		}
		in, err := conclusionOf(answers.Conclusion{RunID: runID, Title: answer.Title, Markdown: answer.Markdown, Evidence: answer.Evidence, From: answer.From, To: answer.To, Windows: answer.Windows, Causes: answer.Structured.Causes})
		if err != nil {
			return nil, err
		}
		h := heldAnswer{markdown: conclusionText(in)}
		for _, prepared := range s.conclusionPanels(ctx, in) {
			var body PanelBody
			if err := json.Unmarshal(prepared.body, &body); err != nil {
				return nil, fmt.Errorf("decode evidence panel: %w", err)
			}
			h.panels = append(h.panels, body)
		}
		held[b.ID] = h
	}
	return held, nil
}

func sameFrozenInputs(a, b dbsqlc.Observation) bool {
	return a.Title == b.Title && a.TimeFrom.Valid == b.TimeFrom.Valid && a.TimeFrom.Time.Equal(b.TimeFrom.Time) &&
		a.TimeTo.Valid == b.TimeTo.Valid && a.TimeTo.Time.Equal(b.TimeTo.Time)
}

func sameBlocks(a, b []dbsqlc.ObservationBlock) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Version != b[i].Version {
			return false
		}
	}
	return true
}

func panelTitle(panel json.RawMessage) string {
	var fields struct {
		Title string `json:"title"`
	}
	_ = json.Unmarshal(panel, &fields)
	return fields.Title
}

func rcaBlocks(blocks []dbsqlc.ObservationBlock, refs map[pgtype.UUID]snapshotRef, held map[pgtype.UUID]heldRefs) ([]RCABlock, error) {
	out := make([]RCABlock, 0, len(blocks))
	for _, b := range blocks {
		if Kind(b.Kind) == KindRun {
			answer, ok := held[b.ID]
			if !ok {
				continue
			}
			out = append(out, RCABlock{Kind: KindText, Markdown: answer.markdown, AgentText: true, Width: WidthFull})
			for _, ref := range answer.snapshots {
				out = append(out, RCABlock{Kind: KindSnapshot, SnapshotID: ref.id.String(), Panel: ref.panel, Title: panelTitle(ref.panel), Width: WidthFull})
			}
			continue
		}
		item := RCABlock{Kind: Kind(b.Kind), Width: Width(b.Width)}
		if item.Kind == KindText {
			var body TextBody
			if err := json.Unmarshal(b.Body, &body); err != nil {
				return nil, fmt.Errorf("decode text block: %w", err)
			}
			item.Markdown, item.AgentText = body.Markdown, b.AgentText
			out = append(out, item)
			continue
		}
		ref, ok := refs[b.ID]
		if !ok {
			return nil, fmt.Errorf("block %s has no snapshot", b.ID)
		}
		item.Kind = KindSnapshot
		item.SnapshotID, item.Panel, item.Title = ref.id.String(), ref.panel, panelTitle(ref.panel)
		item.Height = heightOf(b.Height)
		out = append(out, item)
	}
	return out, nil
}

func (s *Service) Publish(ctx context.Context, by auth.Principal, observationID pgtype.UUID) (RCA, error) {
	row, folder, abilities, err := s.open(ctx, by, observationID)
	if err != nil {
		return RCA{}, err
	}
	rca, err := s.publish(ctx, by, row, folder, abilities)
	if err != nil {
		viewer := actor.Of(by, origin.Origin{}, "")
		return RCA{}, refusedPublish(err, State(row.State), observationOf(row, folder, abilities, viewer, pgtype.UUID{}, 0).AllowedActions)
	}
	rca.RevisionState = RCAPublished
	rca.AllowedActions = allowedRCAActions(RCAPublished, folder, abilities)
	err = actor.Resolve(ctx, s.store.db.Queries(), s.access.Sight(by), &rca.Actor)
	return rca, err
}

func (s *Service) publish(ctx context.Context, by auth.Principal, row dbsqlc.Observation, folder folders.Folder, abilities folders.Abilities) (RCA, error) {
	observationID := row.ID
	if err := permit(Machine, State(row.State), ActionPublish, can(abilities, false)); err != nil {
		return RCA{}, err
	}
	if folder.Personal {
		return RCA{}, ErrPublishPersonal
	}
	revisions, err := s.store.db.Queries().NextRCARevision(ctx, observationID)
	if err != nil {
		return RCA{}, fmt.Errorf("count RCA revisions: %w", err)
	}
	if revisions.Total >= MaxRCARevisions {
		return RCA{}, ErrRCALimit
	}
	rows, err := s.store.blocks(ctx, observationID)
	if err != nil {
		return RCA{}, err
	}
	live := publishable(rows)
	held, err := s.heldAnswers(ctx, by, row, live)
	if err != nil {
		return RCA{}, err
	}
	frozen, err := s.freezePanels(ctx, by, folder, row, live, held)
	if err != nil {
		return RCA{}, err
	}
	var published dbsqlc.ObservationRca
	err = s.write(ctx, by, observationID, pgtype.UUID{}, func(q *dbsqlc.Queries, locked dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if err := permit(Machine, State(locked.State), ActionPublish, can(abilities, false)); err != nil {
			return err
		}
		if !sameFrozenInputs(row, locked) {
			return ErrObservationChanged
		}
		var err error
		published, err = s.insertRCA(ctx, q, locked, live, frozen, who)
		return err
	})
	if err != nil {
		return RCA{}, err
	}
	s.logger.InfoContext(ctx, "observation published",
		slog.String("actor_id", by.ID), slog.String("observation_id", observationID.String()), slog.Int("revision", int(published.Revision)))
	return rcaOf(published)
}

func (s *Service) freezePanels(ctx context.Context, by auth.Principal, folder folders.Folder, parent dbsqlc.Observation, live []dbsqlc.ObservationBlock, held map[pgtype.UUID]heldAnswer) (frozenPage, error) {
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(publishConcurrency)
	page := frozenPage{panels: make(map[pgtype.UUID]frozenSnapshot), answers: make(map[pgtype.UUID]frozenAnswer)}
	panels := make([]frozenSnapshot, len(live))
	answerPanels := make([][]frozenSnapshot, len(live))
	var stopped error
	run := func(b dbsqlc.ObservationBlock, freeze func() (frozenSnapshot, error), into *frozenSnapshot) {
		if stopped == nil {
			stopped = ctx.Err()
		}
		if stopped != nil {
			return
		}
		group.Go(func() error {
			snap, err := freeze()
			if err != nil {
				return s.panelFailure(ctx, parent.ID, b, err)
			}
			*into = snap
			return nil
		})
	}
	for i, b := range live {
		switch Kind(b.Kind) {
		case KindPanel:
			run(b, func() (frozenSnapshot, error) { return s.freeze(ctx, by, folder, parent.ID, b.ID, anyBlock) }, &panels[i])
		case KindRun:
			answer, ok := held[b.ID]
			if !ok {
				continue
			}
			answerPanels[i] = make([]frozenSnapshot, len(answer.panels))
			for j, body := range answer.panels {
				run(b, func() (frozenSnapshot, error) { return s.freezeBody(ctx, by, folder, parent, body) }, &answerPanels[i][j])
			}
		}
	}
	if err := group.Wait(); err != nil {
		return frozenPage{}, err
	}
	if stopped != nil {
		return frozenPage{}, stopped
	}
	for i, b := range live {
		switch Kind(b.Kind) {
		case KindPanel:
			page.panels[b.ID] = panels[i]
		case KindRun:
			if answer, ok := held[b.ID]; ok {
				page.answers[b.ID] = frozenAnswer{markdown: answer.markdown, panels: answerPanels[i]}
			}
		}
	}
	return page, nil
}

func (s *Service) panelFailure(ctx context.Context, observationID pgtype.UUID, b dbsqlc.ObservationBlock, err error) error {
	switch {
	case errors.Is(err, ErrSnapshotTooLarge), errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, &InvalidInputError{Code: CodeInvalidBlock}):
		return ErrObservationChanged
	}
	if status, _, _ := queryproxy.Classify(err); status == http.StatusInternalServerError {
		s.logger.ErrorContext(ctx, "freeze a panel for publishing",
			logattrs.Failure("internal", err, slog.String("observation_id", observationID.String()), slog.String("block_id", b.ID.String()))...)
	}
	return &PanelFailedError{BlockID: b.ID.String(), Position: int(b.Position), Err: err}
}

func (s *Service) ListRCAs(ctx context.Context, by auth.Principal, observationID pgtype.UUID) ([]RCASummary, error) {
	_, folder, abilities, err := s.open(ctx, by, observationID)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.db.Queries().ListRCAs(ctx, observationID)
	if err != nil {
		return nil, fmt.Errorf("list RCAs: %w", err)
	}
	out := make([]RCASummary, len(rows))
	authors := make([]*actor.Actor, len(rows))
	for i, r := range rows {
		state := rcaState(int(r.LiveLinks), int(r.Revision), int(rows[0].Revision))
		out[i] = RCASummary{
			ID:             r.ID.String(),
			Revision:       int(r.Revision),
			Title:          r.Title,
			Summary:        r.Summary.String,
			State:          State(r.ObservationState),
			RevisionState:  state,
			AllowedActions: allowedRCAActions(state, folder, abilities),
			Actor:          actorOf(r.CreatedByKind, r.CreatedByID, r.CreatedByName, r.Origin, r.OriginClient, r.RunID),
			CreatedAt:      r.CreatedAt.Time.UTC(),
		}
		authors[i] = &out[i].Actor
	}
	return out, actor.Resolve(ctx, s.store.db.Queries(), s.access.Sight(by), authors...)
}

func (s *Service) WithdrawRCA(ctx context.Context, by auth.Principal, observationID pgtype.UUID, revision int) error {
	if revision < 1 || revision > math.MaxInt32 {
		return ErrRevisionNotFound
	}
	err := s.write(ctx, by, observationID, pgtype.UUID{}, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if !mayWithdraw(abilities) {
			return folders.ErrForbidden
		}
		rcaID, err := q.LockRCAByRevision(ctx, dbsqlc.LockRCAByRevisionParams{ObservationID: observationID, Revision: httpapi.Int32(revision)})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrRevisionNotFound
		case err != nil:
			return fmt.Errorf("lock RCA revision: %w", err)
		}
		links, err := q.LiveRCALinkCount(ctx, rcaID)
		if err != nil {
			return fmt.Errorf("count RCA public links: %w", err)
		}
		next, err := q.NextRCARevision(ctx, observationID)
		if err != nil {
			return fmt.Errorf("read the newest RCA revision: %w", err)
		}
		state := rcaState(int(links), revision, int(next.Newest))
		if _, open := RCAMachine.Find(state, RCAWithdraw); !open {
			folder, _, err := s.locate(ctx, by, row.FolderID)
			if err != nil {
				return err
			}
			return refusedWithdraw(state, folder, abilities)
		}
		cols, err := who.Columns()
		if err != nil {
			return err
		}
		if _, err := q.TrashRCA(ctx, dbsqlc.TrashRCAParams{ID: rcaID, DeletedByKind: cols.Kind, DeletedByID: cols.ID, DeletedByName: cols.Name}); err != nil {
			return fmt.Errorf("move the RCA revision to the trash: %w", err)
		}
		return appendEvent(ctx, q, activity.TypeObservationRCAWithdrawn, who, observationID, publishedEventData{Title: row.Title, Revision: revision})
	})
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "observation revision withdrawn",
		slog.String("actor_id", by.ID), slog.String("observation_id", observationID.String()), slog.Int("revision", revision))
	return nil
}

func (s *Service) GetRCA(ctx context.Context, by auth.Principal, observationID pgtype.UUID, revision int) (RCA, error) {
	_, folder, abilities, err := s.open(ctx, by, observationID)
	if err != nil {
		return RCA{}, err
	}
	row, err := s.store.rca(ctx, observationID, revision)
	if err != nil {
		return RCA{}, err
	}
	rca, err := rcaOf(row)
	if err != nil {
		return RCA{}, err
	}
	q := s.store.db.Queries()
	links, err := q.LiveRCALinkCount(ctx, row.ID)
	if err != nil {
		return RCA{}, fmt.Errorf("count RCA public links: %w", err)
	}
	next, err := q.NextRCARevision(ctx, observationID)
	if err != nil {
		return RCA{}, fmt.Errorf("read the newest RCA revision: %w", err)
	}
	rca.RevisionState = rcaState(int(links), revision, int(next.Newest))
	rca.AllowedActions = allowedRCAActions(rca.RevisionState, folder, abilities)
	err = actor.Resolve(ctx, q, s.access.Sight(by), &rca.Actor)
	return rca, err
}

func (s *Service) RCASnapshotFrames(ctx context.Context, observationID pgtype.UUID, revision int, snapshotID pgtype.UUID) (json.RawMessage, error) {
	row, err := s.store.rca(ctx, observationID, revision)
	if err != nil {
		return nil, err
	}
	var content rcaContent
	if err := json.Unmarshal(row.Content, &content); err != nil {
		return nil, fmt.Errorf("decode RCA content: %w", err)
	}
	if !containsSnapshot(content.Blocks, snapshotID) {
		return nil, ErrNotFound
	}
	snap, err := s.store.db.Queries().RCASnapshot(ctx, dbsqlc.RCASnapshotParams{SnapshotID: snapshotID, ObservationID: observationID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, ErrNotFound
	case err != nil:
		return nil, fmt.Errorf("get RCA snapshot: %w", err)
	}
	return snap.Frames, nil
}

func containsSnapshot(blocks []RCABlock, id pgtype.UUID) bool {
	want := id.String()
	for _, b := range blocks {
		if b.Kind == KindSnapshot && b.SnapshotID == want {
			return true
		}
	}
	return false
}
