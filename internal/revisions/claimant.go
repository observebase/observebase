package revisions

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

var ErrInvalidClaimant = errors.New("claimant has no valid assignee id")

type AssigneeKind string

const (
	AssignBuiltin        AssigneeKind = "builtin"
	AssignMCP            AssigneeKind = "mcp"
	AssignServiceAccount AssigneeKind = "service_account"
	AssignA2A            AssigneeKind = "a2a"
)

const MaxA2AInFlight = 10

type Claimant struct {
	Kind AssigneeKind
	ID   string
	User string
}

func (c Claimant) Key() string {
	if c.Kind == AssignBuiltin && c.ID == "" {
		return string(AssignBuiltin)
	}
	return string(c.Kind) + ":" + c.ID
}

func actsFor(c Claimant, requester auth.Principal) bool {
	if c.Kind == AssignMCP {
		return requester.Kind == auth.KindUser && requester.ID == c.User
	}
	return true
}

func (c Claimant) assignedID() (pgtype.UUID, error) {
	if c.Kind == AssignBuiltin {
		return pgtype.UUID{}, nil
	}
	id, err := db.ParseUUID(c.ID)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("%w: %s", ErrInvalidClaimant, c.Kind)
	}
	return id, nil
}

type Assignee struct {
	Kind AssigneeKind
	ID   pgtype.UUID
}

func (a Assignee) builtin() bool {
	return a.Kind == "" || a.Kind == AssignBuiltin
}

func assigneeOf(row Run) Assignee {
	return Assignee{Kind: AssigneeKind(row.AssignedKind), ID: row.AssignedID}
}

func (s *Service) checkAssignee(ctx context.Context, q *dbsqlc.Queries, a Assignee, by auth.Principal) error {
	var err error
	switch a.Kind {
	case AssignMCP:
		userID, parseErr := db.ParseUUID(by.ID)
		if by.Kind != auth.KindUser || parseErr != nil {
			return ErrAssigneeUnavailable
		}
		_, err = q.MentionableGrant(ctx, dbsqlc.MentionableGrantParams{ID: a.ID, UserID: userID})
	case AssignServiceAccount:
		_, err = q.MentionableServiceAccount(ctx, a.ID)
	case AssignA2A:
		if _, err = q.AgentOfAssignee(ctx, dbsqlc.AgentOfAssigneeParams{Kind: string(AssignA2A), ID: a.ID}); err == nil {
			return s.mayRunA2A(ctx, by, a.ID)
		}
	default:
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAssigneeUnavailable
	}
	if err != nil {
		return fmt.Errorf("read the agent the run was assigned to: %w", err)
	}
	return nil
}

type A2ARunners interface {
	MayRunA2A(ctx context.Context, by auth.Principal, agentID pgtype.UUID) (bool, error)
}

func (s *Service) A2ARunnersWith(r A2ARunners) {
	s.a2aRunners = r
}

func (s *Service) mayRunA2A(ctx context.Context, by auth.Principal, agentID pgtype.UUID) error {
	if s.a2aRunners == nil {
		return ErrAssigneeUnavailable
	}
	may, err := s.a2aRunners.MayRunA2A(ctx, by, agentID)
	if err != nil {
		return fmt.Errorf("check who may run the A2A agent: %w", err)
	}
	if !may {
		return ErrAssigneeUnavailable
	}
	return nil
}
