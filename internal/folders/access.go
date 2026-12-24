package folders

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrNoAccess  = errors.New("no access")
	ErrForbidden = errors.New("forbidden")

	ErrProvisioned = errors.New("this dashboard is a starter the server keeps current with each release, so it cannot be changed; duplicate it to change a copy")

	ErrMoveIntoPersonal = errors.New("a dashboard cannot move into My Dashboards; duplicate it there instead")
)

type Folder struct {
	ID         pgtype.UUID
	Title      string
	General    bool
	Personal   bool
	Own        bool
	Restricted bool
	AdminsOnly bool
}

type folderLevel struct {
	Folder    Folder
	Abilities Abilities
}

type Levels struct {
	entries  []folderLevel
	personal pgtype.UUID
}

func (l Levels) find(id pgtype.UUID) (folderLevel, bool) {
	for _, e := range l.entries {
		if e.Folder.ID == id {
			return e, true
		}
	}
	return folderLevel{}, false
}

func (l Levels) Of(folderID pgtype.UUID) Abilities {
	e, _ := l.find(folderID)
	return e.Abilities
}

func (l Levels) OwnPersonal() pgtype.UUID {
	return l.personal
}

func (l Levels) General() Abilities {
	for _, e := range l.entries {
		if e.Folder.General {
			return e.Abilities
		}
	}
	return Abilities{}
}

func (l Levels) CanCreate() bool {
	for _, e := range l.entries {
		if e.Abilities.Create {
			return true
		}
	}
	return false
}

func (l Levels) Visible() []pgtype.UUID {
	ids := make([]pgtype.UUID, 0, len(l.entries))
	for _, e := range l.entries {
		ids = append(ids, e.Folder.ID)
	}
	return ids
}

func (l Levels) Allowing(n Need) []pgtype.UUID {
	ids := make([]pgtype.UUID, 0, len(l.entries))
	for _, e := range l.entries {
		if e.Abilities.Has(n) {
			ids = append(ids, e.Folder.ID)
		}
	}
	return ids
}

func (l Levels) Folders() []Folder {
	out := make([]Folder, 0, len(l.entries))
	for _, e := range l.entries {
		out = append(out, e.Folder)
	}
	return out
}

type DashboardAccess struct {
	DashboardID pgtype.UUID
	Folder      Folder
	Abilities   Abilities
	Provisioned bool
	FromFile    bool
	Applied     bool
}

func (a DashboardAccess) Shown() Abilities {
	shown := a.Abilities
	if a.Provisioned {
		shown.Edit = false
	}
	return shown
}

func (a DashboardAccess) Refuses(n Need) bool {
	return a.Provisioned && n == NeedContent
}

type Access struct {
	db      *db.DB
	logger  *slog.Logger
	changes ChangeLog
}

func NewAccess(database *db.DB) *Access {
	return &Access{db: database, logger: slog.Default(), changes: auditLog{}}
}

func principalUUID(p auth.Principal) (pgtype.UUID, error) {
	id, err := db.ParseUUID(p.ID)
	if err != nil {
		return pgtype.UUID{}, ErrForbidden
	}
	return id, nil
}

func factsParams(p auth.Principal) (dbsqlc.FolderFactsParams, error) {
	principalID, err := principalUUID(p)
	if err != nil {
		return dbsqlc.FolderFactsParams{}, err
	}
	params := dbsqlc.FolderFactsParams{Groups: p.Groups, Kind: string(p.Kind), PrincipalID: principalID, EveryPersonal: p.Superuser()}
	if params.Groups == nil {
		params.Groups = []string{}
	}
	if p.Kind == auth.KindUser {
		params.UserID = principalID
	}
	return params, nil
}

