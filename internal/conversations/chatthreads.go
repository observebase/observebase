package conversations

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/objects"
)

func (s *Service) ChatTarget(ctx context.Context, by auth.Principal, chatID pgtype.UUID) (Target, error) {
	chat, err := s.readableChat(ctx, by, chatID.String())
	switch {
	case errors.Is(err, objects.ErrNotFound):
		return Target{}, ErrNotFound
	case err != nil:
		return Target{}, err
	}
	if chat.row.Visibility == visibilityPrivate {
		return Target{}, invalidTarget("chat_id must be a dashboard's, observation's or proposal's shared chat; read a private chat with its messages")
	}
	switch Kind(chat.row.SubjectKind) {
	case KindDashboard:
		return Target{Kind: KindDashboard, ID: chat.row.DashboardID}, nil
	case KindObservation:
		return Target{Kind: KindObservation, ID: chat.row.ObservationID}, nil
	case KindProposal:
		return Target{Kind: KindProposal, ID: chat.row.ProposalID}, nil
	}
	return Target{}, invalidTarget("chat_id must be a dashboard's, observation's or proposal's shared chat; read any other chat with its messages")
}
