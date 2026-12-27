package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
)

type OpenInput struct {
	Target   Target
	Version  *int
	PanelID  *string
	BlockID  *string
	Anchor   *anchor.Anchor
	ClientID pgtype.UUID
	Body     string
}

type placement struct {
	version      pgtype.Int4
	panelID      pgtype.Text
	latestPanels map[string]struct{}
	point        threadPoint
}

type threadPoint struct {
	anchor []byte
	block  pgtype.UUID
}

func checkPlacementShape(in OpenInput) error {
	if in.Target.Kind != KindDashboard {
		if in.Version != nil || in.PanelID != nil {
			return invalidTarget("version and panel_id apply only to a dashboard")
		}
		return nil
	}
	if in.Version != nil && !validVersion(*in.Version) {
		return &InvalidInputError{Code: CodeInvalidVersion, Message: "version must be a positive 32-bit integer"}
	}
	if in.PanelID != nil {
		return checkPanelID(*in.PanelID)
	}
	return nil
}

func (s *Service) placementOf(ctx context.Context, in OpenInput) (placement, error) {
	if err := checkPlacementShape(in); err != nil {
		return placement{}, err
	}
	if in.Target.Kind != KindDashboard {
		return placement{}, nil
	}
	latest, err := s.dashboards.LatestVersion(ctx, in.Target.ID)
	if errors.Is(err, dashboards.ErrNotFound) {
		return placement{}, ErrTargetNotFound
	}
	if err != nil {
		return placement{}, err
	}
	version := latest
	if in.Version != nil {
		if *in.Version > latest {
			return placement{}, ErrUnknownVersion
		}
		version = *in.Version
	}
	at := placement{version: pgtype.Int4{Int32: httpapi.Int32(version), Valid: true}}
	if in.PanelID == nil {
		return at, nil
	}
	onVersion, err := s.panels(ctx, in.Target.ID, version)
	if err != nil {
		return placement{}, err
	}
	if _, ok := onVersion[*in.PanelID]; !ok {
		return placement{}, ErrUnknownPanel
	}
	at.panelID = pgtype.Text{String: *in.PanelID, Valid: true}
	if at.latestPanels, err = s.panels(ctx, in.Target.ID, latest); err != nil {
		return placement{}, err
	}
	return at, nil
}

func (s *Service) OpenThread(ctx context.Context, by auth.Principal, in OpenInput, hook MessageHook) (Thread, Message, error) {
	sc, err := s.scopeOf(ctx, by, in.Target)
	if err != nil {
		return Thread{}, Message{}, err
	}
	w, err := s.open(ctx, by, sc, in, writeOptions{hook: hook})
	return w.thread, w.message, err
}

func (s *Service) pageDiscussionOf(ctx context.Context, sc scope, in OpenInput) (pgtype.UUID, error) {
	if sc.target.Kind != KindObservation || in.Anchor != nil {
		return pgtype.UUID{}, nil
	}
	id, err := s.db.Queries().ObservationThread(ctx, sc.target.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, nil
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("read the observation's page discussion: %w", err)
	}
	return id, nil
}

