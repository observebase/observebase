package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	chatOwner     = `(SELECT id FROM users WHERE oidc_subject = $1::uuid::text)`
	chatDashboard = `(SELECT id FROM dashboards WHERE workspace_id = $1::uuid)`
)

func TestAChatReadsItsOwnerPinAndArchiveFromItsConversationAndBookmarks(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	ws := dbtest.SeedWorkspace(t, raw)
	db := raw.SQLDB(t)
	for _, sql := range []string{
		`INSERT INTO agents (workspace_id, id, name, owner_kind, cost_cap_usd, service_account_id, kind)
			VALUES ($1::uuid, md5($1::uuid::text || 'sa')::uuid, 'Bot', 'user', 1, (SELECT id FROM service_accounts WHERE workspace_id = $1::uuid), 'service_account')`,
		`INSERT INTO agents (workspace_id, id, name, owner_kind, cost_cap_usd, kind) VALUES ($1::uuid, md5($1::uuid::text || 'gone')::uuid, 'Gone', 'user', 1, 'mcp')`,
		`INSERT INTO conversations (workspace_id, id, subject_kind, visibility, owner_kind, owner_id, title, created_at, last_message_at, pinned_at, archived_at) VALUES
			($1::uuid, md5($1::uuid::text || 'pinned')::uuid, 'home', 'private', 'user', ` + chatOwner + `, 'Pinned', '2026-01-01', '2026-02-01', NULL, NULL),
			($1::uuid, md5($1::uuid::text || 'archived')::uuid, 'dashboard', 'private', 'user', ` + chatOwner + `, 'Archived', '2026-01-01', '2026-03-01', NULL, NULL),
			($1::uuid, md5($1::uuid::text || 'account')::uuid, 'home', 'private', 'agent', md5($1::uuid::text || 'sa')::uuid, 'Account', '2026-01-01', '2026-02-01', '2026-02-02', '2026-02-03'),
			($1::uuid, md5($1::uuid::text || 'orphan')::uuid, 'home', 'private', 'agent', md5($1::uuid::text || 'gone')::uuid, 'Orphan', '2026-01-01', '2026-01-01', NULL, NULL)`,
		`UPDATE conversations SET dashboard_id = ` + chatDashboard + ` WHERE id = md5($1::uuid::text || 'archived')::uuid`,
		`INSERT INTO conversations (workspace_id, id, subject_kind, dashboard_id, visibility, title) VALUES ($1::uuid, md5($1::uuid::text || 'shared')::uuid, 'dashboard', ` + chatDashboard + `, 'shared', 'Shared')`,
		`INSERT INTO user_bookmarks (workspace_id, user_id, kind, conversation_id, marked_at) VALUES
			($1::uuid, ` + chatOwner + `, 'pin', md5($1::uuid::text || 'pinned')::uuid, '2026-02-04'),
			($1::uuid, ` + chatOwner + `, 'archive', md5($1::uuid::text || 'archived')::uuid, '2026-02-05')`,
	} {
		if _, err := db.ExecContext(t.Context(), sql, ws); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	user := rawScalar[string](t, raw, `SELECT `+chatOwner, ws)
	account := rawScalar[string](t, raw, `SELECT id::text FROM service_accounts WHERE workspace_id = $1::uuid`, ws)
	q := raw.Queries()
	ctx := workspace.With(t.Context(), workspace.Workspace{ID: ws})
	var got []string
	for _, name := range []string{"account", "archived", "pinned"} {
		row, err := q.GetChat(ctx, dbsqlc.GetChatParams{ID: pgUUID(t, rawScalar[string](t, raw, `SELECT md5($1::uuid::text || $2)::uuid::text`, ws, name))})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		owner := map[string]string{user: "user", account: "account"}[row.OwnerID.String()]
		place := map[bool]string{true: "dashboard", false: "home"}[row.DashboardID.Valid]
		got = append(got, strings.Join([]string{row.Title.String, row.OwnerKind, owner, place, markedDay(row.PinnedAt), markedDay(row.ArchivedAt), markedDay(row.LastTurnAt)}, "|"))
	}
	want := []string{
		"Account|service_account|account|home|2026-02-02|2026-02-03|2026-02-01",
		"Archived|user|user|dashboard||2026-02-05|2026-03-01",
		"Pinned|user|user|home|2026-02-04||2026-02-01",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("chats:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, name := range []string{"orphan", "shared"} {
		id := pgUUID(t, rawScalar[string](t, raw, `SELECT md5($1::uuid::text || $2)::uuid::text`, ws, name))
		if _, err := q.GetChat(ctx, dbsqlc.GetChatParams{ID: id}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("GetChat of the %s conversation = %v, want no rows", name, err)
		}
	}
}

func markedDay(at pgtype.Timestamptz) string {
	if !at.Valid {
		return ""
	}
	return at.Time.UTC().Format(time.DateOnly)
}

func TestAnAgentsChatKeepsItsPinAndArchiveOnItsConversation(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	ws := dbtest.SeedWorkspace(t, raw)
	db := raw.SQLDB(t)
	for _, sql := range []string{
		`INSERT INTO agents (workspace_id, id, name, owner_kind, cost_cap_usd, service_account_id, kind)
			VALUES ($1::uuid, md5($1::uuid::text || 'sa')::uuid, 'Bot', 'user', 1, (SELECT id FROM service_accounts WHERE workspace_id = $1::uuid), 'service_account')`,
		`INSERT INTO conversations (workspace_id, id, subject_kind, visibility, owner_kind, owner_id, title, pinned_at, archived_at) VALUES
			($1::uuid, md5($1::uuid::text || 'account')::uuid, 'home', 'private', 'agent', md5($1::uuid::text || 'sa')::uuid, 'Account', '2026-02-02', '2026-02-03'),
			($1::uuid, md5($1::uuid::text || 'user')::uuid, 'home', 'private', 'user', ` + chatOwner + `, 'User', NULL, NULL)`,
	} {
		if _, err := db.ExecContext(t.Context(), sql, ws); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	if got, want := rawScalar[string](t, raw, `SELECT string_agg(title || '|' || coalesce(pinned_at::date::text, '') || '|' || coalesce(archived_at::date::text, ''), ',' ORDER BY title)
		FROM conversations WHERE workspace_id = $1::uuid AND visibility = 'private'`, ws), "Account|2026-02-02|2026-02-03,User||"; got != want {
		t.Errorf("conversations hold %q, want only the agent's chat to carry its pin and archive: %q", got, want)
	}
	q := raw.Queries()
	ctx := workspace.With(t.Context(), workspace.Workspace{ID: ws})
	var got []string
	for _, name := range []string{"account", "user"} {
		row, err := q.GetChat(ctx, dbsqlc.GetChatParams{ID: pgUUID(t, rawScalar[string](t, raw, `SELECT md5($1::uuid::text || $2)::uuid::text`, ws, name))})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got = append(got, row.Title.String+"|"+markedDay(row.PinnedAt)+"|"+markedDay(row.ArchivedAt))
	}
	if want := "Account|2026-02-02|2026-02-03,User||"; strings.Join(got, ",") != want {
		t.Errorf("GetChat read %q, want %q from conversations and user_bookmarks alone", strings.Join(got, ","), want)
	}
}

func TestArchivingAnAgentsChatMarksItsConversation(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	account := pgUUID(t, rawScalar[string](t, raw, `INSERT INTO service_accounts (workspace_id, name) VALUES ($1, 'bot') RETURNING id::text`, w.aID))
	raw.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, service_account_id, kind) VALUES ($1, 'Bot', 'user', 1, $2, 'service_account')`, w.aID, account)
	id := pgUUID2()
	if err := q.InsertChatConversation(w.a, dbsqlc.InsertChatConversationParams{ID: id, OwnerKind: "service_account", OwnerID: account}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.ArchiveChat(w.a, dbsqlc.ArchiveChatParams{ID: id, OwnerKind: "service_account", OwnerID: account}); err != nil {
		t.Fatal(err)
	}
	if row, err := q.GetChat(w.a, dbsqlc.GetChatParams{ID: id}); err != nil || !row.ArchivedAt.Valid {
		t.Errorf("GetChat reads the agent's chat as archived = %v, err %v, want archived", row.ArchivedAt.Valid, err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*) FROM user_bookmarks WHERE conversation_id = $1`, id); n != 0 {
		t.Errorf("user_bookmarks holds %d rows for an agent's chat", n)
	}
}

func TestAChatWhoseDashboardIsDeletedTakesTheNextOne(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	ops := folderIn(w.a, t, q, "Ops")
	first := dashboardIn(w.a, t, q, ops.ID, w.user, "First")
	next := dashboardIn(w.a, t, q, ops.ID, w.user, "Next")
	chat, err := chatIn(w.a, q, w.user, pgtype.UUID{}, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetChatSubjectDashboard(w.a, dbsqlc.SetChatSubjectDashboardParams{ID: chat, DashboardID: first.ID}); err != nil {
		t.Fatal(err)
	}
	raw.Exec(t, `DELETE FROM dashboards WHERE id = $1`, first.ID)
	if err := q.SetChatSubjectDashboard(w.a, dbsqlc.SetChatSubjectDashboardParams{ID: chat, DashboardID: next.ID}); err != nil {
		t.Fatal(err)
	}
	want := uuid.UUID(next.ID.Bytes).String()
	if got := rawScalar[string](t, raw, `SELECT coalesce(dashboard_id::text, '') FROM conversations WHERE id = $1`, chat); got != want {
		t.Errorf("the conversation reads dashboard %q, want the next one", got)
	}
	if row, err := q.GetChat(w.a, dbsqlc.GetChatParams{ID: chat}); err != nil || row.DashboardID != next.ID {
		t.Errorf("GetChat reads dashboard %v, err %v, want the next one", row.DashboardID, err)
	}
}

func TestASecondSubjectDashboardThatWaitedOnTheFirstChangesNothing(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	ops := folderIn(w.a, t, q, "Ops")
	first := dashboardIn(w.a, t, q, ops.ID, w.user, "First")
	second := dashboardIn(w.a, t, q, ops.ID, w.user, "Second")
	chat, err := chatIn(w.a, q, w.user, pgtype.UUID{}, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	conn := func() *pgx.Conn {
		c, err := pgx.Connect(ctx, raw.URL())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close(context.WithoutCancel(ctx)) })
		return c
	}
	one, two := conn(), conn()
	tx, err := one.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := dbsqlc.New(tx).SetChatSubjectDashboard(ctx, dbsqlc.SetChatSubjectDashboardParams{ID: chat, DashboardID: first.ID}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- dbsqlc.New(two).SetChatSubjectDashboard(ctx, dbsqlc.SetChatSubjectDashboardParams{ID: chat, DashboardID: second.ID})
	}()
	deadline := time.Now().Add(10 * time.Second)
	for rawScalar[int](t, raw, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query LIKE '%SetChatSubjectDashboard%'`) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the second attach never waited on the first")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	want := uuid.UUID(first.ID.Bytes).String()
	if got := rawScalar[string](t, raw, `SELECT coalesce(dashboard_id::text, '') FROM conversations WHERE id = $1`, chat); got != want {
		t.Errorf("the conversation reads dashboard %q, want the first one", got)
	}
	if row, err := q.GetChat(w.a, dbsqlc.GetChatParams{ID: chat}); err != nil || row.DashboardID != first.ID {
		t.Errorf("GetChat reads dashboard %v, err %v, want the first one", row.DashboardID, err)
	}
}

func TestSettingAnAgentsChatStateWritesItsConversationAndRestoresIt(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	account := pgUUID(t, rawScalar[string](t, raw, `INSERT INTO service_accounts (workspace_id, name) VALUES ($1, 'bot') RETURNING id::text`, w.aID))
	raw.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, service_account_id, kind) VALUES ($1, 'Bot', 'user', 1, $2, 'service_account')`, w.aID, account)
	id := pgUUID2()
	if err := q.InsertChatConversation(w.a, dbsqlc.InsertChatConversationParams{ID: id, OwnerKind: "service_account", OwnerID: account}); err != nil {
		t.Fatal(err)
	}
	pinned := func() bool {
		row, err := q.GetChat(w.a, dbsqlc.GetChatParams{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		return row.PinnedAt.Valid
	}
	archived := func() bool {
		row, err := q.GetChat(w.a, dbsqlc.GetChatParams{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		return row.ArchivedAt.Valid
	}

	if err := q.SetChatPinForAgent(w.a, dbsqlc.SetChatPinForAgentParams{Pinned: true, ID: id}); err != nil || !pinned() {
		t.Fatalf("pinned = %v, err %v, want pinned", pinned(), err)
	}
	if err := q.SetChatPinForAgent(w.a, dbsqlc.SetChatPinForAgentParams{Pinned: false, ID: id}); err != nil || pinned() {
		t.Fatalf("pinned = %v, err %v, want unpinned", pinned(), err)
	}
	if _, err := q.ArchiveChat(w.a, dbsqlc.ArchiveChatParams{ID: id, OwnerKind: "service_account", OwnerID: account}); err != nil || !archived() {
		t.Fatalf("archived = %v, err %v, want archived", archived(), err)
	}
	if _, err := q.UnarchiveChat(w.a, dbsqlc.UnarchiveChatParams{ID: id, OwnerKind: "service_account", OwnerID: account}); err != nil || archived() {
		t.Fatalf("archived = %v, err %v, want restored", archived(), err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*) FROM user_bookmarks WHERE conversation_id = $1`, id); n != 0 {
		t.Errorf("user_bookmarks holds %d rows for an agent's chat", n)
	}
	if _, err := q.UnarchiveChat(w.a, dbsqlc.UnarchiveChatParams{ID: id, OwnerKind: "service_account", OwnerID: pgUUID2()}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("restoring another owner's chat = %v, want no rows", err)
	}
}
