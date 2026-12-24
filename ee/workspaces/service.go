package workspaces

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/httpapi"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const (
	PollInterval = 15 * time.Second
	settle       = 2 * PollInterval
	purgeBatch   = 1000
	readTimeout  = 10 * time.Second
	uniqueSlug   = "workspaces_slug_key"
	announce     = `SELECT pg_notify('` + changedChannel + `', '')`
)

var (
	ErrInvalidSlug    = errors.New("a slug is 1 to 63 lowercase letters, digits and single hyphens")
	ErrSlugTaken      = errors.New("another workspace has this slug")
	ErrFirstWorkspace = errors.New("the first workspace cannot be suspended or deleted")
	ErrInvalidState   = errors.New("a workspace's state can be set to active or suspended")
)

type Core interface {
	SetUp(ctx context.Context, id uuid.UUID) error
	DestroyKeys(ctx context.Context, id uuid.UUID) error
	Record(ctx context.Context, by extension.Principal, action string, id uuid.UUID, slug string, data map[string]any)
}

type Admission func(ctx context.Context, tx pgx.Tx) error

type NotAdmittedError struct {
	Code    string
	Message string
}

func (e *NotAdmittedError) Error() string { return e.Message }

type Service struct {
	db     *extension.DB
	core   Core
	admit  Admission
	logger *slog.Logger
}

func New(database *extension.DB, core Core, admit Admission, logger *slog.Logger) *Service {
	return &Service{db: database, core: core, admit: admit, logger: logger}
}

func (s *Service) Create(ctx context.Context, by extension.Principal, slug, name string) (uuid.UUID, error) {
	if !workspaces.ValidSlug(slug) {
		return uuid.Nil, ErrInvalidSlug
	}
	name, err := validName(name)
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	err = s.db.InOwnerSQL(ctx, func(tx pgx.Tx) error {
		if err := s.admit(ctx, tx); err != nil {
			return err
		}
		for _, step := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, $3)`, []any{id, slug, name}},
			{`INSERT INTO folders (workspace_id, title, general) VALUES ($1, 'General', true)`, []any{id}},
			{`INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, builtin, kind) VALUES ($1, 'Observer', 'user', 1, true, 'builtin')`, []any{id}},
			{`INSERT INTO workspace_settings (workspace_id, key, value, source)
				SELECT $1, key, value, source FROM workspace_settings WHERE workspace_id = $2 AND NOT (key = ANY($3::text[]))`, []any{id, workspaces.First, workspaces.ReservedSettingKeys()}},
			{announce, nil},
		} {
			if _, err := tx.Exec(ctx, step.sql, step.args...); err != nil {
				return err
			}
		}
		return nil
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == uniqueSlug {
		return uuid.Nil, ErrSlugTaken
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("create a workspace: %w", err)
	}
	s.core.Record(ctx, by, workspaces.EventCreated, id, slug, map[string]any{"slug": slug, "name": name})
	if err := s.core.SetUp(ctx, id); err != nil {
		s.logger.WarnContext(ctx, "could not set up the new workspace's starter content; the next start tries again", httpapi.Failure("workspace_setup_failed", err, slog.String("workspace_id", id.String()))...)
	}
	return id, nil
}

type Change struct {
	Name  *string
	State *workspaces.State
}

type recorded struct {
	action string
	data   map[string]any
}

type locked struct {
	ID    uuid.UUID
	Slug  string
	Name  string
	State workspaces.State
}

func (s *Service) Delete(ctx context.Context, by extension.Principal, id uuid.UUID) error {
	deleting := workspaces.Deleting
	return s.update(ctx, by, id, Change{State: &deleting}, true)
}

func (s *Service) Update(ctx context.Context, by extension.Principal, id uuid.UUID, ch Change) error {
	return s.update(ctx, by, id, ch, false)
}

func (s *Service) update(ctx context.Context, by extension.Principal, id uuid.UUID, ch Change, moveOrRefuse bool) error {
	ch, err := ch.checked(id)
	if err != nil {
		return err
	}
	var row locked
	var events []recorded
	err = s.db.InOwnerSQL(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, slug, name, state FROM workspaces WHERE id = $1 FOR UPDATE`, id)
		if err != nil {
			return err
		}
		if row, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[locked]); err != nil {
			return missing(err)
		}
		if events, err = ch.apply(ctx, tx, row, moveOrRefuse); err != nil || len(events) == 0 {
			return err
		}
		_, err = tx.Exec(ctx, announce)
		return err
	})
	if err != nil {
		return err
	}
	for _, e := range events {
		s.core.Record(ctx, by, e.action, id, row.Slug, e.data)
	}
	return nil
}

