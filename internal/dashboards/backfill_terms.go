package dashboards

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/queryterms"
	"github.com/observebase/observebase/internal/termsindex"
	"github.com/observebase/observebase/pkg/spec"
)

const termsBackfillBatch = 200

func (s *Service) BackfillTerms(ctx context.Context) error {
	rows, err := s.store.db.Queries().DashboardsNeedingQueryTerms(ctx, dbsqlc.DashboardsNeedingQueryTermsParams{
		Extractor: queryterms.Version,
		RowLimit:  termsBackfillBatch,
	})
	if err != nil {
		return fmt.Errorf("list dashboards needing query terms: %w", err)
	}
	typeOf := s.store.guard.DatasourceTypes(ctx)
	for _, row := range rows {
		if ctx.Err() != nil {
			break
		}
		var d spec.Dashboard
		terms := queryterms.Terms{Unparsed: 1}
		if err := json.Unmarshal(row.Spec, &d); err == nil {
			terms = queryterms.Of(&d, typeOf)
		}
		if err := termsindex.Write(ctx, s.store.db.Queries(), termsindex.Subject{Dashboard: row.ID}, int(row.LatestVersion), terms); err != nil {
			s.logger.WarnContext(ctx, "index dashboard query terms", logattrs.Failure("query_terms_backfill_failed", err, slog.String("dashboard_id", row.ID.String()))...)
		}
	}
	return ctx.Err()
}
