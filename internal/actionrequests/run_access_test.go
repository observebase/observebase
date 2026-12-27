package actionrequests

import (
	"errors"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/revisions"
)

const workspaceID = "00000000-0000-0000-0000-000000000001"

func (e *env) privateChatRun(owner, kind string, observation any) string {
	e.t.Helper()
	by := e.users[owner]
	chat := e.scalar(`INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', $2) RETURNING id::text`, workspaceID, by.ID)
	run := e.scalar(`INSERT INTO runs (workspace_id, conversation_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, state, observation_id)
		VALUES ($1, $2, $3, 'ask', '{"prompt":"why?"}', 'user', $4, $5, 'user', 'succeeded', $6) RETURNING id::text`, workspaceID, chat, kind, by.ID, by.Name, observation)
	e.exec(`UPDATE action_requests SET run_id = $1::uuid`, run)
	return run
}

func TestAnEditorSeesTheActionsOfARunOnlyWithFullAccessToIt(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		kind     string
		proposed bool
		seen     bool
	}{
		"a private run whose answer is proposed to a shared observation": {"ask", true, false},
		"an investigation of a shared observation":                       {"investigate", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			logger := slog.New(slog.DiscardHandler)
			runs := revisions.NewService(e.d.DB, logger, revisions.WithAccess(folders.NewAccess(e.d.DB)))
			e.svc = New(e.d.DB, e.sources, runs, logger)
			ctx, eve, vic := e.as("Eve"), e.users["Eve"], e.users["Vic"]
			r := e.propose("Vic", `{}`)
			observation := e.scalar(`INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name) VALUES ($1, general_folder_id(), 'Checkout', 'user', $2, 'Vic') RETURNING id::text`, workspaceID, vic.ID)
			var investigated any
			if !tc.proposed {
				investigated = observation
			}
			run := e.privateChatRun("Vic", tc.kind, investigated)
			if tc.proposed {
				e.exec(`INSERT INTO observation_blocks (workspace_id, observation_id, run_id, kind, state, position, body, created_by_kind, created_by_id, created_by_name) VALUES ($1, $2, $3, 'run', 'requested', 0, '{}', 'user', $4, 'Vic')`, workspaceID, observation, run, vic.ID)
			}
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
