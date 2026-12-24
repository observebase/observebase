package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/audit/export"
	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/tctest"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	spendTransactionIDs = `DO $$ BEGIN PERFORM set_config('synchronous_commit', 'off', false); FOR i IN 1..20000 LOOP PERFORM pg_current_xact_id(); COMMIT; END LOOP; END $$`
	mentionReader       = `INSERT INTO activity (workspace_id, type, target_kind, target_id, folder_id, actor_kind, actor_id, actor_name, data)
		SELECT m.workspace_id, 'thread.mentioned', 'thread', gen_random_uuid(), (SELECT folder_id FROM dashboards WHERE workspace_id = $1), 'user', gen_random_uuid(), 'Ada',
		       jsonb_build_object('mentioned', jsonb_build_object('kind', 'user', 'id', m.user_id))
		FROM workspace_members m WHERE m.workspace_id = $1 RETURNING seq`
	recordAudit = `INSERT INTO audit_events (workspace_id, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, server_id, server_version)
		VALUES ($1, gen_random_uuid(), now(), 'content', 'dashboard.update', 'success', 'user', 'user', 'web', 'test', 'test') RETURNING seq`
)

var restoredWorkspace = workspace.Workspace{ID: uuid.MustParse("00000000-0000-0000-0000-0000000000ac")}

type logReader struct {
	t        *testing.T
	ctx      context.Context
	conn     *pgx.Conn
	activity *activity.Store
	trail    *trail.Reader
	export   *export.Cursor
	audience folders.Audience
	reader   auth.Principal
}

func readLogs(t *testing.T, d *db.DB, url string) *logReader {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(t.Context()) })
	r := &logReader{t: t, ctx: workspace.With(t.Context(), restoredWorkspace), conn: conn, activity: activity.NewStore(d, folders.NewAccess(d)), trail: trail.NewReader(d, slog.New(slog.DiscardHandler)), export: export.NewCursor(d)}
	r.reader = auth.Principal{Kind: auth.KindUser, ID: one[string](r, `SELECT user_id::text FROM workspace_members WHERE workspace_id = $1`, restoredWorkspace.ID), Name: "Seed", Role: auth.RoleAdmin}
	if r.audience, err = r.activity.Audience(r.ctx, r.reader); err != nil {
		t.Fatal(err)
	}
	return r
}