func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return workspaces.ErrNotFound
	}
	return err
}

func (ch Change) checked(id uuid.UUID) (Change, error) {
	if id == workspaces.First && ch.State != nil && *ch.State != workspaces.Active {
		return ch, ErrFirstWorkspace
	}
	if ch.Name == nil {
		return ch, nil
	}
	name, err := validName(*ch.Name)
	ch.Name = &name
	return ch, err
}

func (ch Change) apply(ctx context.Context, tx pgx.Tx, row locked, moveOrRefuse bool) ([]recorded, error) {
	var events []recorded
	if ch.Name != nil && *ch.Name != row.Name {
		if err := workspaces.Allow(row.State, workspaces.Rename); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE workspaces SET name = $1, updated_at = now() WHERE id = $2`, *ch.Name, row.ID); err != nil {
			return nil, err
		}
		events = append(events, recorded{workspaces.EventUpdated, map[string]any{"slug": row.Slug, "name": *ch.Name}})
	}
	if ch.State == nil || *ch.State == row.State && !moveOrRefuse {
		return events, nil
	}
	a, ok := stateActions[*ch.State]
	if !ok {
		return nil, ErrInvalidState
	}
	if err := workspaces.Allow(row.State, a); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE workspaces SET state = $1, state_changed_at = now(), updated_at = now() WHERE id = $2`, *ch.State, row.ID); err != nil {
		return nil, err
	}
	return append(events, recorded{workspaces.EventFor(a, *ch.State), map[string]any{"slug": row.Slug}}), nil
}

var stateActions = map[workspaces.State]workspaces.Action{workspaces.Active: workspaces.Resume, workspaces.Suspended: workspaces.Suspend, workspaces.Deleting: workspaces.Delete}

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > workspaces.MaxNameRunes || strings.ContainsAny(name, "\r\n\x00") {
		return "", workspaces.ErrInvalidName
	}
	return name, nil
}

type Workspace struct {
	ID             uuid.UUID
	Slug           string
	Name           string
	State          workspaces.State
	CreatedAt      time.Time
	StateChangedAt time.Time
	MemberCount    int
}

const selectWorkspaces = `SELECT w.id, w.slug, w.name, w.state, w.created_at, w.state_changed_at,
	(SELECT count(*) FROM workspace_members m WHERE m.workspace_id = w.id AND m.state = 'active')
	FROM workspaces w `

func (s *Service) Page(ctx context.Context, limit, offset int) (list []Workspace, total int, err error) {
	err = s.db.ReadAcrossWithin(ctx, readTimeout, func(q workspaces.Rows) (err error) {
		if list, err = collect[Workspace](ctx, q, selectWorkspaces+`ORDER BY w.created_at, w.id LIMIT $1 OFFSET $2`, limit, offset); err != nil {
			return err
		}
		total, err = count(ctx, q, `SELECT count(*) FROM workspaces`)
		return err
	})
	return list, total, err
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (w Workspace, err error) {
	err = s.db.ReadAcrossWithin(ctx, readTimeout, func(q workspaces.Rows) (err error) {
		w, err = one[Workspace](ctx, q, selectWorkspaces+`WHERE w.id = $1`, id)
		return missing(err)
	})
	return w, err
}

func collect[T any](ctx context.Context, q workspaces.Rows, sql string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[T])
}

func one[T any](ctx context.Context, q workspaces.Rows, sql string, args ...any) (T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		var none T
		return none, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[T])
}

func count(ctx context.Context, q workspaces.Rows, sql string) (int, error) {
	rows, err := q.Query(ctx, sql)
	if err != nil {
		return 0, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowTo[int])
}