func levelOn(ctx context.Context, p auth.Principal, r dbsqlc.FolderFactsRow) (folderLevel, bool) {
	restricted := Restricted(r.AdminsOnly, r.Listed)
	facts := Facts{Restricted: restricted, AdminsOnly: r.AdminsOnly, Creator: r.Creator, Personal: r.Personal, Owner: r.Owner}
	for _, g := range r.Grants {
		if level, ok := ParseLevel(g); ok {
			facts.Grants = append(facts.Grants, level)
		}
	}
	level := LevelFor(p.Role, facts)
	if level < LevelView || r.AdminsOnly && withholdsAdminsOnly(ctx, p) || !inScope(ctx, r.ID) {
		return folderLevel{}, false
	}
	return folderLevel{
		Folder:    Folder{ID: r.ID, Title: r.Title, General: r.General, Personal: r.Personal, Own: r.Owner, Restricted: restricted, AdminsOnly: r.AdminsOnly},
		Abilities: AbilitiesFor(level),
	}, true
}

func (a *Access) Levels(ctx context.Context, p auth.Principal) (Levels, error) {
	params, err := factsParams(p)
	if err != nil {
		return Levels{}, err
	}
	rows, err := a.db.Queries().FolderFacts(ctx, params)
	if err != nil {
		return Levels{}, err
	}
	levels := Levels{entries: make([]folderLevel, 0, len(rows))}
	for _, r := range rows {
		e, ok := levelOn(ctx, p, r)
		if !ok {
			continue
		}
		if e.Folder.Own {
			levels.personal = e.Folder.ID
		}
		levels.entries = append(levels.entries, e)
	}
	return levels, nil
}

func (a *Access) Dashboard(ctx context.Context, p auth.Principal, id pgtype.UUID) (DashboardAccess, error) {
	return a.dashboard(ctx, p, id, false)
}

func (a *Access) TrashedDashboard(ctx context.Context, p auth.Principal, id pgtype.UUID) (DashboardAccess, error) {
	return a.dashboard(ctx, p, id, true)
}

func (a *Access) dashboard(ctx context.Context, p auth.Principal, id pgtype.UUID, trashed bool) (DashboardAccess, error) {
	params, refused := factsParams(p)
	r, err := a.db.Queries().DashboardFolderFacts(ctx, dbsqlc.DashboardFolderFactsParams{
		DashboardID: id, Trashed: trashed,
		UserID: params.UserID, Groups: params.Groups, Kind: params.Kind, PrincipalID: params.PrincipalID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return DashboardAccess{}, ErrNotFound
	}
	if err != nil {
		return DashboardAccess{}, err
	}
	if refused != nil {
		return DashboardAccess{}, refused
	}
	e, ok := levelOn(ctx, p, dbsqlc.FolderFactsRow{
		ID: r.FolderID, Title: r.Title, General: r.General, Personal: r.Personal, AdminsOnly: r.AdminsOnly,
		Owner: r.Owner, Listed: r.Listed, Grants: r.Grants, Creator: r.Creator,
	})
	if !ok {
		return DashboardAccess{}, ErrNoAccess
	}
	return DashboardAccess{DashboardID: id, Folder: e.Folder, Abilities: e.Abilities, Provisioned: r.Provisioned, FromFile: r.FromFile, Applied: r.Applied}, nil
}

func (a *Access) Folder(ctx context.Context, p auth.Principal, id pgtype.UUID) (Folder, Abilities, error) {
	levels, err := a.Levels(ctx, p)
	if err != nil {
		return Folder{}, Abilities{}, err
	}
	e, ok := levels.find(id)
	if !ok {
		return Folder{}, Abilities{}, ErrNotFound
	}
	return e.Folder, e.Abilities, nil
}

func (a *Access) AuditFolder(ctx context.Context) (pgtype.UUID, error) {
	return AuditFolderIn(ctx, a.db.Queries())
}

func AuditFolderIn(ctx context.Context, q *dbsqlc.Queries) (pgtype.UUID, error) {
	if recorded, imported, err := StarterImported(ctx, q); err != nil || imported {
		return recorded.Folder, err
	}
	provisioner, err := db.ParseUUID(ProvisioningPrincipalID)
	if err != nil {
		return pgtype.UUID{}, err
	}
	id, err := q.AuditFolderID(ctx, provisioner)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, nil
	}
	return id, err
}
