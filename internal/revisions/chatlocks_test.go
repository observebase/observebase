package revisions

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const deadlockDetected = "40P01"

func TestATurnOnAChatNeverDeadlocksWithAnotherWriterOfThatChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["chat_id"].(string)
	id := pgtype.UUID{Bytes: uuid.MustParse(chat), Valid: true}
	owner := pgtype.UUID{Bytes: uuid.MustParse(ada.ID), Valid: true}
	dashboard := w.dashboard("Checkout", pgtype.UUID{})
	ctx := context.Background()
	var turnSubject chatSubject

	writers := map[string]func(*dbsqlc.Queries) error{
		"takeChat": func(q *dbsqlc.Queries) error {
			_, err := takeChat(ctx, w.svc.conversations, q, ada, chatChoice{mode: givenChat, id: id}, turnSubject)
			return err
		},
		"OpenChat": func(q *dbsqlc.Queries) error {
			_, err := takeChat(ctx, w.svc.conversations, q, ada, chatChoice{mode: dashboardChat}, chatSubject{dashboard: dashboard})
			return err
		},
		"SetChatScope": func(q *dbsqlc.Queries) error {
			_, err := q.SetChatScope(ctx, dbsqlc.SetChatScopeParams{ID: id, OwnerKind: "user", OwnerID: owner, Scope: []byte(`{}`)})
			return err
		},
		"UpdateRunListFields": func(q *dbsqlc.Queries) error {
			_, err := q.UpdateRunListFields(ctx, dbsqlc.UpdateRunListFieldsParams{ID: id, SetTitle: true, Title: pgtype.Text{String: "Renamed", Valid: true}})
			return err
		},
		"SetChatSubjectDashboard": func(q *dbsqlc.Queries) error {
			return q.SetChatSubjectDashboard(ctx, dbsqlc.SetChatSubjectDashboardParams{ID: id, DashboardID: dashboard})
		},
		"AttachRunChatToDashboard": func(q *dbsqlc.Queries) error {
			return q.AttachRunChatToDashboard(ctx, dbsqlc.AttachRunChatToDashboardParams{RunID: id, DashboardID: dashboard, OwnerKind: "user", OwnerID: owner})
		},
		"ArchiveChat": func(q *dbsqlc.Queries) error {
			_, err := q.ArchiveChat(ctx, dbsqlc.ArchiveChatParams{ID: id, OwnerKind: "user", OwnerID: owner})
			return err
		},
	}
	for name, other := range writers {
		if name == "takeChat" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			const rounds, pairs = 25, 2
			for round := range rounds {
				turnSubject = chatSubject{}
				w.d.Exec(t, `DELETE FROM user_bookmarks WHERE kind = 'archive'`)
				w.d.Exec(t, `UPDATE conversations SET subject_kind = 'home', dashboard_id = NULL, archived_at = NULL WHERE id = $1`, id)
				w.d.Exec(t, `DELETE FROM conversations WHERE visibility = 'private' AND id <> $1`, id)
				if name == "OpenChat" && round%2 == 1 {
					w.d.Exec(t, `UPDATE conversations SET subject_kind = 'dashboard', dashboard_id = $2 WHERE id = $1`, id, dashboard)
					turnSubject = chatSubject{dashboard: dashboard}
				}
				var wg sync.WaitGroup
				start := make(chan struct{})
				var failures sync.Map
				run := func(fn func(*dbsqlc.Queries) error) {
					defer wg.Done()
					<-start
					if err := w.d.InTx(ctx, fn); err != nil {
						failures.Store(err.Error(), err)
					}
				}
				for range pairs {
					wg.Add(2)
					go run(writers["takeChat"])
					go run(other)
				}
				close(start)
				wg.Wait()
				failures.Range(func(_, v any) bool {
					err := v.(error)
					var pgErr *pgconn.PgError
					var startErr *StartError
					switch {
					case errors.As(err, &pgErr) && pgErr.Code == deadlockDetected:
						t.Errorf("deadlock between a chat turn and %s: %v", name, err)
					case name == "ArchiveChat" && errors.Is(err, ErrChatNotFound):
					case strings.Contains(name, "Dashboard") && errors.As(err, &startErr):
					default:
						t.Errorf("unexpected failure beside %s: %v", name, err)
					}
					return true
				})
			}
		})
	}
}
