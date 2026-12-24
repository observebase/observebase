package termsindex

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/queryterms"
)

type Subject struct {
	Dashboard   pgtype.UUID
	Observation pgtype.UUID
}

func (s Subject) kind() string {
	if s.Dashboard.Valid {
		return "dashboard"
	}
	return "observation"
}

func Write(ctx context.Context, q *dbsqlc.Queries, s Subject, version int, t queryterms.Terms) error {
	err := q.UpsertQueryTerms(ctx, dbsqlc.UpsertQueryTermsParams{
		SubjectKind:     s.kind(),
		DashboardID:     s.Dashboard,
		ObservationID:   s.Observation,
		Version:         httpapi.Int32(version),
		Extractor:       queryterms.Version,
		DatasourceUids:  orEmpty(t.DatasourceUIDs),
		DatasourceTypes: orEmpty(t.DatasourceTypes),
		Metrics:         orEmpty(t.Metrics),
		MetricPrefixes:  orEmpty(t.MetricPrefixes),
		Selectors:       orEmpty(t.Selectors),
		Services:        orEmpty(t.Services),
		Tables:          orEmpty(t.Tables),
		DataPanels:      httpapi.Int32(t.DataPanels),
		Unparsed:        httpapi.Int32(t.Unparsed),
		Truncated:       t.Truncated,
	})
	if err != nil {
		return fmt.Errorf("index query terms: %w", err)
	}
	return nil
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
