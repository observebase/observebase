package db_test

import (
	"strings"
	"testing"
)

func TestDeletingARunKeepsItsKeptAnswerWithoutARunAndDeletesAnUnkeptOne(t *testing.T) {
	t.Parallel()
	a, w := newAnswerThreads(t)
	q := a.raw.Queries()
	obs := observationIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "Checkout")
	unkept, kept := a.answer(nil, nil), a.answer(nil, obs.ID)
	run := rawScalar[string](t, a.raw, `SELECT run_id::text FROM answers WHERE id = $1`, kept.finding)

	a.raw.Exec(t, `DELETE FROM runs WHERE id IN (SELECT run_id FROM answers WHERE id = ANY($1::uuid[]))`, []string{unkept.finding.String(), kept.finding.String()})

	if n := rawScalar[int](t, a.raw, `SELECT count(*)::int FROM answers WHERE id = $1`, unkept.finding); n != 0 {
		t.Errorf("unkept answers after their run went = %d, want 0", n)
	}
	if got := rawScalar[string](t, a.raw, `SELECT coalesce(run_id::text, 'none') || '/' || answer_id::text || '/' || observation_id::text FROM answers WHERE id = $1`, kept.finding); got != "none/"+run+"/"+obs.ID.String() {
		t.Errorf("the kept answer after its run went reads %s, want no run, its run id as its public id, and its observation", got)
	}
	if n := rawScalar[int](t, a.raw, `SELECT count(*)::int FROM runs WHERE id = $1`, run); n != 0 {
		t.Errorf("runs under the kept answer's old run id = %d, want none", n)
	}
}

func TestAnswerChecksRefuseBadRows(t *testing.T) {
	t.Parallel()
	a, w := newAnswerThreads(t)
	q := a.raw.Queries()
	board := dashboardIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "CPU")
	run := a.answer(nil, nil)
	runID := rawScalar[string](t, a.raw, `SELECT run_id::text FROM answers WHERE id = $1`, run.finding)
	a.raw.Exec(t, `DELETE FROM answers WHERE id = $1`, run.finding)
	insert := `INSERT INTO answers (workspace_id, answer_id, run_id, dashboard_id, ask_dashboard_id, title, markdown, evidence, time_from, time_to, created_by_kind, created_by_id, created_by_name, origin, origin_client)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::timestamptz, $10::timestamptz, $11, $12, 'Ada', $13, $14)`
	good := []any{w.aID, runID, runID, nil, nil, "Cause", "text", "[]", "2026-01-01T00:00:00Z", "2026-01-01T01:00:00Z", "user", w.user, nil, nil}
	with := func(i int, v any) []any {
		args := append([]any{}, good...)
		args[i] = v
		return args
	}
	both := with(3, board.ID)
	both[4] = board.ID
	for constraint, args := range map[string][]any{
		"answers_title_check":           with(5, strings.Repeat("t", 121)),
		"answers_markdown_check":        with(6, ""),
		"answers_evidence_check":        with(7, `{}`),
		"answers_window_check":          with(9, "2025-12-31T00:00:00Z"),
		"answers_created_by_kind_check": with(10, "robot"),
		"answers_origin_check":          with(12, "fax"),
		"answers_origin_client_check":   with(13, "claude"),
		"answers_unsaved_run_check":     with(2, nil),
		"answers_ask_dashboard_check":   both,
	} {
		refusedBy(t, a.raw, checkViolation, constraint, insert, args...)
	}
	if _, err := a.raw.SQLDB(t).ExecContext(t.Context(), insert, good...); err != nil {
		t.Errorf("a good row: %v", err)
	}
}
