package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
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

func (d *Directory) List(ctx context.Context, filter ListFilter, page httpapi.OffsetPage) ([]Service, int, error) {
	params := dbsqlc.ListServicesParams{Datasources: d.readable(ctx), Search: filter.Search, RowLimit: httpapi.Int32(page.Limit), RowOffset: httpapi.Int32(page.Start)}
	params.OwnerUserID, params.OwnerGroupID = ownerColumns(filter.Owner)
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
	for i, row := range rows {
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
		found[i] = Service{ID: row.ID.String(), Name: row.Name, Sources: []Source{}, CreatedAt: row.CreatedAt.Time.UTC(), UpdatedAt: row.UpdatedAt.Time.UTC()}
		if err := json.Unmarshal(row.Links, &found[i].Links); err != nil {
			return nil, fmt.Errorf("decode the links of service %s: %w", row.ID, err)
		}
		switch {
		case row.OwnerUserID.Valid:
			found[i].Owner = &Owner{Kind: OwnerUser, ID: row.OwnerUserID.String(), Name: row.OwnerUserName}
		case row.OwnerTeamID.Valid:
			found[i].Owner = &Owner{Kind: OwnerUserGroup, ID: row.OwnerTeamID.String(), Name: row.OwnerTeamName}
		}
	}
	sources, err := d.db.Queries().ListServiceSources(ctx, dbsqlc.ListServiceSourcesParams{ServiceIds: ids, Datasources: params.Datasources})
	if err != nil {
		return nil, fmt.Errorf("list service sources: %w", err)
	}
	for _, row := range sources {
		s := &found[at[row.ServiceID]]
		s.Sources = append(s.Sources, Source{DatasourceUID: row.DatasourceUid, Signal: row.Signal, FirstSeenAt: row.FirstSeenAt.Time.UTC(), LastSeenAt: row.LastSeenAt.Time.UTC()})
	}
	return found, nil
}

func ownerColumns(owner *OwnerRef) (userID, groupID pgtype.UUID) {
	switch {
	case owner == nil:
	case owner.Kind == OwnerUser:
		userID = owner.ID
	default:
		groupID = owner.ID
	}
	return userID, groupID
}
