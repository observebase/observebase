package provision

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestASaveIsAuditedWhenItsRunStopsRightAfter(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	id := uuid.New()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	store{db: d.DB}.recordSaved(ctx, pgtype.UUID{Bytes: id, Valid: true})
	events := d.AuditEvents(t, provisionAction)
	if len(events) != 1 || events[0].TargetID != id.String() {
		t.Errorf("audit events = %+v, want one for %s", events, id)
	}
}

func TestABindingNeedsItsDashboardAndContentHash(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	id := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	by := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	var q *dbsqlc.Queries
	for name, err := range map[string]error{
		"provisioned without a dashboard": bind(ctx, q, "a.json", pgtype.UUID{}, "sum", "Ops"),
		"provisioned without a hash":      bind(ctx, q, "a.json", id, "", "Ops"),
		"applied without a dashboard":     bindApplied(ctx, q, "a.json", pgtype.UUID{}, "sum", by),
		"applied without a hash":          bindApplied(ctx, q, "a.json", id, "", by),
		"applied without an applier":      bindApplied(ctx, q, "a.json", id, "sum", pgtype.UUID{}),
	} {
		if !errors.Is(err, errIncompleteBinding) {
			t.Errorf("%s = %v, want errIncompleteBinding", name, err)
		}
	}
}
