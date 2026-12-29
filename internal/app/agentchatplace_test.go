package app

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/studio"
)

type allowAnyTool struct{}

func (allowAnyTool) Check(context.Context, auth.Principal, []string) error { return nil }

func (allowAnyTool) Allowable(context.Context, auth.Principal) []studio.ToolInfo { return nil }

type noRuns struct{}

func (noRuns) Start(context.Context, auth.Principal, revisions.StartRequest) (revisions.Started, error) {
	return revisions.Started{}, nil
}

func (noRuns) CustomAgentRuns(context.Context, string, int) ([]revisions.CustomAgentRun, error) {
	return nil, nil
}

type knownUsers map[string]auth.Principal

func (k knownUsers) Principal(_ context.Context, _ auth.PrincipalKind, id string) (auth.Principal, error) {
	return k[id], nil
}

func TestAnAgentsSharedChatIsReadByWhoCanReadAllOfTheAgent(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	access := folders.NewAccess(d.DB)
	notes := observations.New(d.DB, access, nil, links.Base{}, slog.Default())
	users := knownUsers{}
	user := func(name string, role auth.Role) auth.Principal {
		var id string
		if err := d.SQLDB(t).QueryRowContext(t.Context(), `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('t', $1, $1 || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id::text FROM u`, name, string(role)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		who := auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role}
		users[id] = who
		return who
	}
	admin, editor, viewer := user("Ada", auth.RoleAdmin), user("Ed", auth.RoleEditor), user("Vic", auth.RoleViewer)
	agents := studio.New(studio.Config{
		DB: d.DB, Access: access, Observations: notes, Tools: allowAnyTool{}, Principals: users, Runs: noRuns{},
		DatasourceReadable: func(context.Context, auth.Principal, string) bool { return true },
		Choice:             func(context.Context, *string, *string) (string, error) { return "", nil },
		Priced:             func(context.Context, *string) (bool, error) { return true, nil },
		Logger:             slog.New(slog.DiscardHandler),
	})
	read := agentChatPlace(agents, notes)

	made, err := agents.Create(t.Context(), editor, studio.Input{Name: "Checkout", Instructions: "Watch checkout for errors and report a spike."})
	if err != nil {
		t.Fatal(err)
	}
	var agent pgtype.UUID
	if err := agent.Scan(made.ID); err != nil {
		t.Fatal(err)
	}

	for name, who := range map[string]auth.Principal{"its owner": editor, "an Admin": admin} {
		if place, err := read(t.Context(), who, agent); err != nil || place.AdminsOnly {
			t.Errorf("%s reads the chat as %+v, %v", name, place, err)
		}
	}
	if _, err := read(t.Context(), viewer, agent); !errors.Is(err, conversations.ErrNotFound) {
		t.Errorf("someone who cannot view the observation reads the agent's chat: %v", err)
	}

	var observation pgtype.UUID
	if err := observation.Scan(made.ObservationID); err != nil {
		t.Fatal(err)
	}
	unreadable := dbtest.New(t)
	unreadable.Exec(t, `ALTER TABLE observations RENAME TO misplaced`)
	readFailing := agentChatPlace(agents, observations.New(unreadable.DB, folders.NewAccess(unreadable.DB), nil, links.Base{}, slog.Default()))
	for name, who := range map[string]auth.Principal{"its owner": editor, "an Admin": admin} {
		if place, err := readFailing(t.Context(), who, agent); err == nil || errors.Is(err, conversations.ErrNotFound) {
			t.Errorf("a failing read of the observation answers %s with %+v, %v", name, place, err)
		}
	}

	audit := foldertest.AdminsOnly(t, d, "Audit")
	d.Exec(t, `UPDATE observations SET folder_id = $1 WHERE id = $2`, audit, observation)
	place, err := read(t.Context(), admin, agent)
	if err != nil || !place.AdminsOnly || place.Folder != audit.String() {
		t.Errorf("an Admin reads the chat of an agent in an admins-only folder as %+v, %v", place, err)
	}
}
