package transcript

import (
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/folders"
)

func (e *buildEnv) notebook(t *testing.T, folder pgtype.UUID) string {
	t.Helper()
	var id string
	mustScan(t, e.d, &id, `WITH o AS (INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name)
VALUES ($1, $2, 'Latency watcher', 'user', $3, 'Ada') RETURNING id)
UPDATE agents SET observation_id = o.id FROM o WHERE agents.id = $4 RETURNING o.id::text`, workspaceID, folder, e.ada.ID, e.agent)
	return id
}

func (e *buildEnv) note(t *testing.T, observation, state, markdown string, position int) {
	t.Helper()
	var id string
	mustScan(t, e.d, &id, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name, updated_at)
VALUES ($1, $2, 'text', $3, $4, 'full', jsonb_build_object('markdown', $5::text), 'user', $6, 'Ada', $7) RETURNING id::text`, workspaceID, observation, state, position, markdown, e.ada.ID, at(position))
}

func noteTexts(in RunInput) string {
	texts := []string{}
	for _, n := range in.Layers.Notes {
		texts = append(texts, n.Text)
	}
	return fmt.Sprint(texts)
}

func TestARunReadsTheLiveBlocksOfItsAgentsObservationLastChangedFirst(t *testing.T) {
	e := newBuildEnv(t)
	own := e.wake(t, "rule fired", "", 20, "")
	observation := e.notebook(t, e.folder)
	e.note(t, observation, "live", "the cart is slow on Mondays", 0)
	e.note(t, observation, "requested", "nobody kept this", 1)
	e.note(t, observation, "live", "the cart was fixed", 2)

	in, err := e.builder.Build(t.Context(), e.d.Queries(), e.source(t, own))
	if err != nil {
		t.Fatal(err)
	}
	if got := noteTexts(in); got != "[the cart was fixed the cart is slow on Mondays]" {
		t.Errorf("notes = %s", got)
	}
	if n := in.Layers.Notes[0]; n.Kind != "text" || n.ObservationID != observation || !n.WrittenAt.Equal(at(2)) {
		t.Errorf("note = %+v", n)
	}
	if in.Layers.Definition.Instructions == "the cart was fixed" || in.LeftOut.Notes != 0 {
		t.Errorf("definition = %+v, left out %d", in.Layers.Definition, in.LeftOut.Notes)
	}
}

func TestAPanelNoteReadsAsItsTitleAndDescription(t *testing.T) {
	e := newBuildEnv(t)
	own := e.wake(t, "rule fired", "", 20, "")
	observation := e.notebook(t, e.folder)
	var snapshot, block string
	mustScan(t, e.d, &snapshot, `INSERT INTO snapshots (workspace_id, observation_id, panel, query, frames, time_from, time_to, created_by_kind, created_by_id, created_by_name)
VALUES ($1, $2, '{"title":"Checkout p99","description":"Kept from the outage"}', '[]', '{}', now() - interval '1 hour', now(), 'user', $3, 'Ada') RETURNING id::text`, workspaceID, observation, e.ada.ID)
	mustScan(t, e.d, &block, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, position, body, snapshot_id, created_by_kind, created_by_id, created_by_name, updated_at)
VALUES ($1, $2, 'snapshot', 0, '{}', $3, 'user', $4, 'Ada', $5) RETURNING id::text`, workspaceID, observation, snapshot, e.ada.ID, at(1))
	mustScan(t, e.d, &block, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, position, body, created_by_kind, created_by_id, created_by_name, updated_at)
VALUES ($1, $2, 'panel', 1, '{"panel":{"title":"Cart errors","description":"Live error rate"}}', 'user', $3, 'Ada', $4) RETURNING id::text`, workspaceID, observation, e.ada.ID, at(2))

	in, err := e.builder.Build(t.Context(), e.d.Queries(), e.source(t, own))
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, n := range in.Layers.Notes {
		got = append(got, n.Kind+": "+n.Title+": "+n.Text)
	}
	if want := []string{"panel: Cart errors: Live error rate", "snapshot: Checkout p99: Kept from the outage"}; !slices.Equal(got, want) {
		t.Errorf("notes = %q, want %q", got, want)
	}
}

func TestAKeptAnswerIsANoteAndARunWithoutOneIsNot(t *testing.T) {
	e := newBuildEnv(t)
	own := e.wake(t, "rule fired", "", 20, "")
	observation := e.notebook(t, e.folder)
	for i, title := range []string{"The deploy did it", ""} {
		var run, block string
		mustScan(t, e.d, &run, `INSERT INTO runs (workspace_id, kind, intent, state, input, requested_by_kind, requested_by_id, requested_by_name, origin)
VALUES ($1, 'ask', 'ask', 'succeeded', '{"prompt":"why"}', 'user', $2, 'Ada', 'user') RETURNING id::text`, workspaceID, e.ada.ID)
		mustScan(t, e.d, &block, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, run_id, created_by_kind, created_by_id, created_by_name)
VALUES ($1, $2, 'run', 'live', $3, 'full', jsonb_build_object('run_id', $4::text, 'cites', '[]'::jsonb), $4::uuid, 'user', $5, 'Ada') RETURNING id::text`, workspaceID, observation, i, run, e.ada.ID)
		if title != "" {
			mustScan(t, e.d, &block, `INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, evidence, time_from, time_to, created_by_kind, created_by_id, created_by_name, observe_worthy)
VALUES ($1, $2, $2, $3, 'p99 rose after it', '[]', now() - interval '1 hour', now(), 'user', $4, 'Ada', false) RETURNING id::text`, workspaceID, run, title, e.ada.ID)
		}
	}
	in, err := e.builder.Build(t.Context(), e.d.Queries(), e.source(t, own))
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Layers.Notes) != 1 || in.Layers.Notes[0].Kind != "run" || in.Layers.Notes[0].Title != "The deploy did it" || in.Layers.Notes[0].Text != "p99 rose after it" {
		t.Errorf("notes = %+v", in.Layers.Notes)
	}
}

