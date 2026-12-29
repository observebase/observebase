package db_test

import (
	"os"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestTheOldDefaultCostLimitOfCustomAgentsIsRemovedAndChosenOnesStay(t *testing.T) {
	body, err := os.ReadFile("migrations/00040_optional_agent_cost_limits.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, update, found := strings.Cut(string(body), "UPDATE agents")
	if !found {
		t.Fatal("the migration no longer removes the old default")
	}
	d := dbtest.New(t)
	d.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES
		($1, 'Default', 'user', gen_random_uuid(), 'Watch', 1, 'custom'), ($1, 'Chosen', 'user', gen_random_uuid(), 'Watch', 2, 'custom')`, workspace.DefaultID)
	d.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, cost_cap_usd, protocol, card_url, endpoint_url, kind)
		VALUES ($1, 'Remote', 'user', gen_random_uuid(), 1, 'a2a', 'https://a.example/card', 'https://a.example/a2a', 'a2a')`, workspace.DefaultID)

	d.Exec(t, "UPDATE agents"+update)

	for name, want := range map[string]string{"Default": "none", "Chosen": "2", "Remote": "1"} {
		var got string
		if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT coalesce(cost_cap_usd::text, 'none') FROM agents WHERE name = $1`, name).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s has the cost limit %s, want %s", name, got, want)
		}
	}
	d.Exec(t, `UPDATE agents SET monthly_cap_usd = NULL WHERE name = 'Default'`)
}
