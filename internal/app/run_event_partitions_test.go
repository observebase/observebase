package app

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/runevents"
)

func TestAStartWithABusyRunsTableOnlyWarnsAboutRunEventPartitions(t *testing.T) {
	d := dbtest.New(t)
	tx, err := d.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.ExecContext(t.Context(), "UPDATE runs SET state = state"); err != nil {
		t.Fatal(err)
	}
	logger, logs := logtest.New()

	prepareRunEventPartitions(t.Context(), runevents.New(d.DB, 0), logger)

	if !strings.Contains(logs.String(), "run event partitions not prepared") {
		t.Errorf("logs = %s", logs.String())
	}
}
