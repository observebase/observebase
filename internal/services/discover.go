package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/errgroup"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/usertext"
	"github.com/observebase/observebase/pkg/telemetry"
)

const (
	maxNameRunes      = 200
	maxStored         = 5000
	keepUnseen        = 90 * 24 * time.Hour
	discoverWindow    = time.Hour
	discoverBudget    = 5 * time.Minute
	sourcesAtOnce     = 4
	sampledTraces     = 100
	tracesAtOnce      = 4
	sampleTimeout     = time.Minute
	dependencyTimeout = 30 * time.Second
)

type traceSampler interface {
	datasource.TraceSource
	datasource.TraceListSource
}

type sighting struct {
	datasourceUID, signal string
	names                 []string
	edges                 []datasource.ServiceDependency
}

func (d *Directory) Discover(ctx context.Context) error {
	ctx = datasource.WithAccess(ctx, datasource.Access{System: true})
	budget, cancel := context.WithTimeout(ctx, discoverBudget)
	defer cancel()
	var group errgroup.Group
	group.SetLimit(sourcesAtOnce)
	for _, in := range d.sources.Visible(ctx) {
		if _, ok := in.Datasource.(datasource.ServiceSource); !ok {
			continue
		}
		group.Go(func() error { return d.discoverOn(budget, in) })
	}
	if err := group.Wait(); err != nil {
		return err
	}
	before := pgtype.Timestamptz{Time: time.Now().Add(-keepUnseen), Valid: true}
	return d.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		return errors.Join(q.PruneServiceDependencies(ctx, before), q.PruneServiceSources(ctx, before), q.PruneSeenServices(ctx))
	})
}

func (d *Directory) discoverOn(ctx context.Context, in datasource.Instance) error {
	signals := datasource.SignalsOf(in.Datasource)
	edgeSignal := telemetry.Traces
	if !slices.Contains(signals, edgeSignal) {
		edgeSignal = telemetry.Metrics
	}
	readable := true
	for _, signal := range signals {
		listed, err := d.runner.Services(ctx, queryproxy.ServicesRequest{Datasource: in.UID, Signal: signal, Window: discoverWindow})
		if err != nil {
			d.unread(ctx, "list the services of a datasource", in, err)
			readable = readable && signal != edgeSignal
			continue
		}
		if err := d.save(ctx, sighting{datasourceUID: in.UID, signal: signal, names: listed.Services}); err != nil {
			return err
		}
	}
	if !readable {
		return nil
	}
	edges, err := d.readEdges(ctx, in)
	if err != nil {
		d.unread(ctx, "read the service dependencies of a datasource", in, err)
		return nil
	}
	return d.save(ctx, sighting{datasourceUID: in.UID, signal: edgeSignal, edges: edges})
}

func (d *Directory) unread(ctx context.Context, what string, in datasource.Instance, err error) {
	d.logger.WarnContext(ctx, what, logattrs.Failure("service_discovery_failed", err, slog.String("datasource_uid", in.UID))...)
}

func (d *Directory) save(ctx context.Context, seen sighting) error {
	names := slices.DeleteFunc(slices.Clone(seen.names), unfit)
	callers, callees := []string{}, []string{}
	for _, edge := range seen.edges {
		if !unfit(edge.Parent) && !unfit(edge.Child) {
			callers, callees = append(callers, edge.Parent), append(callees, edge.Child)
		}
	}
	names = slices.Concat(names, callers, callees)
	if len(names) == 0 {
		return nil
	}
	at := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	err := d.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		stored, err := q.CountStoredServices(ctx)
		if err != nil {
			return err
		}
		if err := q.AddSeenServices(ctx, dbsqlc.AddSeenServicesParams{Names: names, Most: max(0, maxStored-stored)}); err != nil {
			return err
		}
		if err := q.RecordServiceSources(ctx, dbsqlc.RecordServiceSourcesParams{DatasourceUid: seen.datasourceUID, Signal: seen.signal, SeenAt: at, Names: names}); err != nil {
			return err
		}
		if len(callers) == 0 {
			return nil
		}
		return q.RecordServiceDependencies(ctx, dbsqlc.RecordServiceDependenciesParams{DatasourceUid: seen.datasourceUID, SeenAt: at, Callers: callers, Callees: callees})
	})
	if err != nil {
		return fmt.Errorf("save the services seen on a datasource: %w", err)
	}
	return nil
}

func unfit(name string) bool {
	cleaned, err := usertext.Clean("name", name, usertext.Line(maxNameRunes))
	return err != nil || cleaned != name
}

func (d *Directory) readEdges(ctx context.Context, in datasource.Instance) ([]datasource.ServiceDependency, error) {
	now := time.Now()
	window := datasource.TimeRange{From: now.Add(-discoverWindow), To: now}
	native, isNative := in.Datasource.(datasource.DependencySource)
	sampler, samples := in.Datasource.(traceSampler)
	if !isNative && !samples {
		return nil, nil
	}
	release, err := d.runner.AcquireUpstreamBounded(ctx, in.UID)
	if err != nil {
		return nil, err
	}
	defer release()
	if isNative {
		ctx, cancel := context.WithTimeout(ctx, dependencyTimeout)
		defer cancel()
		return native.Dependencies(ctx, window)
	}
	ctx, cancel := context.WithTimeout(ctx, sampleTimeout)
	defer cancel()
	return sampleEdges(ctx, sampler, window)
}

func sampleEdges(ctx context.Context, source traceSampler, window datasource.TimeRange) ([]datasource.ServiceDependency, error) {
	list, err := source.ListTraces(ctx, datasource.TraceListRequest{Range: window, Limit: datasource.TraceListBudget, Limits: queryproxy.DraftLimits})
	if err != nil {
		return nil, err
	}
	picked := min(sampledTraces, len(list.Traces))
	found := make([][]datasource.ServiceDependency, picked)
	wide := datasource.TimeRange{From: window.From.Add(-discoverWindow), To: window.To}
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(tracesAtOnce)
	for i := range picked {
		id := list.Traces[i*len(list.Traces)/picked].ID
		group.Go(func() error {
			frame, err := source.Trace(groupCtx, id, wide, datasource.TraceSpanBudget)
			if errors.Is(err, datasource.ErrNotFound) {
				return nil
			}
			found[i] = edgesOf(frame)
			return err
		})
	}
	err = group.Wait()
	edges := slices.Concat(found...)
	if len(edges) > 0 {
		return edges, nil
	}
	return nil, err
}

func edgesOf(trace datasource.Frame) []datasource.ServiceDependency {
	columns := map[string][]any{}
	for _, field := range trace.Fields {
		columns[field.Name] = field.Values
	}
	text := func(column string, i int) string {
		if values := columns[column]; i < len(values) {
			value, _ := values[i].(string)
			return value
		}
		return ""
	}
	services := map[string]string{}
	for i := range columns["SpanId"] {
		services[text("SpanId", i)] = text("ServiceName", i)
	}
	var edges []datasource.ServiceDependency
	seen := map[[2]string]bool{}
	for i := range columns["SpanId"] {
		caller, callee := services[text("ParentSpanId", i)], text("ServiceName", i)
		if caller == "" || callee == "" || caller == callee || seen[[2]string{caller, callee}] {
			continue
		}
		seen[[2]string{caller, callee}] = true
		edges = append(edges, datasource.ServiceDependency{Parent: caller, Child: callee})
	}
	return edges
}
