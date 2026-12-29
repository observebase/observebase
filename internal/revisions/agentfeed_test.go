package revisions

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func TestAnAgentsFeedShowsResultsOnlyToWhoCanOpenItsObservation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	hidden := w.observation(w.restrictedFolder(ada), ada)
	for name, tc := range map[string]struct {
		observation pgtype.UUID
		reader      auth.Principal
		want        bool
	}{
		"who can open it":    {hidden, ada, true},
		"who cannot open it": {hidden, grace, false},
		"no observation":     {pgtype.UUID{}, ada, false},
	} {
		agent := w.customAgent(ada, name)
		w.d.Exec(t, `UPDATE agents SET observation_id = $1 WHERE id = $2`, tc.observation, agent)
		feed := w.sharedAgentChat(agent, ada)
		var chat pgtype.UUID
		if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, owner_kind, owner_id) VALUES ($1, 'agent', $2, 'private', 'user', $3) RETURNING id`,
			testWorkspace, agent, tc.reader.ID).Scan(&chat); err != nil {
			t.Fatal(err)
		}
		got, err := w.svc.AgentFeed(t.Context(), tc.reader, chat)
		if want := (AgentFeed{ID: mustUUID(t, feed), AgentID: mustUUID(t, agent), AgentName: name, ShowsResults: tc.want}); err != nil || got != want {
			t.Errorf("%s: the feed = %+v, %v; want %+v", name, got, err, want)
		}
	}
	if got, err := w.svc.AgentFeed(t.Context(), ada, w.row(w.ask(ada, "Why is checkout slow?")).ConversationID); err != nil || got.ID.Valid {
		t.Errorf("a chat without an agent has the feed %+v, %v", got, err)
	}
}
