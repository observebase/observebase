package revisions

import (
	"bytes"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

func TestTurningTheBuiltInAgentOffWaitsForTheClaimLockBeforeRefusingQueuedRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	queued := w.ask(w.user("Ada", auth.RoleEditor), "what is slow?")

	held, release, holderDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	letGo := sync.OnceFunc(func() { close(release) })
	t.Cleanup(letGo)
	go func() {
		holderDone <- w.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
			if err := q.LockRunQueue(t.Context(), workspace.LockKey(t.Context(), "agent_requests:claim")); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	select {
	case <-held:
	case err := <-holderDone:
		t.Fatalf("the claim lock was never held: %v", err)
	}

	refused := make(chan error, 1)
	go func() {
		refused <- w.d.InTxWithSavepoints(t.Context(), func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
			return w.svc.RefuseQueuedBuiltIn(t.Context(), q, savepoint)
		})
	}()
	waitForAWaitingLock(t, w.d.SQLDB(t), "advisory")
	select {
	case err := <-refused:
		t.Fatalf("the switch refused queued runs while a claim held the claim lock: %v", err)
	default:
	}

	letGo()
	if err := <-holderDone; err != nil {
		t.Fatal(err)
	}
	if err := <-refused; err != nil {
		t.Fatal(err)
	}
	if got := w.row(queued); got.State != string(StateFailed) || got.FailureCode.String != string(FailureAgentOff) {
		t.Errorf("the queued run is %s with failure %q, want failed with agent_off", got.State, got.FailureCode.String)
	}
}

func TestTheSwitchAndTheSweepLockQueuedRunsInIdOrder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		lock func(q *dbsqlc.Queries, w *world) ([]pgtype.UUID, error)
	}{
		{"the switch", func(q *dbsqlc.Queries, w *world) ([]pgtype.UUID, error) {
			rows, err := q.LockQueuedBuiltInRuns(w.t.Context())
			ids := make([]pgtype.UUID, 0, len(rows))
			for _, row := range rows {
				ids = append(ids, row.ID)
			}
			return ids, err
		}},
		{"the sweep's cancel settling", func(q *dbsqlc.Queries, w *world) ([]pgtype.UUID, error) {
			return q.LockCanceledRuns(w.t.Context(), RunMachine.From(ActionSettle))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			ada := w.user("Ada", auth.RoleEditor)
			lo, hi := mustUUID(t, w.ask(ada, "first?")), mustUUID(t, w.ask(ada, "second?"))
			if bytes.Compare(lo.Bytes[:], hi.Bytes[:]) > 0 {
				lo, hi = hi, lo
			}
			w.d.Exec(t, `UPDATE runs SET cancel_requested_at = clock_timestamp() WHERE id IN ($1, $2)`, lo, hi)
			w.d.Exec(t, `UPDATE runs SET created_at = created_at WHERE id = $1`, lo)

			admin := w.d.SQLDB(t)
			holder, err := admin.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = holder.Rollback() }()
			if _, err := holder.ExecContext(t.Context(), `SELECT id FROM runs WHERE id = $1 FOR NO KEY UPDATE`, hi); err != nil {
				t.Fatal(err)
			}

			locked := make(chan []pgtype.UUID, 1)
			lockErr := make(chan error, 1)
			go func() {
				lockErr <- w.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
					ids, err := tc.lock(q, w)
					locked <- ids
					return err
				})
			}()
			waitForAWaitingLock(t, admin, "transactionid")

			_, err = holder.ExecContext(t.Context(), `SELECT id FROM runs WHERE id = $1 FOR NO KEY UPDATE NOWAIT`, lo)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
				t.Errorf("the lower id was free while the locker waited on the higher one (err = %v), want it taken first", err)
			}
			if err := holder.Rollback(); err != nil {
				t.Fatal(err)
			}
			if err := <-lockErr; err != nil {
				t.Fatal(err)
			}
			if got := <-locked; len(got) != 2 || got[0] != lo || got[1] != hi {
				t.Errorf("locked %v, want %v then %v", got, lo, hi)
			}
		})
	}
}

func waitForAWaitingLock(t *testing.T, admin *sql.DB, event string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := admin.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND wait_event = $1`, event).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("nothing waited on a %s lock within 10s", event)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
