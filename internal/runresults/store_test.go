package runresults_test

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/runresults"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

func newRun(t *testing.T, d *dbtest.Database, kind string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	row := d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, claim_epoch)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'ask', 'user', gen_random_uuid(), 'Ed', 'user', 'running', 3) RETURNING id::text`, kind)
	var text string
	if err := row.Scan(&text); err != nil {
		t.Fatal(err)
	}
	if err := id.Scan(text); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAStoreKeepsCardsInOrderAndRefusesTheOneOverTheLimit(t *testing.T) {
	d := dbtest.New(t)
	store := runresults.NewStore(d.DB)
	run := newRun(t, d, "search")

	first := body(runresults.Logs, "logql", `{}`)
	second := body(runresults.Traces, "traceql", `{}`)
	for _, in := range []runresults.Body{first, second} {
		if _, err := store.Save(t.Context(), run, 3, runresults.Limits{Max: 2}, in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Save(t.Context(), run, 3, runresults.Limits{Max: 2}, first); !errors.Is(err, runresults.ErrLimit) {
		t.Errorf("a third card over a limit of 2: %v", err)
	}
	got, err := store.List(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Signal != "logs" || got[1].Signal != "traces" {
		t.Errorf("cards = %+v, want logs then traces", got)
	}
}

func TestAStoreRefusesACardOfAnotherAttemptAndABadCard(t *testing.T) {
	d := dbtest.New(t)
	store := runresults.NewStore(d.DB)
	run := newRun(t, d, "search")

	if _, err := store.Save(t.Context(), run, 2, runresults.Limits{Max: 8}, body(runresults.Logs, "logql", `{}`)); !errors.Is(err, runresults.ErrRunLost) {
		t.Errorf("a card from a lost attempt: %v", err)
	}
	if _, err := store.Save(t.Context(), run, 3, runresults.Limits{Max: 8}, body("events", "logql", `{}`)); err == nil {
		t.Error("a card of an unknown signal was saved")
	}
	if got, err := store.List(t.Context(), run); err != nil || len(got) != 0 {
		t.Errorf("cards = %v, %v, want none", got, err)
	}
}

func TestAStoreCanKeepOneCardForEachSource(t *testing.T) {
	d := dbtest.New(t)
	store := runresults.NewStore(d.DB)
	run := newRun(t, d, "search")
	limits := runresults.Limits{Max: 8, OnePerSource: true}

	first := body(runresults.Logs, "logql", `{}`)
	if _, err := store.Save(t.Context(), run, 3, limits, first); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save(t.Context(), run, 3, limits, first); !errors.Is(err, runresults.ErrSource) {
		t.Errorf("a second card for one source: %v", err)
	}
	other := first
	other.DatasourceUID = "other"
	if _, err := store.Save(t.Context(), run, 3, limits, other); err != nil {
		t.Errorf("a card for another source: %v", err)
	}
	if _, err := store.Save(t.Context(), run, 3, runresults.Limits{Max: 8}, first); err != nil {
		t.Errorf("a second card for one source without the rule: %v", err)
	}
}

func saveTogether(t *testing.T, store *runresults.Store, run pgtype.UUID, limits runresults.Limits, sources []string) []error {
	t.Helper()
	errs := make([]error, len(sources))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, source := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			card := body(runresults.Logs, "logql", `{}`)
			card.DatasourceUID = source
			<-start
			_, errs[i] = store.Save(t.Context(), run, 3, limits, card)
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

func TestSavesAtOnceForOneSourceKeepOneCard(t *testing.T) {
	d := dbtest.New(t)
	store := runresults.NewStore(d.DB)
	for round := range 5 {
		run := newRun(t, d, "search")
		errs := saveTogether(t, store, run, runresults.Limits{Max: 8, OnePerSource: true}, []string{"loki", "loki", "loki", "loki"})
		saved, refused := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				saved++
			case errors.Is(err, runresults.ErrSource):
				refused++
			default:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if saved != 1 || refused != 3 {
			t.Errorf("round %d: %d saved and %d refused, want 1 and 3", round, saved, refused)
		}
	}
}

func TestSavesAtOnceNeverPassTheLimit(t *testing.T) {
	d := dbtest.New(t)
	store := runresults.NewStore(d.DB)
	for round := range 5 {
		run := newRun(t, d, "investigate")
		sources := make([]string, 6)
		for i := range sources {
			sources[i] = fmt.Sprintf("source-%d", i)
		}
		saved := 0
		for _, err := range saveTogether(t, store, run, runresults.Limits{Max: 2}, sources) {
			switch {
			case err == nil:
				saved++
			case errors.Is(err, runresults.ErrLimit):
			default:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		held, err := store.List(t.Context(), run)
		if err != nil || saved != 2 || len(held) != 2 {
			t.Errorf("round %d: %d saved and %d held, want 2 and 2 (%v)", round, saved, len(held), err)
		}
	}
}