func (s *Service) open(ctx context.Context, by auth.Principal, sc scope, in OpenInput, opts writeOptions) (written, error) {
	in.Target = sc.target
	if !sc.abilities.Comment {
		return written{}, folders.ErrForbidden
	}
	first, err := s.firstMessageOf(ctx, by, in)
	if err != nil {
		return written{}, err
	}
	body, mentions, at, refs := first.body, first.mentions, first.at, first.refs
	author := actorOf(ctx, by)
	var thread Thread
	var message Message
	var threadID pgtype.UUID
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := lockTarget(ctx, q, sc, opts.lockForRun); err != nil {
			return err
		}
		opened, err := openThread(ctx, q, sc, newThreadAt(sc.target, at), author)
		if err != nil {
			return err
		}
		threadRow := opened.row
		threadID = threadRow.ID
		if err := refs.lock(ctx, q, sc.target, threadRow.ID); err != nil {
			return err
		}
		messageRow, err := writeMessage(ctx, q, author, by.Email, opened.firstMessage(newMessage{body: body, refs: refs, clientID: in.ClientID}))
		if err != nil {
			return err
		}
		recorded, err := s.recordMentions(ctx, q, by, sc.target, messageRow.ID, mentions, nil, first.runnable)
		if err != nil {
			return err
		}
		thread = threadOf(threadRow, at.latestPanels, sc.rights(true))
		message = messageOf(messageRow, recorded, by, sc.abilities.Comment)
		message.CanDelete = mayDelete(messageRow, by, sc, false)
		emit := emitter{scope: sc, thread: threadRow, actor: author}
		announce := emit.opened
		if !opened.created {
			announce = emit.replied
		}
		if err := announce(ctx, q, messageRow, recorded); err != nil {
			return err
		}
		if opts.hook == nil {
			return nil
		}
		return opts.hook(q, thread, message)
	})
	switch {
	case errors.Is(err, errReplayed):
		return s.replayed(ctx, by, sc, author, in.ClientID)
	case err != nil:
		return written{}, targetGone(err)
	}
	if opts.hook != nil {
		row, err := getThread(ctx, s.db.Queries(), threadID)
		if err != nil {
			return written{}, threadLookup(err)
		}
		thread = threadOf(row, at.latestPanels, sc.rights(true))
	}
	err = s.withAgents(ctx, s.db.Queries(), by, authorsOf(&message)...)
	return written{thread: thread, message: message}, err
}

type firstMessage struct {
	body     string
	mentions []Mention
	at       placement
	refs     messageRefs
	runnable runnableAgents
}

func (s *Service) firstMessageOf(ctx context.Context, by auth.Principal, in OpenInput) (firstMessage, error) {
	body, mentions, err := checkBody(in.Body)
	if err != nil {
		return firstMessage{}, err
	}
	at, err := s.placementOf(ctx, in)
	if err != nil {
		return firstMessage{}, err
	}
	refs, err := parseRefs(in.Target.Kind, in.BlockID, nil)
	if err != nil {
		return firstMessage{}, err
	}
	if at.point, err = pointOf(in, refs); err != nil {
		return firstMessage{}, err
	}
	runnable, err := s.runnableAmong(ctx, by, mentions)
	if err != nil {
		return firstMessage{}, err
	}
	return firstMessage{body: body, mentions: mentions, at: at, refs: refs, runnable: runnable}, nil
}

func pointOf(in OpenInput, refs messageRefs) (threadPoint, error) {
	if in.Anchor == nil {
		return threadPoint{}, nil
	}
	if in.Target.Kind != KindDashboard && in.Target.Kind != KindObservation {
		return threadPoint{}, invalidTarget("anchor applies only to a dashboard or an observation")
	}
	if err := in.Anchor.Validate(); err != nil {
		return threadPoint{}, &InvalidInputError{Code: CodeInvalidAnchor, Message: "anchor: " + err.Error()}
	}
	if refs.block.Valid {
		if err := in.Anchor.CheckOnBlock(); err != nil {
			return threadPoint{}, &InvalidInputError{Code: CodeInvalidAnchor, Message: err.Error()}
		}
	}
	raw, err := json.Marshal(in.Anchor)
	if err != nil {
		return threadPoint{}, fmt.Errorf("encode anchor: %w", err)
	}
	return threadPoint{anchor: raw, block: refs.block}, nil
}

func newThreadAt(t Target, at placement) newThread {
	params := newThread{dashboardVersion: at.version, panelID: at.panelID, anchor: at.point.anchor, blockID: at.point.block}
	switch t.Kind {
	case KindDashboard:
		params.dashboardID = t.ID
	case KindAnnotation:
		params.annotationID = t.ID
	case KindObservation:
		params.observationID = t.ID
	case KindProposal:
		params.proposalID = t.ID
	}
	return params
}
