package scim

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const (
	readTimeout = 30 * time.Second
	maxPage     = 200

	selectUsers = `SELECT user_id, user_name, external_id, attributes, created_at, updated_at FROM eescim_users WHERE issuer = $1`

	uniqueViolation = "23505"
)

var errNameTaken = errors.New("another user has this userName")

//go:embed migrations/*.sql
var migrationFiles embed.FS

func Migrations() extension.MigrationSet {
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		panic("embedded SCIM migrations: " + err.Error())
	}
	return extension.MigrationSet{Prefix: "eescim_", Files: files}
}

type record struct {
	ID        uuid.UUID
	User      User
	CreatedAt time.Time
	UpdatedAt time.Time
}

type store struct {
	db     *extension.DB
	issuer string
}

func scanRecord(row pgx.CollectableRow) (record, error) {
	var r record
	var attributes []byte
	var name, externalID string
	if err := row.Scan(&r.ID, &name, &externalID, &attributes, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return record{}, err
	}
	err := json.Unmarshal(attributes, &r.User)
	r.User.UserName, r.User.ExternalID = name, externalID
	return r, err
}

func (s store) find(ctx context.Context, where string, args ...any) (found []record, err error) {
	err = s.db.ReadAcrossWithin(ctx, readTimeout, func(q workspaces.Rows) error {
		rows, err := q.Query(ctx, selectUsers+where, append([]any{s.issuer}, args...)...)
		if err != nil {
			return err
		}
		found, err = pgx.CollectRows(rows, scanRecord)
		return err
	})
	return found, err
}

func (s store) byID(ctx context.Context, id uuid.UUID) ([]record, error) {
	return s.find(ctx, ` AND user_id = $2`, id)
}

func (s store) byName(ctx context.Context, name string) ([]record, error) {
	return s.find(ctx, ` AND lower(user_name) = lower($2)`, name)
}

func (s store) byExternalID(ctx context.Context, id string) ([]record, error) {
	return s.find(ctx, ` AND external_id = $2 ORDER BY user_id LIMIT $3`, id, maxPage)
}

func (s store) page(ctx context.Context, limit, offset int) (found []record, total int, err error) {
	if found, err = s.find(ctx, ` ORDER BY created_at, user_id LIMIT $2 OFFSET $3`, limit, offset); err != nil {
		return nil, 0, err
	}
	err = s.db.ReadAcrossWithin(ctx, readTimeout, func(q workspaces.Rows) error {
		rows, err := q.Query(ctx, `SELECT count(*)::integer FROM eescim_users WHERE issuer = $1`, s.issuer)
		if err != nil {
			return err
		}
		total, err = pgx.CollectExactlyOneRow(rows, pgx.RowTo[int])
		return err
	})
	return found, total, err
}

func (s store) save(ctx context.Context, id uuid.UUID, u User) error {
	attributes, err := json.Marshal(u)
	if err != nil {
		return err
	}
	err = s.db.InOwnerSQL(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO eescim_users (user_id, issuer, user_name, external_id, attributes) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (user_id) DO UPDATE SET issuer = EXCLUDED.issuer, user_name = EXCLUDED.user_name, external_id = EXCLUDED.external_id, attributes = EXCLUDED.attributes, updated_at = now()`,
			id, s.issuer, u.UserName, u.ExternalID, attributes)
		return err
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return errNameTaken
	}
	return err
}

func (s store) forget(ctx context.Context, id uuid.UUID) error {
	return s.db.InOwnerSQL(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM eescim_users WHERE user_id = $1 AND issuer = $2`, id, s.issuer)
		return err
	})
}

type groupRecord struct {
	ID         uuid.UUID
	ExternalID string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func (s store) groups(ctx context.Context) (found []groupRecord, err error) {
	err = s.db.ReadAcrossWithin(ctx, readTimeout, func(q workspaces.Rows) error {
		rows, err := q.Query(ctx, `SELECT group_id, external_id, created_at, updated_at FROM eescim_groups WHERE issuer = $1 ORDER BY created_at, group_id`, s.issuer)
		if err != nil {
			return err
		}
		found, err = pgx.CollectRows(rows, pgx.RowToStructByPos[groupRecord])
		return err
	})
	return found, err
}

func (s store) saveGroup(ctx context.Context, id uuid.UUID, externalID string) error {
	return s.db.InOwnerSQL(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO eescim_groups (group_id, issuer, external_id) VALUES ($1, $2, $3)
			ON CONFLICT (group_id) DO UPDATE SET external_id = EXCLUDED.external_id, updated_at = now() WHERE eescim_groups.issuer = EXCLUDED.issuer`, id, s.issuer, externalID)
		return err
	})
}
