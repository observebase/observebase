package audit

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func BenchmarkWriteBatch(b *testing.B) {
	for _, size := range []int{100, 500, 2000} {
		b.Run(fmt.Sprintf("rows=%d", size), func(b *testing.B) {
			d := dbtest.New(b)
			rec := New(Config{DB: d.DB, Server: "s1", Version: "v1", Metrics: nopMetrics{}, Retention: 7 * 24 * time.Hour})
			rec.writer = newWriter(rec, writerLimits{timeout: time.Minute})
			if err := rec.keepPartitions(context.Background(), time.Now()); err != nil {
				b.Fatal(err)
			}
			batch := benchBatch(b, rec, size)
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				renewBatch(b, batch)
				b.StartTimer()
				if err := rec.writer.write(context.Background(), batch); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(size)*float64(b.N)/b.Elapsed().Seconds(), "rows/s")
		})
	}
}

func benchBatch(b *testing.B, rec *Recorder, size int) []dbsqlc.InsertAuditEventParams {
	b.Helper()
	ctx := Open(context.Background(), userScope())
	batch := make([]dbsqlc.InsertAuditEventParams, size)
	for i := range batch {
		row, err := rec.row(ctx, Event{
			Action: "dashboard.view", Status: 200, Duration: time.Duration(i) * time.Millisecond,
			Target: Target{Kind: "dashboard", ID: fmt.Sprintf("d%d", i), Name: "Checkout", FolderID: uuid.NullUUID{UUID: folderID, Valid: true}},
			Data:   map[string]any{"version": i},
		})
		if err != nil {
			b.Fatal(err)
		}
		batch[i] = row
	}
	return batch
}

func renewBatch(b *testing.B, batch []dbsqlc.InsertAuditEventParams) {
	b.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	for i := range batch {
		id, err := uuid.NewV7()
		if err != nil {
			b.Fatal(err)
		}
		batch[i].ID = pgtype.UUID{Bytes: id, Valid: true}
		batch[i].OccurredAt = pgtype.Timestamptz{Time: now, Valid: true}
	}
}
