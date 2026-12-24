package observations

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/queryterms"
)

const termsBackfillBatch = 200

func (s *Service) BackfillTerms(ctx context.Context) error {
	ids, err := s.store.db.Queries().ObservationsNeedingQueryTerms(ctx, dbsqlc.ObservationsNeedingQueryTermsParams{
		Extractor: queryterms.Version,
		RowLimit:  termsBackfillBatch,
	})
	if err != nil {
		return fmt.Errorf("list observations needing query terms: %w", err)
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if err := s.backfillTermsOf(ctx, id); err != nil {
			s.logger.WarnContext(ctx, "index observation query terms", logattrs.Failure("query_terms_backfill_failed", err, slog.String("observation_id", id.String()))...)
		}
	}
	return ctx.Err()
}

func (s *Service) backfillTermsOf(ctx context.Context, id pgtype.UUID) error {
	return s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		locked, err := q.LockObservation(ctx, id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil
		case err != nil:
			return fmt.Errorf("lock observation: %w", err)
		}
		return s.reindexTerms(ctx, q, locked)
	})
}
