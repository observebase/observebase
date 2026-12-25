package datasourceaccess

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	licensed "github.com/observebase/observebase/ee/workspaces"
	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const (
	MaxGroups = 100

	licenseFor  = time.Minute
	readTimeout = 10 * time.Second

	actionChange = "datasource.user_groups_change"
)

var (
	ErrNotFound      = errors.New("datasource not found")
	ErrNotRestricted = errors.New("everyone can query this datasource; make it Admins only before you choose user groups")
	ErrUnknownGroup  = errors.New("one of the user groups does not exist")
	ErrTooMany       = fmt.Errorf("choose at most %d user groups", MaxGroups)
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

func Migrations() extension.MigrationSet {
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		panic("embedded datasource access migrations: " + err.Error())
	}
	return extension.MigrationSet{Prefix: "eeaccess_", Files: files}
}

type Service struct {
	db    *extension.DB
	admit func(context.Context) error

	mu       sync.Mutex
	asked    time.Time
	admitted bool
}

func New(database *extension.DB, admit func(context.Context) error) *Service {
	return &Service{db: database, admit: admit}
}

type Group struct {
	ID   uuid.UUID
	Name string
}

type datasource struct {
	ID       uuid.UUID
	Name     string
	Audience string
}

const (
	ownWorkspace     = `workspace_id = current_setting('observebase.workspace_id')::uuid`
	selectDatasource = `SELECT id, name, audience FROM datasources WHERE uid = $1 AND kind = 'query' AND ` + ownWorkspace
	selectGroups     = `SELECT t.id, t.name FROM eeaccess_datasource_groups g JOIN teams t ON t.workspace_id = g.workspace_id AND t.id = g.team_id
		WHERE g.datasource_id = $1 ORDER BY lower(t.name), t.id`
	selectGranted = `SELECT DISTINCT d.uid FROM team_members m
		JOIN eeaccess_datasource_groups g ON g.workspace_id = m.workspace_id AND g.team_id = m.team_id
		JOIN datasources d ON d.workspace_id = g.workspace_id AND d.id = g.datasource_id
		WHERE m.user_id = $1 AND d.audience = 'admins' AND d.kind = 'query' AND m.` + ownWorkspace
)

func (s *Service) Grants(ctx context.Context, userID uuid.UUID) (uids []string, err error) {
	err = s.db.ReadWithin(ctx, readTimeout, func(q workspaces.Rows) (err error) {
		uids, err = collect(ctx, q, pgx.RowTo[string], selectGranted, userID)
		return err
	})
	if err != nil || len(uids) == 0 {
		return nil, err
	}
	if on, err := s.licensed(ctx); err != nil || !on {
		return nil, err
	}
	return uids, nil
}

func (s *Service) licensed(ctx context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.asked) < licenseFor {
		return s.admitted, nil
	}
	err := s.admit(ctx)
	var refused *licensed.NotAdmittedError
	if err != nil && !errors.As(err, &refused) {
		return false, err
	}
	s.asked, s.admitted = time.Now(), err == nil
	return s.admitted, nil
}

func (s *Service) Groups(ctx context.Context, uid string) (groups []Group, err error) {
	err = s.db.ReadWithin(ctx, readTimeout, func(q workspaces.Rows) error {
		d, err := find(ctx, q, selectDatasource, uid)
		if err != nil {
			return err
		}
		groups, err = collect(ctx, q, pgx.RowToStructByPos[Group], selectGroups, d.ID)
		return err
	})
	return groups, err
}

func (s *Service) SetGroups(ctx context.Context, uid string, ids []uuid.UUID) (groups []Group, err error) {
	if len(ids) > MaxGroups {
		return nil, ErrTooMany
	}
	var refused *licensed.NotAdmittedError
	if err := s.admit(ctx); err != nil && !errors.As(err, &refused) {
		return nil, err
	}
	ids = append([]uuid.UUID{}, ids...)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	err = s.db.InSQL(ctx, func(tx extension.Tx) error {
		d, err := find(ctx, tx, selectDatasource+` FOR UPDATE`, uid)
		if err != nil {
			return err
		}
		if d.Audience != "admins" {
			return ErrNotRestricted
		}
		groups, err = collect(ctx, tx, pgx.RowToStructByPos[Group], `SELECT id, name FROM teams WHERE id = ANY($1) AND `+ownWorkspace+` ORDER BY lower(name), id FOR KEY SHARE`, ids)
		if err != nil {
			return err
		}
		if len(groups) != len(ids) {
			return ErrUnknownGroup
		}
		before, err := collect(ctx, tx, pgx.RowToStructByPos[Group], selectGroups, d.ID)
		if err != nil {
			return err
		}
		added, removed := without(groups, before), without(before, groups)
		if refused != nil && len(added) > 0 {
			return refused
		}
		if _, err := tx.Exec(ctx, `DELETE FROM eeaccess_datasource_groups WHERE datasource_id = $1 AND team_id <> ALL($2)`, d.ID, ids); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO eeaccess_datasource_groups (datasource_id, team_id) SELECT $1, unnest($2::uuid[]) ON CONFLICT DO NOTHING`, d.ID, ids); err != nil {
			return err
		}
		return extension.RecordChange(ctx, tx, extension.AuditChange{
			Action: actionChange, TargetKind: "datasource", TargetID: d.ID.String(), TargetName: d.Name,
			Data: map[string]any{"uid": uid, "name": d.Name, "added": recorded(added), "removed": recorded(removed)},
		})
	})
	return groups, err
}

func without(groups, other []Group) []Group {
	return slices.DeleteFunc(slices.Clone(groups), func(g Group) bool {
		return slices.ContainsFunc(other, func(o Group) bool { return o.ID == g.ID })
	})
}

func recorded(groups []Group) []map[string]string {
	out := make([]map[string]string, len(groups))
	for i, g := range groups {
		out[i] = map[string]string{"id": g.ID.String(), "name": g.Name}
	}
	return out
}

func find(ctx context.Context, q workspaces.Rows, sql, uid string) (datasource, error) {
	rows, err := q.Query(ctx, sql, uid)
	if err != nil {
		return datasource{}, err
	}
	d, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[datasource])
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

func collect[T any](ctx context.Context, q workspaces.Rows, row pgx.RowToFunc[T], sql string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, row)
}
