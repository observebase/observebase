package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/placement"
	"github.com/observebase/observebase/internal/queryproxy"
)

type Datasources interface {
	Visible(ctx context.Context) []datasource.Instance
}

type Runner interface {
	Services(ctx context.Context, req queryproxy.ServicesRequest) (queryproxy.Services, error)
	AcquireUpstreamBounded(ctx context.Context, datasourceUID string) (release func(), err error)
}

type Directory struct {
	db      *db.DB
	sources Datasources
	runner  Runner
	logger  *slog.Logger
}

func New(database *db.DB, sources Datasources, runner Runner, logger *slog.Logger) *Directory {
	return &Directory{db: database, sources: sources, runner: runner, logger: logger}
}

func (d *Directory) readable(ctx context.Context) []string {
	uids := []string{}
	for _, in := range d.sources.Visible(ctx) {
		uids = append(uids, in.UID)
	}
	return uids
}

func (d *Directory) noteReads(ctx context.Context, uids []string) {
	for _, in := range d.sources.Visible(ctx) {
		if slices.Contains(uids, in.UID) {
			datasource.NoteRead(ctx, in.Audience)
		}
	}
}

func (d *Directory) List(ctx context.Context, filter ListFilter, page httpapi.OffsetPage) ([]Service, int, error) {
	params := dbsqlc.ListServicesParams{Datasources: d.readable(ctx), Search: filter.Search, RowLimit: httpapi.Int32(page.Limit), RowOffset: httpapi.Int32(page.Start)}
	params.OwnerUserID, params.OwnerGroupID = filter.Owner.Columns()
	total, err := d.db.Queries().CountServices(ctx, dbsqlc.CountServicesParams{Datasources: params.Datasources, Search: params.Search, OwnerUserID: params.OwnerUserID, OwnerGroupID: params.OwnerGroupID})
	if err != nil {
		return nil, 0, fmt.Errorf("count services: %w", err)
	}
	found, err := d.read(ctx, params)
	return found, int(total), err
}

func (d *Directory) Get(ctx context.Context, id pgtype.UUID) (Service, Map, error) {
	return d.one(ctx, dbsqlc.ListServicesParams{Ids: []pgtype.UUID{id}})
}

func (d *Directory) Named(ctx context.Context, name string) (Service, Map, error) {
	return d.one(ctx, dbsqlc.ListServicesParams{Name: pgtype.Text{String: name, Valid: true}})
}

func (d *Directory) one(ctx context.Context, params dbsqlc.ListServicesParams) (Service, Map, error) {
	params.Datasources, params.RowLimit = d.readable(ctx), 1
	found, err := d.read(ctx, params)
	if err != nil {
		return Service{}, Map{}, err
	}
	if len(found) == 0 {
		return Service{}, Map{}, ErrNotFound
	}
	id, err := db.ParseUUID(found[0].ID)
	if err != nil {
		return Service{}, Map{}, err
	}
	around, err := d.dependencies(ctx, params.Datasources, id)
	return found[0], around, err
}

func (d *Directory) Map(ctx context.Context) (Map, error) {
	return d.dependencies(ctx, d.readable(ctx), pgtype.UUID{})
}

