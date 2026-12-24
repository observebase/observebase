package draftbudget

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	Window       = time.Hour
	MaxPerWindow = 60
)

func Spend(ctx context.Context, q *dbsqlc.Queries, principalKey string) (allowed bool, resetsIn time.Duration, err error) {
	now := time.Now().UTC()
	start := now.Truncate(Window)
	_, err = q.SpendDraftQuery(ctx, dbsqlc.SpendDraftQueryParams{
		PrincipalKey: principalKey,
		WindowStart:  pgtype.Timestamptz{Time: start, Valid: true},
		MaxCalls:     MaxPerWindow,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, start.Add(Window).Sub(now), nil
	}
	return err == nil, 0, err
}
