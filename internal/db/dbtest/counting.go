package dbtest

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
)

const scopeSettingPrefix = "SELECT set_config("

type statements struct {
	sent atomic.Int64
	rows atomic.Int64
}

func (s *statements) note(sql string) {
	if !strings.HasPrefix(sql, scopeSettingPrefix) {
		s.sent.Add(1)
	}
}

func (s *statements) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	s.note(data.SQL)
	return ctx
}

func (s *statements) TraceQueryEnd(_ context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	s.rows.Add(data.CommandTag.RowsAffected())
}

func (s *statements) TraceBatchStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchStartData) context.Context {
	for _, q := range data.Batch.QueuedQueries {
		s.note(q.SQL)
	}
	return ctx
}

func (s *statements) TraceBatchQuery(_ context.Context, _ *pgx.Conn, data pgx.TraceBatchQueryData) {
	s.rows.Add(data.CommandTag.RowsAffected())
}

func (s *statements) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData) {}

func (d *Database) Statements() int64 {
	return d.statements.sent.Load()
}

func (d *Database) Rows() int64 {
	return d.statements.rows.Load()
}

func (d *Database) ReportStatements(b *testing.B, since int64) {
	b.Helper()
	b.ReportMetric(float64(d.Statements()-since)/float64(b.N), "stmts/op")
}
