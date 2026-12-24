package db_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestAnswerReadsUseTheirIndexes(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	conn, err := pgx.Connect(t.Context(), raw.URL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(t.Context()) })
	raw.Exec(t, `WITH observed AS (
  INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name)
  SELECT '00000000-0000-0000-0000-000000000001', id, 'Outage', 'user', gen_random_uuid(), 'Ada' FROM folders WHERE general AND workspace_id = '00000000-0000-0000-0000-000000000001'
  RETURNING id
), made AS (
  INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin)
  SELECT '00000000-0000-0000-0000-000000000001', 'ask', 'ask', 'user', gen_random_uuid(), 'Ada', 'system' FROM generate_series(1, 2000)
  RETURNING id, workspace_id
)
INSERT INTO answers (workspace_id, answer_id, run_id, observation_id, dashboard_id, root_cause_component, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name)
SELECT workspace_id, id, id, (SELECT id FROM observed), NULL, 'svc-' || left(id::text, 8), 't', 'm', now() - interval '1 hour', now(), 'user', gen_random_uuid(), 'Ada'
FROM made;
ANALYZE answers`)
	if _, err := conn.Exec(t.Context(), `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	const id = `'00000000-0000-4000-8000-000000000001'::uuid`
	for want, query := range map[string]string{
		"answers_answer_id_key":         `SELECT * FROM answers f WHERE f.answer_id = ` + id,
		"answers_run_key":               `SELECT * FROM answers f WHERE f.run_id = ` + id,
		"answers_observation_idx":       `SELECT * FROM answers f WHERE f.observation_id = ` + id,
		"answers_dashboard_idx":         `SELECT f.run_id FROM answers f WHERE f.dashboard_id = ` + id,
		"answers_text_search_idx":       `SELECT f.id FROM answers f WHERE f.observation_id IS NOT NULL AND answer_search_vector(f.root_cause_component, f.title, f.markdown) @@ to_tsquery('simple', 'checkout')`,
		"answers_root_cause_search_idx": `SELECT f.id FROM answers f WHERE f.root_cause_component IS NOT NULL AND answer_root_cause_search_vector(f.root_cause_component) @@ to_tsquery('simple', 'checkout')`,
	} {
		rows, err := conn.Query(t.Context(), `EXPLAIN `+query)
		if err != nil {
			t.Fatal(err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		plan := strings.Join(lines, "\n")
		if !strings.Contains(plan, want) {
			t.Errorf("%s does not use %s:\n%s", query, want, plan)
		}
	}
}
