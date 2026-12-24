package auth

import (
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestThePruneRemovesEverySessionPastItsExpiryInBatchesAndKeepsTheLiveOnes(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `INSERT INTO users (oidc_issuer, oidc_subject, email) VALUES ('seed', 'ana', 'ana@example.com')`)
	d.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at)
		SELECT sha256(convert_to(i::text, 'UTF8')), (SELECT id FROM users), CASE WHEN i <= $1 THEN now() - interval '1 minute' ELSE now() + interval '1 hour' END
		FROM generate_series(1, $1 + 3) AS i`, sessionPruneBatch+1)

	removed, err := PruneExpiredSessions(t.Context(), d.DB)
	if err != nil {
		t.Fatal(err)
	}
	var left int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM sessions WHERE expires_at > now()`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	var all int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM sessions`).Scan(&all); err != nil {
		t.Fatal(err)
	}
	if removed != sessionPruneBatch+1 || left != 3 || all != 3 {
		t.Errorf("removed = %d, live = %d, all = %d", removed, left, all)
	}
}
