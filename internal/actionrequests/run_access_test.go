package actionrequests

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/revisions"
)

const workspaceID = "00000000-0000-0000-0000-000000000001"

type chatRun struct {
	dashboard, thread, proposed bool
}

func (e *env) sharedThread(observation string, by auth.Principal) string {
	e.t.Helper()
	chat := e.scalar(`INSERT INTO conversations (workspace_id, subject_kind, observation_id, visibility) VALUES ($1, 'observation', $2, 'shared') RETURNING id::text`, workspaceID, observation)
	return e.scalar(`INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES ($1, $2, 'user', $3, $4, 'why?') RETURNING id::text`, workspaceID, chat, by.ID, by.Name)
}

func (e *env) privateChatRun(by auth.Principal, r chatRun) string {
	e.t.Helper()
	observation := e.scalar(`INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name) VALUES ($1, general_folder_id(), 'Checkout', 'user', $2, $3) RETURNING id::text`, workspaceID, by.ID, by.Name)
	kind, input := "ask", `{"prompt":"why?"}`
	var dashboard any
	if r.dashboard {
		kind = "revise"
		dashboard = e.scalar(`INSERT INTO dashboards (workspace_id, folder_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via) VALUES ($1, general_folder_id(), 'Checkout', 1, 'user', $2, $3, 'direct') RETURNING id::text`, workspaceID, by.ID, by.Name)
	}
	if r.thread {
		input = `{"prompt":"why?","thread_message_id":"` + e.sharedThread(observation, by) + `"}`
	}
	chat := e.scalar(`INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', $2) RETURNING id::text`, workspaceID, by.ID)
	run := e.scalar(`INSERT INTO runs (workspace_id, conversation_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, state, dashboard_id)
		VALUES ($1, $2, $3, CASE WHEN $3 = 'ask' THEN 'ask' ELSE 'apply' END, $4, 'user', $5, $6, 'user', 'succeeded', $7) RETURNING id::text`, workspaceID, chat, kind, input, by.ID, by.Name, dashboard)
	if r.proposed {
		e.exec(`INSERT INTO observation_blocks (workspace_id, observation_id, run_id, kind, state, position, body, created_by_kind, created_by_id, created_by_name) VALUES ($1, $2, $3, 'run', 'requested', 0, '{}', 'user', $4, $5)`, workspaceID, observation, run, by.ID, by.Name)
	}
	return run
}

func everyThreadReadable(_ context.Context, _ auth.Principal, messages []pgtype.UUID) (map[pgtype.UUID]bool, error) {
	readable := map[pgtype.UUID]bool{}
	for _, id := range messages {
		readable[id] = true
	}
	return readable, nil
}

func TestAProposedAnswerAloneShowsNoActionsOfItsRun(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		run  chatRun
		seen bool
	}{
		"only its proposed answer":               {chatRun{proposed: true}, false},
		"a shared dashboard":                     {chatRun{dashboard: true}, true},
		"a shared dashboard and proposed answer": {chatRun{dashboard: true, proposed: true}, true},
		"a shared thread":                        {chatRun{thread: true}, true},
		"a shared thread and proposed answer":    {chatRun{thread: true, proposed: true}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			logger := slog.New(slog.DiscardHandler)
			runs := revisions.NewService(e.d.DB, logger, revisions.WithAccess(folders.NewAccess(e.d.DB)))
			runs.ReadThreadsWith(everyThreadReadable)
			e.svc = New(e.d.DB, e.sources, runs, logger)
			ctx, eve, vic := e.as("Eve"), e.users["Eve"], e.users["Vic"]
			r := e.propose("Vic", `{}`)
			run := e.privateChatRun(vic, tc.run)
			e.exec(`UPDATE action_requests SET run_id = $1::uuid`, run)
			var id, unknown pgtype.UUID
			if err := errors.Join(id.Scan(run), unknown.Scan(hiddenRun)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := runs.ReadObservebase(ctx, id, eve); err != nil {
				t.Fatalf("Eve opens the run page: %v", err)
			}

			want := error(nil)
			listed := 1
			if !tc.seen {
				_, want = e.svc.Get(ctx, eve, unknown)
				listed = 0
			}
			if _, err := e.svc.Get(ctx, eve, r.ID); !errors.Is(err, want) {
				t.Errorf("get = %v, want %v", err, want)
			}
			for _, q := range []Query{{Limit: 10}, {Limit: 10, RunID: id}} {
				if page, err := e.svc.List(ctx, eve, q); err != nil || len(page.Requests) != listed {
					t.Errorf("list %+v = %d requests, %v, want %d", q, len(page.Requests), err, listed)
				}
			}
			if _, err := e.approve("Eve", r); !errors.Is(err, want) {
				t.Errorf("approve = %v, want %v", err, want)
			}
			if len(e.server.sent) != listed {
				t.Errorf("the server was sent %v", e.server.sent)
			}
			if _, err := e.svc.Get(e.as("Vic"), vic, r.ID); err != nil {
				t.Errorf("the user the run works for gets %v", err)
			}
		})
	}
}
