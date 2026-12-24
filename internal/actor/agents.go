package actor

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	AgentBuiltin        = "builtin"
	AgentCustom         = "custom"
	AgentMCP            = "mcp"
	AgentServiceAccount = "service_account"
	AgentA2A            = "a2a"
)

type Agent struct {
	Kind      string
	Name      string
	Deleted   bool
	ownerKind string
	owner     pgtype.UUID
	folder    pgtype.UUID
}

type Agents map[pgtype.UUID]Agent

func LoadAgents(ctx context.Context, q *dbsqlc.Queries, runIDs ...pgtype.UUID) (Agents, error) {
	found := Agents{}
	wanted := make([]pgtype.UUID, 0, len(runIDs))
	for _, id := range runIDs {
		if id.Valid {
			wanted = append(wanted, id)
		}
	}
	if len(wanted) == 0 {
		return found, nil
	}
	rows, err := q.RunAgents(ctx, wanted)
	if err != nil {
		return nil, fmt.Errorf("read the agents of runs: %w", err)
	}
	for _, r := range rows {
		found[r.RunID] = Agent{Kind: r.Kind, Name: r.Name, Deleted: r.Deleted, ownerKind: r.OwnerKind, owner: r.OwnerID, folder: r.FolderID}
	}
	return found, nil
}

func Resolve(ctx context.Context, q *dbsqlc.Queries, sight *Sight, actors ...*Actor) error {
	ids := make([]pgtype.UUID, 0, len(actors))
	for _, a := range actors {
		if id, ok := runOf(*a); ok {
			ids = append(ids, id)
		}
	}
	found, err := LoadAgents(ctx, q, ids...)
	if err != nil {
		return err
	}
	for _, a := range actors {
		id, ok := runOf(*a)
		if !ok {
			continue
		}
		a.Agent = found[id]
		if *a, err = sight.Of(ctx, *a); err != nil {
			return err
		}
	}
	return nil
}

func runOf(a Actor) (pgtype.UUID, bool) {
	var id pgtype.UUID
	if a.RunID == "" || id.Scan(a.RunID) != nil {
		return pgtype.UUID{}, false
	}
	return id, true
}

var privateNames = map[string]string{AgentCustom: "Custom agent", AgentA2A: "A2A agent"}

type Reader struct {
	Kind    string
	ID      pgtype.UUID
	Admin   bool
	Folders []pgtype.UUID
}

func (r Reader) sees(a Agent) bool {
	return r.Admin || a.owner.Valid && a.ownerKind == r.Kind && a.owner == r.ID || a.folder.Valid && slices.Contains(r.Folders, a.folder)
}

type Sight struct {
	load   func(context.Context) (Reader, error)
	reader Reader
	loaded bool
}

func NewSight(load func(context.Context) (Reader, error)) *Sight {
	return &Sight{load: load}
}

type unnamedKey struct{}

func WithoutPrivateNames(ctx context.Context) context.Context {
	return context.WithValue(ctx, unnamedKey{}, true)
}

func (s *Sight) Reader(ctx context.Context) (Reader, error) {
	if ctx.Value(unnamedKey{}) != nil {
		return Reader{}, nil
	}
	if !s.loaded {
		reader, err := s.load(ctx)
		if err != nil {
			return Reader{}, err
		}
		s.reader, s.loaded = reader, true
	}
	return s.reader, nil
}

func (s *Sight) Of(ctx context.Context, a Actor) (Actor, error) {
	if _, private := privateNames[a.Agent.Kind]; !private {
		return a, nil
	}
	reader, err := s.Reader(ctx)
	if err != nil {
		return a, err
	}
	return a.Redacted(reader), nil
}

func (a Actor) Redacted(r Reader) Actor {
	if generic, private := privateNames[a.Agent.Kind]; private && !r.sees(a.Agent) {
		a.Agent.Name = generic
	}
	return a
}