func (d *Directory) dependencies(ctx context.Context, readable []string, around pgtype.UUID) (Map, error) {
	rows, err := d.db.Queries().ListServiceDependencies(ctx, dbsqlc.ListServiceDependenciesParams{Datasources: readable, ServiceID: around, RowLimit: MaxMapEdges + 1})
	if err != nil {
		return Map{}, fmt.Errorf("list service dependencies: %w", err)
	}
	out := Map{Services: []Service{}, Truncated: len(rows) > MaxMapEdges}
	rows = rows[:min(len(rows), MaxMapEdges)]
	out.Dependencies = make([]Dependency, len(rows))
	ends := map[pgtype.UUID]bool{}
	ids := []pgtype.UUID{}
	from := []string{}
	for i, row := range rows {
		from = append(from, row.Datasources...)
		out.Dependencies[i] = Dependency{
			CallerID: row.CallerID.String(), CalleeID: row.CalleeID.String(), Datasources: row.Datasources,
			FirstSeenAt: row.FirstSeenAt.Time.UTC(), LastSeenAt: row.LastSeenAt.Time.UTC(),
		}
		for _, id := range []pgtype.UUID{row.CallerID, row.CalleeID} {
			if !ends[id] {
				ends[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	d.noteReads(ctx, from)
	out.Services, err = d.read(ctx, dbsqlc.ListServicesParams{Datasources: readable, Ids: ids, RowLimit: httpapi.Int32(len(ids))})
	return out, err
}

func (d *Directory) read(ctx context.Context, params dbsqlc.ListServicesParams) ([]Service, error) {
	rows, err := d.db.Queries().ListServices(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list services: %w", err)
	}
	found := make([]Service, len(rows))
	ids := make([]pgtype.UUID, len(rows))
	at := make(map[pgtype.UUID]int, len(rows))
	for i, row := range rows {
		ids[i], at[row.ID] = row.ID, i
		found[i] = Service{ID: row.ID.String(), Name: row.Name, Sources: []Source{}}
		if err := json.Unmarshal(row.Links, &found[i].Links); err != nil {
			return nil, fmt.Errorf("decode the links of service %s: %w", row.ID, err)
		}
		found[i].Owner = OwnerOf(row.OwnerUserID, row.OwnerUserName, row.OwnerTeamID, row.OwnerTeamName)
	}
	sources, err := d.db.Queries().ListServiceSources(ctx, dbsqlc.ListServiceSourcesParams{ServiceIds: ids, Datasources: params.Datasources})
	if err != nil {
		return nil, fmt.Errorf("list service sources: %w", err)
	}
	from := make([]string, len(sources))
	for i, row := range sources {
		from[i] = row.DatasourceUid
		s := &found[at[row.ServiceID]]
		s.Sources = append(s.Sources, Source{DatasourceUID: row.DatasourceUid, Signal: row.Signal, FirstSeenAt: row.FirstSeenAt.Time.UTC(), LastSeenAt: row.LastSeenAt.Time.UTC()})
	}
	d.noteReads(ctx, from)
	return found, nil
}

func OwnerOf(userID pgtype.UUID, userName string, groupID pgtype.UUID, groupName string) *Owner {
	switch {
	case userID.Valid:
		return &Owner{Kind: OwnerUser, ID: userID.String(), Name: userName}
	case groupID.Valid:
		return &Owner{Kind: OwnerUserGroup, ID: groupID.String(), Name: groupName}
	}
	return nil
}

func (o *OwnerRef) Columns() (userID, groupID pgtype.UUID) {
	switch {
	case o == nil:
	case o.Kind == OwnerUser:
		userID = o.ID
	default:
		groupID = o.ID
	}
	return userID, groupID
}

func mayEdit(by auth.Principal) error {
	if by.Role.AtLeast(auth.RoleEditor) {
		return nil
	}
	return forbidden.Need(ErrRoleTooLow, forbidden.NeedsRole(string(auth.RoleEditor)))
}

func (d *Directory) Create(ctx context.Context, by auth.Principal, name string, change Change) (pgtype.UUID, error) {
	if err := mayEdit(by); err != nil {
		return pgtype.UUID{}, err
	}
	name, err := cleanName(name)
	if err != nil {
		return pgtype.UUID{}, err
	}
	links := []Link{}
	if change.Links != nil {
		if links, err = cleanLinks(*change.Links); err != nil {
			return pgtype.UUID{}, err
		}
	}
	params := dbsqlc.DeclareServiceParams{Name: name, Datasources: d.readable(ctx)}
	params.OwnerUserID, params.OwnerTeamID = change.Owner.Columns()
	if params.Links, err = json.Marshal(links); err != nil {
		return pgtype.UUID{}, err
	}
	var id pgtype.UUID
	err = d.write(ctx, by, change.Owner, func(q *dbsqlc.Queries, who actor.Actor) error {
		declared, err := q.CountDeclaredServices(ctx)
		if err != nil {
			return err
		}
		if declared >= maxStored {
			return ErrFull
		}
		if id, err = q.DeclareService(ctx, params); errors.Is(err, pgx.ErrNoRows) {
			return ErrExists
		}
		if err != nil {
			return err
		}
		return record(ctx, q, activity.TypeServiceCreated, id, who, eventData{Title: name})
	})
	return id, err
}

func (d *Directory) Update(ctx context.Context, by auth.Principal, id pgtype.UUID, change Change) error {
	if !change.SetOwner && change.Links == nil {
		return ErrEmptyChange
	}
	if _, _, err := d.Get(ctx, id); err != nil {
		return err
	}
	if err := mayEdit(by); err != nil {
		return err
	}
	if change.Links != nil {
		links, err := cleanLinks(*change.Links)
		if err != nil {
			return err
		}
		change.Links = &links
	}
	return d.write(ctx, by, change.Owner, func(q *dbsqlc.Queries, who actor.Actor) error {
		row, err := q.LockService(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		next, changed, err := changeOf(row, change)
		if err != nil || len(changed) == 0 {
			return err
		}
		if err := q.ChangeService(ctx, next); err != nil {
			return err
		}
		return record(ctx, q, activity.TypeServiceUpdated, id, who, eventData{Title: row.Name, Changed: changed})
	})
}

func changeOf(row dbsqlc.Service, change Change) (next dbsqlc.ChangeServiceParams, changed []string, err error) {
	next = dbsqlc.ChangeServiceParams{ID: row.ID, OwnerUserID: row.OwnerUserID, OwnerTeamID: row.OwnerTeamID, Links: row.Links}
	if change.SetOwner {
		next.OwnerUserID, next.OwnerTeamID = change.Owner.Columns()
		if next.OwnerUserID != row.OwnerUserID || next.OwnerTeamID != row.OwnerTeamID {
			changed = append(changed, "owner")
		}
	}
	if change.Links == nil {
		return next, changed, nil
	}
	var before []Link
	if err := json.Unmarshal(row.Links, &before); err != nil {
		return next, nil, err
	}
	if !slices.Equal(*change.Links, before) {
		changed = append(changed, "links")
		next.Links, err = json.Marshal(*change.Links)
	}
	return next, changed, err
}

func (d *Directory) Save(ctx context.Context, by auth.Principal, name string, change Change) (created pgtype.UUID, err error) {
	name, err = cleanName(name)
	if err != nil {
		return pgtype.UUID{}, err
	}
	found, _, err := d.Named(ctx, name)
	if errors.Is(err, ErrNotFound) {
		return d.Create(ctx, by, name, change)
	}
	if err != nil {
		return pgtype.UUID{}, err
	}
	id, err := db.ParseUUID(found.ID)
	if err != nil {
		return pgtype.UUID{}, err
	}
	return pgtype.UUID{}, d.Update(ctx, by, id, change)
}

func (d *Directory) OwnerNamed(ctx context.Context, by auth.Principal, kind OwnerKind, name string) (*OwnerRef, error) {
	name = strings.TrimSpace(name)
	choices, err := d.Owners(ctx, by, name)
	if err != nil {
		return nil, err
	}
	for _, choice := range choices {
		known := choice.Name
		if kind == OwnerUser {
			known = choice.Email
		}
		if choice.Kind == kind && strings.EqualFold(known, name) {
			return parseOwner(string(kind), choice.ID)
		}
	}
	return nil, errOwnerMissing
}

func (d *Directory) Delete(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	if _, _, err := d.Get(ctx, id); err != nil {
		return err
	}
	if err := mayEdit(by); err != nil {
		return err
	}
	return d.write(ctx, by, nil, func(q *dbsqlc.Queries, who actor.Actor) error {
		row, err := q.DeleteService(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		data := eventData{Title: row.Name}
		if !row.Declared {
			return activity.AuditAlone(ctx, q, activity.Entry{Type: activity.TypeServiceDeleted, TargetID: id, Actor: who, Data: data})
		}
		return record(ctx, q, activity.TypeServiceDeleted, id, who, data)
	})
}

func (d *Directory) write(ctx context.Context, by auth.Principal, owner *OwnerRef, change func(q *dbsqlc.Queries, who actor.Actor) error) error {
	who := actor.In(ctx, by, "")
	err := d.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := placement.RunWrite(ctx, q, who, pgtype.UUID{}); err != nil {
			return err
		}
		if err := owner.Check(ctx, q); err != nil {
			return err
		}
		return change(q, who)
	})
	return OwnerFailure(err)
}

func (o *OwnerRef) Check(ctx context.Context, q *dbsqlc.Queries) error {
	if o == nil || o.Kind != OwnerUser {
		return nil
	}
	member, err := q.IsActiveMember(ctx, o.ID)
	if err == nil && !member {
		return errOwnerMissing
	}
	return err
}

func OwnerFailure(err error) error {
	if db.IsForeignKeyViolation(err) {
		return errOwnerMissing
	}
	return err
}

type eventData struct {
	Title   string   `json:"title"`
	Changed []string `json:"changed,omitempty"`
}

func record(ctx context.Context, q *dbsqlc.Queries, typ string, id pgtype.UUID, who actor.Actor, data eventData) error {
	_, err := activity.Append(ctx, q, activity.Entry{Type: typ, TargetID: id, Owner: activity.General(), Actor: who, Data: data}, nil)
	return err
}

type OwnerChoice struct {
	Owner
	Email string `json:"email,omitempty"`
}

func (d *Directory) Owners(ctx context.Context, by auth.Principal, search string) ([]OwnerChoice, error) {
	if err := mayEdit(by); err != nil {
		return nil, err
	}
	groups, err := d.db.Queries().ListServiceOwnerGroups(ctx, dbsqlc.ListServiceOwnerGroupsParams{Search: search, RowLimit: maxOwnerChoices})
	if err != nil {
		return nil, fmt.Errorf("list user groups: %w", err)
	}
	users, err := d.db.Queries().ListServiceOwnerUsers(ctx, dbsqlc.ListServiceOwnerUsersParams{Search: search, RowLimit: maxOwnerChoices})
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	choices := make([]OwnerChoice, 0, len(groups)+len(users))
	for _, g := range groups {
		choices = append(choices, OwnerChoice{Owner: Owner{Kind: OwnerUserGroup, ID: g.ID.String(), Name: g.Name}})
	}
	for _, u := range users {
		choices = append(choices, OwnerChoice{Owner: Owner{Kind: OwnerUser, ID: u.ID.String(), Name: u.Name}, Email: u.Email})
	}
	return choices, nil
}
