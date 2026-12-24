package revisions

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	ChatSubjectHome        = "home"
	ChatSubjectDashboard   = "dashboard"
	ChatSubjectObservation = "observation"
	ChatSubjectProposal    = "proposal"
	ChatSubjectAgent       = "agent"

	ChatPrivate = "private"
	ChatShared  = "shared"

	ChatOwnerWorkspace = "workspace"
)

var ErrChatSubjectNotFound = errors.New("the subject of the chat was not found")

type OpenChatInput struct {
	Subject    ChatSubject
	Visibility string
}

func (in OpenChatInput) check() error {
	switch in.Visibility {
	case "", ChatPrivate:
	default:
		return refused("visibility must be private: a shared chat is the one every dashboard, observation or proposal already has")
	}
	switch in.Subject.Kind {
	case ChatSubjectHome:
		if in.Subject.ID.Valid {
			return refused("a home chat has no subject id")
		}
	case ChatSubjectDashboard, ChatSubjectObservation, ChatSubjectProposal, ChatSubjectAgent:
		if !in.Subject.ID.Valid {
			return refused("a %s chat needs the subject id", in.Subject.Kind)
		}
	default:
		return refused("subject kind must be home, dashboard, observation, proposal or agent")
	}
	return nil
}

func keyShareChatSubject(ctx context.Context, q *dbsqlc.Queries, subject ChatSubject) error {
	var err error
	switch subject.Kind {
	case ChatSubjectProposal:
		_, err = q.KeyShareChatProposal(ctx, subject.ID)
	case ChatSubjectAgent:
		_, err = q.KeyShareChatAgent(ctx, subject.ID)
	default:
		return nil
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrChatSubjectNotFound
	case err != nil:
		return fmt.Errorf("lock the chat subject: %w", err)
	}
	return nil
}

func openingOn(subject ChatSubject, reader chatReader, scope []byte) (ChatOpening, chatSubject) {
	opening := ChatOpening{ID: pgtype.UUID{Bytes: uuid.New(), Valid: true}, OwnerKind: reader.kind, OwnerID: reader.id, Scope: scope}
	var held chatSubject
	switch subject.Kind {
	case ChatSubjectDashboard:
		opening.DashboardID, held.dashboard = subject.ID, subject.ID
	case ChatSubjectObservation:
		opening.ObservationID, held.observation = subject.ID, subject.ID
	case ChatSubjectProposal:
		opening.ProposalID = subject.ID
	case ChatSubjectAgent:
		opening.AgentID = subject.ID
	}
	return opening, held
}

func (s *Service) OpenChat(ctx context.Context, by auth.Principal, in OpenChatInput) (Chat, error) {
	if err := in.check(); err != nil {
		return Chat{}, err
	}
	reader, err := readerOf(by)
	if err != nil {
		return Chat{}, err
	}
	columns, err := actor.In(ctx, by, "").Columns()
	if err != nil {
		return Chat{}, fmt.Errorf("chat owner: %w", err)
	}
	visible, err := s.visibleFolders(ctx, by)
	if err != nil {
		return Chat{}, err
	}
	opening, held := openingOn(in.Subject, reader, scopeColumn(ctx))
	var row dbsqlc.GetChatRow
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := lockChatSubject(ctx, q, held); err != nil {
			return err
		}
		if err := keyShareChatSubject(ctx, q, in.Subject); err != nil {
			return err
		}
		if in.Subject.Kind != ChatSubjectHome {
			viewable, err := q.ChatSubjectViewable(ctx, dbsqlc.ChatSubjectViewableParams{Kind: in.Subject.Kind, ID: in.Subject.ID, Folders: visible, ReaderAdmin: reader.admin, ReaderKind: reader.kind, ReaderID: reader.id})
			switch {
			case err != nil:
				return fmt.Errorf("check the chat subject: %w", err)
			case !viewable:
				return ErrChatSubjectNotFound
			}
		}
		if err := s.conversations.OpenChat(ctx, q, opening); err != nil {
			return fmt.Errorf("open chat: %w", err)
		}
		target := audit.Target{Kind: "chat", ID: opening.ID.String(), DashboardID: nullUUID(opening.DashboardID), ObservationID: nullUUID(opening.ObservationID)}
		if err := audit.Record(ctx, q, audit.Event{Action: actionChatCreate, Target: target, Chat: nullUUID(opening.ID), By: columns.AuditBy()}); err != nil {
			return err
		}
		var err error
		row, err = q.GetChat(ctx, dbsqlc.GetChatParams{ID: opening.ID, OwnerKind: pgtype.Text{String: reader.kind, Valid: true}, OwnerID: reader.id, Folders: visible})
		if err != nil {
			return fmt.Errorf("read the opened chat: %w", err)
		}
		return nil
	})
	if err != nil {
		return Chat{}, err
	}
	return chatOfRow(row, reader), nil
}
