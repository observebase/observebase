package app

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/auditsource"
	"github.com/observebase/observebase/internal/metrics"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/revisions"
)

func logDatasources(cfg config.Config, logger *slog.Logger) {
	if cfg.DatasourcesFile != "" && len(cfg.Datasources) == 0 {
		logger.Warn("datasources file lists no datasources", slog.String("path", cfg.DatasourcesFile))
	}
	logger.Info("datasources configured", slog.Int("count", len(cfg.Datasources)))
}

func readableDatasourceNames(registry *datasource.Registry) answers.DatasourceNames {
	return func(ctx context.Context, by auth.Principal) map[string]string {
		names := map[string]string{}
		for _, in := range registry.Visible(datasource.WithAccess(ctx, datasource.Access{By: by})) {
			names[in.UID] = in.Name
		}
		return names
	}
}

func datasourceTypes(registry *datasource.Registry) revisions.DatasourceTyper {
	return func(ctx context.Context, by auth.Principal, uid string) (string, bool) {
		inst, err := registry.Describe(datasource.WithAccess(ctx, datasource.Access{By: by}), uid)
		if err != nil {
			return "", false
		}
		return inst.Datasource.Type(), true
	}
}

func readableSourceTypes(registry *datasource.Registry) revisions.SourceTypes {
	return func(ctx context.Context, by auth.Principal) map[string]string {
		types := map[string]string{}
		for _, inst := range registry.Visible(datasource.WithAccess(ctx, datasource.Access{By: by})) {
			types[inst.UID] = inst.Datasource.Type()
		}
		return types
	}
}

func maxConcurrentQueries(datasources []config.Datasource) map[string]int {
	totals := make(map[string]int, len(datasources))
	for _, ds := range datasources {
		totals[ds.UID] = ds.MaxConcurrentQueries
	}
	return totals
}

func addAuditDatasource(registry *datasource.Registry, slots *queryproxy.Slots, reader *trail.Reader, logger *slog.Logger) error {
	in, err := auditsource.Instance(reader, logger)
	if err != nil {
		return err
	}
	if err := registry.AddBuiltIn(in); err != nil {
		return fmt.Errorf("the audit datasource needs the uid %q, which the datasources file already uses: %w", auditsource.UID, err)
	}
	slots.SetOwnedTotal(auditsource.UID, auditsource.MaxConcurrentQueries)
	return nil
}

func slotUsage(slots *queryproxy.Slots) []metrics.SlotUsage {
	var out []metrics.SlotUsage
	for _, u := range slots.UsageOfEveryWorkspace() {
		if u.Datasource != auditsource.UID {
			out = append(out, metrics.SlotUsage{Datasource: u.Datasource, InUse: u.InUse, Limit: u.Limit})
		}
	}
	return out
}
