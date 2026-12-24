package livetext

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/workspace"
)

const maxNotifyBytes = 8000

var inDefault = workspace.With(context.Background(), workspace.Default())

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type bed struct {
	*testing.T
	d       *dbtest.Database
	store   *Store
	notices chan string
}

func newBed(t *testing.T) *bed {
	t.Helper()
	d := dbtest.New(t)
	b := &bed{T: t, d: d, store: New(d.DB), notices: make(chan string, 64)}
	ctx, cancel := context.WithCancel(t.Context())
	listening, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_ = d.Listen(ctx, events.Channel, func() { close(listening) }, func(payload string) { b.notices <- payload })
	}()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-listening:
	case <-time.After(15 * time.Second):
		t.Fatal("the listener did not start")
	}
	return b
}

func (b *bed) running(epoch int) pgtype.UUID {
	b.Helper()
	var id pgtype.UUID
	if err := id.Scan(uuid.NewString()); err != nil {
		b.Fatal(err)
	}
	b.d.Exec(b.T, `INSERT INTO runs (id, workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ($1, $2::uuid, 'ask', 'ask', 'user', gen_random_uuid(), 'Seed', 'user')`, id, workspace.DefaultID)
	b.move(id, "running", epoch)
	return id
}

func (b *bed) move(id pgtype.UUID, state string, epoch int) {
	b.Helper()
	b.d.Exec(b.T, `UPDATE runs SET state = $2, claim_epoch = $3 WHERE id = $1`, id, state, epoch)
}

func (b *bed) append(id pgtype.UUID, epoch int, text string) {
	b.Helper()
	if err := b.store.Append(inDefault, id.String(), epoch, text); err != nil {
		b.Fatal(err)
	}
}

func (b *bed) reads(id pgtype.UUID, want Text) {
	b.Helper()
	got, found, err := New(b.d.DB).Read(inDefault, id)
	if err != nil || !found || got != want {
		b.Errorf("text = %+v, %v, %v, want %+v", got, found, err, want)
	}
}

func (b *bed) readsNothing(id pgtype.UUID) {
	b.Helper()
	if got, found, err := b.store.Read(inDefault, id); found || err != nil {
		b.Errorf("text = %+v, %v, %v, want none", got, found, err)
	}
}

func (b *bed) notice() events.Event {
	b.Helper()
	select {
	case payload := <-b.notices:
		if len(payload) >= maxNotifyBytes {
			b.Errorf("a notice of %d bytes", len(payload))
		}
		var ev events.Event
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			b.Fatal(err)
		}
		return ev
	case <-time.After(15 * time.Second):
		b.Fatal("no notice")
		return events.Event{}
	}
}

func TestAppendedTextIsKeptWithTheRunAndSentAsDeltasThatFollow(t *testing.T) {
	t.Parallel()
	b := newBed(t)
	run := b.running(3)

	b.append(run, 3, "a\x00b\x07\nc\t<d>&\xff")
	b.reads(run, Text{ClaimEpoch: 3, End: 9, Text: "ab\nc\t<d>&"})
	if ev := b.notice(); ev.Type != events.TypeRunText || ev.RunID != run.String() || ev.ClaimEpoch != 3 || ev.Start != 0 || ev.End != 9 || ev.Text != "ab\nc\t<d>&" {
		t.Errorf("first delta = %+v", ev)
	}

	long := strings.Repeat("\"é", 2000)
	b.append(run, 3, long)
	b.reads(run, Text{ClaimEpoch: 3, End: 4009, Text: long[len(long)-3*MaxRunes/2:]})
	end, sent := int64(9), ""
	for end < 4009 {
		ev := b.notice()
		if ev.Start != end || ev.End != end+int64(utf8.RuneCountInString(ev.Text)) {
			t.Fatalf("delta from %d to %d after %d", ev.Start, ev.End, end)
		}
		end, sent = ev.End, sent+ev.Text
	}
	if sent != long {
		t.Error("the deltas do not add up to the text")
	}
}

func TestOnlyTheRunsHolderWritesItsText(t *testing.T) {
	t.Parallel()
	b := newBed(t)
	run := b.running(1)
	b.append(run, 1, "first")
	b.notice()

	b.move(run, "running", 2)
	b.readsNothing(run)
	b.append(run, 1, "late")
	b.readsNothing(run)
	b.append(run, 2, "second")
	b.append(run, 1, "later still")
	b.reads(run, Text{ClaimEpoch: 2, End: 6, Text: "second"})
	b.d.Exec(t, `UPDATE runs SET state = 'canceling', cancel_requested_at = now() WHERE id = $1`, run)
	b.append(run, 2, " half")
	b.reads(run, Text{ClaimEpoch: 2, End: 11, Text: "second half"})
	for _, want := range []string{"second", " half"} {
		if ev := b.notice(); ev.Text != want || ev.ClaimEpoch != 2 {
			t.Errorf("notice = %+v, want %q", ev, want)
		}
	}
}

func TestTheTextIsDeletedOnceNobodyHoldsTheRun(t *testing.T) {
	t.Parallel()
	b := newBed(t)
	for _, state := range []string{"succeeded", "failed", "canceled", "queued", "input_required"} {
		run := b.running(1)
		b.append(run, 1, "text")
		b.d.Exec(t, `UPDATE runs SET state = $2, finished_at = CASE WHEN $2 IN ('succeeded', 'failed', 'canceled') THEN now() END WHERE id = $1`, run, state)
		var kept int
		if err := b.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM run_texts WHERE run_id = $1`, run.String()).Scan(&kept); err != nil || kept != 0 {
			t.Errorf("%s keeps %d texts, %v", state, kept, err)
		}
		b.append(run, 1, "late")
		b.readsNothing(run)
	}
}

func TestAnotherWorkspaceNeitherReadsNorWritesTheText(t *testing.T) {
	t.Parallel()
	b := newBed(t)
	run := b.running(1)
	b.append(run, 1, "mine")
	inOther := workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()})
	if err := b.store.Append(inOther, run.String(), 1, "theirs"); err != nil {
		t.Errorf("append from another workspace = %v", err)
	}
	if _, found, err := b.store.Read(inOther, run); found || err != nil {
		t.Errorf("read from another workspace = %v, %v", found, err)
	}
	b.reads(run, Text{ClaimEpoch: 1, End: 4, Text: "mine"})
}

func TestAFailedWriteOrReadIsReported(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	store, id := New(d.DB), uuid.NewString()
	if err := store.Append(inDefault, "run-1", 1, "text"); err == nil || !strings.HasPrefix(err.Error(), "run id: ") {
		t.Errorf("append to a bad id = %v", err)
	}
	d.Exec(t, `ALTER TABLE run_texts RENAME TO moved_run_texts`)
	if err := store.Append(inDefault, id, 1, "text"); err == nil || !strings.HasPrefix(err.Error(), "store live text: ") {
		t.Errorf("append without its table = %v", err)
	}
	if _, _, err := store.Read(inDefault, pgtype.UUID{Bytes: uuid.MustParse(id), Valid: true}); err == nil || !strings.HasPrefix(err.Error(), "read live text: ") {
		t.Errorf("read without its table = %v", err)
	}
	if err := store.Append(inDefault, id, 1, "\x00"); err != nil {
		t.Errorf("empty text after cleaning = %v, want no write", err)
	}
}