func one[T any](r *logReader, sql string, args ...any) T {
	r.t.Helper()
	var v T
	if err := r.conn.QueryRow(r.ctx, sql, args...).Scan(&v); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func (r *logReader) write(sql string, n int) []int64 {
	r.t.Helper()
	seqs := make([]int64, n)
	for i := range seqs {
		seqs[i] = one[int64](r, sql, restoredWorkspace.ID)
	}
	return seqs
}

func (r *logReader) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.conn.Exec(r.ctx, sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

func seqsOf(events []activity.Event) []int64 {
	seqs := make([]int64, len(events))
	for i, e := range events {
		seqs[i] = e.Seq
	}
	return seqs
}

func (r *logReader) after(from activity.Position) []int64 {
	r.t.Helper()
	page, _, _, err := r.activity.Next(r.ctx, r.audience, activity.Filter{}, from, 100)
	if err != nil {
		r.t.Fatal(err)
	}
	return seqsOf(page)
}

func (r *logReader) afterStored(xid, seq, table string) []int64 {
	r.t.Helper()
	var at pgtype.Uint64
	var n int64
	if err := r.conn.QueryRow(r.ctx, "SELECT "+xid+", "+seq+" FROM "+table+" WHERE workspace_id = $1", restoredWorkspace.ID).Scan(&at, &n); err != nil {
		r.t.Fatal(err)
	}
	return r.after(activity.At(at.Uint64, n))
}

func (r *logReader) auditAfter(from filter.Position) []int64 {
	r.t.Helper()
	events, err := r.trail.Since(r.ctx, from, 100)
	if err != nil {
		r.t.Fatal(err)
	}
	seqs := make([]int64, len(events))
	for i, e := range events {
		seqs[i] = e.At.Seq
	}
	return seqs
}

func TestARestoredBackupKeepsItsHistoryAndEveryPlaceInIt(t *testing.T) {
	tctest.LeaveToTheFullRun(t)
	d := dbtest.New(t)
	d.Exec(t, spendTransactionIDs)
	d.Exec(t, `SELECT audit_events_add_partition((now() AT TIME ZONE 'UTC')::date + n) FROM generate_series(-1, 1) n`)
	d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'acme', 'Acme')`, restoredWorkspace.ID)
	dbtest.SeedEveryTable(t, d, restoredWorkspace.ID)
	before := readLogs(t, d.DB, d.URL())
	kept := before.write(mentionReader, 5)
	keptAudit := before.write(recordAudit, 5)
	third, thirdAudit := kept[2], keptAudit[2]

	for _, place := range []string{
		`UPDATE webhooks c SET cursor_xid = a.xid, cursor_seq = a.seq FROM activity a WHERE a.seq = $1`,
		`UPDATE agent_triggers c SET cursor_xid = a.xid, cursor_seq = a.seq FROM activity a WHERE a.seq = $1`,
		`UPDATE agents c SET seen_xid = a.xid, seen_seq = a.seq FROM activity a WHERE a.seq = $1`,
		`UPDATE conversations c SET seen_xid = a.xid, seen_seq = a.seq FROM activity a WHERE a.seq = $1`,
		`UPDATE user_inbox_cursors c SET read_xid = a.xid, read_seq = a.seq FROM activity a WHERE a.seq = $1`,
	} {
		before.exec(place, third)
	}
	exported, err := before.trail.Since(before.ctx, filter.Position{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	at := exported[slices.IndexFunc(exported, func(e trail.Positioned) bool { return e.At.Seq == thirdAudit })].At
	if err := before.export.Advance(before.ctx, at, time.Now()); err != nil {
		t.Fatal(err)
	}
	streamID := fmt.Sprintf("%d-%d-%d", at.Xid, at.Seq, time.Now().UnixMicro())
	_, pageCursor, err := before.activity.List(before.ctx, before.audience, activity.Filter{}, "", 2)
	if err != nil {
		t.Fatal(err)
	}

	restoredURL := d.RestoreInNewCluster(t)
	afterDump := before.write(recordAudit, 1)
	late, err := before.trail.Since(before.ctx, at, 100)
	if err != nil || late[len(late)-1].At.Seq != afterDump[0] {
		t.Fatalf("the old database's last audit event = %v, %v", late, err)
	}
	lateStreamID := fmt.Sprintf("%d-%d-%d", late[len(late)-1].At.Xid, late[len(late)-1].At.Seq, time.Now().UnixMicro())

	restored, err := db.Open(t.Context(), db.Config{URL: restoredURL}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restored.Close)
	if _, err := restored.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := readLogs(t, restored, restoredURL)
	t.Logf("newest stored id %s, the new cluster's next id %s",
		one[string](r, `SELECT xid::text FROM activity ORDER BY xid DESC LIMIT 1`), one[string](r, `SELECT pg_snapshot_xmax(pg_current_snapshot())::text`))
	added := r.write(mentionReader, 2)
	addedAudit := r.write(recordAudit, 2)

	everything := slices.Concat([]int64{1}, kept, added)
	resumed := slices.Concat(kept[3:], added)
	resumedAudit := slices.Concat(keptAudit[3:], addedAudit)
	check := func(reader string, got, want []int64) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s reads %v, want %v", reader, got, want)
			return
		}
		t.Logf("%s reads %v", reader, got)
	}
	newestFirst := func(seqs []int64) []int64 {
		seqs = slices.Clone(seqs)
		slices.Reverse(seqs)
		return seqs
	}

	listed, _, err := r.activity.List(r.ctx, r.audience, activity.Filter{}, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	check("the activity page", seqsOf(listed), newestFirst(everything))
	paged, _, err := r.activity.List(r.ctx, r.audience, activity.Filter{}, pageCursor, 100)
	if err != nil {
		t.Fatal(err)
	}
	check("the next activity page of a cursor from before the restore", seqsOf(paged), newestFirst(everything[:4]))
	from, _, err := r.activity.Start(r.ctx, fmt.Sprint(third))
	if err != nil {
		t.Fatal(err)
	}
	check("the activity stream resumed at an event", r.after(from), resumed)
	check("a webhook", r.afterStored("cursor_xid", "cursor_seq", "webhooks"), resumed)
	check("an agent trigger", r.afterStored("cursor_xid", "cursor_seq", "agent_triggers"), resumed)
	check("an agent's bookmark", r.afterStored("seen_xid", "seen_seq", "agents"), resumed)
	check("a chat's bookmark", r.afterStored("seen_xid", "seen_seq", "conversations"), resumed)

	r.exec(`DELETE FROM user_inbox_items`)
	inbox, err := r.activity.Inbox(r.ctx, r.reader, activity.ViewEverything, activity.TriageUnread, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	unread := make([]int64, len(inbox.Items))
	for i, item := range inbox.Items {
		unread[i] = item.Seq
	}
	check("the unread inbox", unread, newestFirst(resumed))

	stored, err := r.export.Load(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	check("the audit export", r.auditAfter(stored.At), resumedAudit)
	for _, resume := range []struct {
		name string
		id   string
		want []int64
	}{
		{"the audit stream resumed at an event", streamID, resumedAudit},
		{"the audit stream resumed at an event from after the backup", lateStreamID, addedAudit},
	} {
		follow, err := r.trail.Follow(r.ctx, "action:dashboard.update", resume.id)
		if err != nil {
			t.Fatal(err)
		}
		followed, err := follow.Next(r.ctx)
		if err != nil {
			t.Fatal(err)
		}
		seqs := make([]int64, len(followed))
		for i, f := range followed {
			seqs[i] = f.Event.Seq
		}
		check(resume.name, seqs, resume.want)
	}
}