func TestAnAskerWhoCannotViewTheObservationGetsNoNotes(t *testing.T) {
	e := newBuildEnv(t)
	own := e.wake(t, "is it the cart?", "", 20, "")
	e.note(t, e.notebook(t, e.folder), "live", "the cart is slow", 0)
	var stranger, private string
	mustScan(t, e.d, &stranger, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', 'Bo', 'bo@example.com', 'Bo') RETURNING id),
m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $1, id, 'viewer' FROM u) SELECT id::text FROM u`, workspaceID)
	mustScan(t, e.d, &private, `WITH f AS (INSERT INTO folders (workspace_id, title, admins_only) VALUES ($1, 'Security', true) RETURNING id)
UPDATE observations SET folder_id = f.id FROM f, agents a WHERE a.id = $2 AND observations.id = a.observation_id RETURNING f.id::text`, workspaceID, e.agent)

	src := e.source(t, own)
	src.Requester = auth.Principal{Kind: auth.KindUser, ID: stranger, Name: "Bo", Role: auth.RoleViewer}
	src.Access = datasource.Access{By: src.Requester}
	src.Asked = true
	in, err := e.builder.Build(t.Context(), e.d.Queries(), src)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Layers.Notes) != 0 || in.LeftOut.Notes != 0 {
		t.Errorf("a question from someone who cannot view the observation got %s, left out %d", noteTexts(in), in.LeftOut.Notes)
	}

	src.Asked, src.WriteFolders = false, []pgtype.UUID{parse(t, private)}
	if in, err = e.builder.Build(t.Context(), e.d.Queries(), src); err != nil {
		t.Fatal(err)
	}
	if noteTexts(in) != "[the cart is slow]" {
		t.Errorf("a wake got %s", noteTexts(in))
	}
}

func TestNotesOnlyAdminsReadStayInTheirOwnFolder(t *testing.T) {
	e := newBuildEnv(t)
	own := e.wake(t, "rule fired", "", 20, "")
	e.note(t, e.notebook(t, e.folder), "live", "the cart is slow", 0)
	var folder string
	mustScan(t, e.d, &folder, `UPDATE folders SET admins_only = true WHERE id = $1 RETURNING id::text`, e.folder.String())
	src := e.source(t, own)
	src.Requester.Role, src.Access.By.Role = auth.RoleAdmin, auth.RoleAdmin
	in, err := e.builder.Build(t.Context(), e.d.Queries(), src)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Layers.Notes) != 0 || in.LeftOut.Notes != 1 {
		t.Errorf("notes = %s, left out %d", noteTexts(in), in.LeftOut.Notes)
	}
	src.WriteFolders = []pgtype.UUID{e.folder}
	if in, err = e.builder.Build(t.Context(), e.d.Queries(), src); err != nil {
		t.Fatal(err)
	}
	if len(in.Layers.Notes) != 1 {
		t.Errorf("a run that writes to the observation's own folder got no notes")
	}
}

func TestAQuestionInAnAgentChatSeesTheAgentsRunsOnlyWhereTheAskerReadsItsObservation(t *testing.T) {
	e := newBuildEnv(t)
	e.wake(t, "p99 is 912 ms", `{"v":1,"root":"p99 is 912 ms"}`, 5, "")
	e.post(t, chatMessage{kind: "system", body: "Run now by Ada", digest: `{"v":1,"root":"Run now by Ada"}`, at: at(6)})
	e.notebook(t, e.folder)
	var chat string
	mustScan(t, e.d, &chat, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, owner_kind, owner_id) VALUES ($1, 'agent', $2, 'private', 'user', $3) RETURNING id::text`, workspaceID, e.agent, e.ada.ID)
	access := folders.NewAccess(e.d.DB)
	siblings := func(write ...pgtype.UUID) string {
		levels, err := access.Levels(t.Context(), e.ada)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ReadSiblings(t.Context(), e.d.Queries(), SiblingRequest{Place: PlaceRequest{ConversationID: parse(t, chat), Before: at(20)}, Levels: levels, WriteFolders: write})
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(texts(got))
	}
	if got := siblings(); got != "[p99 is 912 ms Run now by Ada]" {
		t.Errorf("a reader of the observation sees %s", got)
	}

	var hidden string
	mustScan(t, e.d, &hidden, `UPDATE folders SET admins_only = true WHERE id = $1 RETURNING id::text`, e.folder.String())
	if got := siblings(); got != "[]" {
		t.Errorf("someone who cannot read the observation sees %s", got)
	}
	e.ada.Role = auth.RoleAdmin
	if got := siblings(); got != "[]" {
		t.Errorf("an answer outside the Admins' folder carries %s", got)
	}
	if got := siblings(e.folder); got != "[p99 is 912 ms Run now by Ada]" {
		t.Errorf("an answer inside the Admins' folder carries %s", got)
	}
}
