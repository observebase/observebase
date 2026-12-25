package approvals

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const (
	MaxRules      = 50
	maxUserGroups = 20
	readTimeout   = 10 * time.Second

	inOwnWorkspace = `workspace_id = $1`
	selectRules    = `SELECT revision, rules, updated_by_name, updated_at FROM eeapprovals_rules`
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

var (
	ErrChanged     = errors.New("the approval rules changed since they were read; read them again")
	ErrNoWorkspace = errors.New("approval rules belong to a workspace")
)

type InvalidError struct{ Message string }

func (e *InvalidError) Error() string { return e.Message }

type Rule struct {
	Source          *string     `json:"source"`
	OnlyDestructive bool        `json:"only_destructive"`
	Approvers       int         `json:"approvers"`
	UserGroupIDs    []uuid.UUID `json:"user_group_ids"`
	NotRequester    bool        `json:"not_requester"`
}

type Rules struct {
	Revision  int64
	Rules     []Rule
	UpdatedBy string
	UpdatedAt time.Time
}

type Service struct {
	db        *extension.DB
	mayChange func(context.Context) error
}

func New(database *extension.DB, mayChange func(context.Context) error) *Service {
	return &Service{db: database, mayChange: mayChange}
}

func Migrations() extension.MigrationSet {
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		panic("embedded approval rule migrations: " + err.Error())
	}
	return extension.MigrationSet{Prefix: "eeapprovals_", Files: files}
}

func (s *Service) Policy(ctx context.Context) (func(extension.ActionCall) []extension.ActionRule, error) {
	stored, err := s.Rules(ctx)
	if err != nil {
		return nil, err
	}
	return stored.of, nil
}

func (r Rules) of(call extension.ActionCall) []extension.ActionRule {
	var out []extension.ActionRule
	for _, rule := range r.Rules {
		if rule.covers(call) {
			out = append(out, extension.ActionRule{Approvers: rule.Approvers, UserGroups: rule.UserGroupIDs, NotRequester: rule.NotRequester})
		}
	}
	return out
}

func (r Rule) covers(call extension.ActionCall) bool {
	return (r.Source == nil || *r.Source == call.Source) && (call.Destructive || !r.OnlyDestructive)
}

func (s *Service) Rules(ctx context.Context) (out Rules, err error) {
	err = s.db.ReadWithin(ctx, readTimeout, func(q workspaces.Rows) error {
		rows, err := q.Query(ctx, selectRules)
		if err != nil {
			return err
		}
		out, err = only(rows)
		return err
	})
	if err != nil {
		return Rules{}, fmt.Errorf("read approval rules: %w", err)
	}
	return out, nil
}

func only(rows pgx.Rows) (Rules, error) {
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Rules, error) {
		var r Rules
		var raw []byte
		if err := row.Scan(&r.Revision, &raw, &r.UpdatedBy, &r.UpdatedAt); err != nil {
			return Rules{}, err
		}
		return r, json.Unmarshal(raw, &r.Rules)
	})
	if err != nil || len(found) == 0 {
		return Rules{}, err
	}
	return found[0], nil
}

func (s *Service) Replace(ctx context.Context, by extension.Principal, revision int64, rules []Rule) (Rules, error) {
	workspace, ok := workspaces.IDFrom(ctx)
	if !ok {
		return Rules{}, ErrNoWorkspace
	}
	if err := s.mayChange(ctx); err != nil {
		return Rules{}, err
	}
	if err := check(rules); err != nil {
		return Rules{}, err
	}
	raw, err := json.Marshal(rules)
	if err != nil {
		return Rules{}, fmt.Errorf("write approval rules: %w", err)
	}
	var after Rules
	err = s.db.InSQL(ctx, func(tx extension.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('eeapprovals_rules:' || $1::text, 0))`, workspace); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, selectRules+` WHERE `+inOwnWorkspace, workspace)
		if err != nil {
			return err
		}
		before, err := only(rows)
		if err != nil {
			return err
		}
		if before.Revision != revision {
			return ErrChanged
		}
		if err := checkNames(ctx, tx, workspace, before.Rules, rules); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `INSERT INTO eeapprovals_rules (workspace_id, revision, rules, updated_by_name) VALUES ($1, 1, $2, $3)
			ON CONFLICT (workspace_id) DO UPDATE SET revision = eeapprovals_rules.revision + 1, rules = EXCLUDED.rules, updated_by_name = EXCLUDED.updated_by_name, updated_at = clock_timestamp()
			RETURNING revision, rules, updated_by_name, updated_at`, workspace, raw, cmp.Or(by.Name, by.Email))
		if err != nil {
			return err
		}
		if after, err = only(rows); err != nil {
			return err
		}
		groups, err := named(ctx, tx, workspace, slices.Concat(before.Rules, after.Rules))
		if err != nil {
			return err
		}
		return extension.RecordChange(ctx, tx, extension.AuditChange{
			Action: "action_approval_rules.update", TargetKind: "action_approval_rules", Data: map[string]any{"rules": after.Rules, "from_rules": before.Rules, "user_groups": groups},
		})
	})
	return after, err
}

type namedGroup struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

func named(ctx context.Context, tx extension.Tx, workspace uuid.UUID, rules []Rule) ([]namedGroup, error) {
	ids := []uuid.UUID{}
	for _, r := range rules {
		ids = append(ids, r.UserGroupIDs...)
	}
	rows, err := tx.Query(ctx, `SELECT id, name FROM teams WHERE `+inOwnWorkspace+` AND id = ANY($2) ORDER BY name`, workspace, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[namedGroup])
}

func check(rules []Rule) error {
	if len(rules) > MaxRules {
		return &InvalidError{fmt.Sprintf("at most %d approval rules fit", MaxRules)}
	}
	for i, r := range rules {
		switch {
		case r.Approvers < 1 || r.Approvers > extension.MaxActionApprovers:
			return &InvalidError{fmt.Sprintf("rule %d: approvers must be from 1 to %d", i+1, extension.MaxActionApprovers)}
		case r.UserGroupIDs == nil:
			return &InvalidError{fmt.Sprintf("rule %d: user_group_ids is required; send [] for no user group", i+1)}
		case len(r.UserGroupIDs) > maxUserGroups:
			return &InvalidError{fmt.Sprintf("rule %d: at most %d user groups fit", i+1, maxUserGroups)}
		case r.Source != nil && *r.Source == "":
			return &InvalidError{fmt.Sprintf("rule %d: source must be the uid of an MCP source, or null for every source", i+1)}
		}
	}
	return nil
}

func checkNames(ctx context.Context, tx extension.Tx, workspace uuid.UUID, before, rules []Rule) error {
	for i, r := range rules {
		if r.Source != nil && !slices.ContainsFunc(before, func(b Rule) bool { return b.Source != nil && *b.Source == *r.Source }) {
			var found bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM datasources WHERE `+inOwnWorkspace+` AND kind = 'tools' AND uid = $2)`, workspace, *r.Source).Scan(&found); err != nil {
				return err
			}
			if !found {
				return &InvalidError{fmt.Sprintf("rule %d: no MCP source has the uid %q", i+1, *r.Source)}
			}
		}
		for _, id := range r.UserGroupIDs {
			if slices.ContainsFunc(before, func(b Rule) bool { return slices.Contains(b.UserGroupIDs, id) }) {
				continue
			}
			var found bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM teams WHERE `+inOwnWorkspace+` AND id = $2)`, workspace, id).Scan(&found); err != nil {
				return err
			}
			if !found {
				return &InvalidError{fmt.Sprintf("rule %d: no user group has the id %s", i+1, id)}
			}
		}
	}
	return nil
}
