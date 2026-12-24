package workspaces

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

var (
	ErrNotFound           = errors.New("workspace not found")
	errDeleting           = errors.New("the workspace is being deleted")
	errLastWorkspaceAdmin = errors.New("this is the workspace's last active Admin; make someone else an Admin first")
)

type Keys interface {
	Destroy(ctx context.Context) error
}

type Service struct {
	db     *db.DB
	auth   *auth.Service
	keys   Keys
	sets   Sets
	logger *slog.Logger
	setUp  func(ctx context.Context) error
	admit  Admit
}

func New(database *db.DB, authService *auth.Service, keys Keys, sets Sets, logger *slog.Logger) *Service {
	return &Service{db: database, auth: authService, keys: keys, sets: sets, logger: logger}
}

func (s *Service) Multi() bool { return s.auth.Multi() }

func (s *Service) SetUpWith(setUp func(ctx context.Context) error) { s.setUp = setUp }

func (s *Service) SetUp(ctx context.Context, id uuid.UUID) error {
	if s.setUp == nil {
		return nil
	}
	return s.setUp(In(ctx, id))
}

func (s *Service) DestroyKeys(ctx context.Context, id uuid.UUID) error {
	return s.keys.Destroy(In(ctx, id))
}

func In(ctx context.Context, id uuid.UUID) context.Context {
	return workspace.With(ctx, workspace.Workspace{ID: id})
}

func (s *Service) Record(ctx context.Context, by auth.Principal, action string, id uuid.UUID, slug string, data map[string]any) {
	e := audit.Event{Action: audit.Action(action), Target: audit.Target{Kind: "workspace", ID: id.String(), Name: slug}, Data: data}
	if by.Kind != "" {
		e.By = &audit.By{Actor: auth.AuditActor(by)}
	}
	if err := audit.RecordNow(In(ctx, id), e); err != nil {
		s.logger.WarnContext(ctx, "workspace change not audited", logattrs.Failure("workspace_audit_failed", err, slog.String("action", action), slog.String("workspace_id", id.String()))...)
	}
}

func (s *Service) SetMember(ctx context.Context, by auth.Principal, id, userID uuid.UUID, role auth.Role) error {
	ctx = In(ctx, id)
	user := pgtype.UUID{Bytes: userID, Valid: true}
	return s.changeMembers(ctx, func(q *dbsqlc.Queries, slug string) error {
		change, err := s.auth.SetMember(ctx, q, by, slug, user, role)
		if err != nil {
			return err
		}
		action := audit.Action("member.set_role")
		if change.Added {
			action = "member.add"
		}
		return recordMember(ctx, q, slug, action, user, change.Name, map[string]any{"role": string(change.To), "from_role": string(change.From)})
	})
}

func (s *Service) RemoveMember(ctx context.Context, by auth.Principal, id, userID uuid.UUID) error {
	ctx = In(ctx, id)
	user := pgtype.UUID{Bytes: userID, Valid: true}
	return s.changeMembers(ctx, func(q *dbsqlc.Queries, slug string) error {
		removed, err := s.auth.RemoveMember(ctx, q, by, user)
		if err != nil {
			return err
		}
		listed, err := folders.RemoveMember(ctx, q, user)
		if err != nil {
			return err
		}
		return recordMember(ctx, q, slug, "member.remove", user, removed.Name, map[string]any{"from_role": string(removed.Role), "teams": removed.Teams, "grants": removed.Grants, "folder_grants": listed})
	})
}

func (s *Service) changeMembers(ctx context.Context, fn func(q *dbsqlc.Queries, slug string) error) error {
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		own, err := q.LockOwnWorkspace(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if State(own.State) == StateDeleting {
			return errDeleting
		}
		return fn(q, own.Slug)
	})
	if errors.Is(err, auth.ErrLastAdmin) {
		return errLastWorkspaceAdmin
	}
	return err
}

func recordMember(ctx context.Context, q *dbsqlc.Queries, slug string, action audit.Action, userID pgtype.UUID, name string, data map[string]any) error {
	w, _ := workspace.From(ctx)
	data["user_id"], data["user_name"] = userID.String(), name
	return audit.Record(ctx, q, audit.Event{Action: action, Target: audit.Target{Kind: "workspace", ID: w.ID.String(), Name: slug}, Data: data})
}
