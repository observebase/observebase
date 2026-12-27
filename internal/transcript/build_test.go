package transcript

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/revisions"
)

type buildEnv struct {
	*causeEnv
	ada     auth.Principal
	folder  pgtype.UUID
	builder *Builder
}

func newBuildEnv(t *testing.T) *buildEnv {
	t.Helper()
	e := &buildEnv{causeEnv: newCauseEnv(t)}
	var id, folder string
	mustScan(t, e.d, &id, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', 'Ada', 'ada@example.com', 'Ada') RETURNING id),
m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $1, id, 'editor' FROM u) SELECT id::text FROM u`, workspaceID)
	e.ada = auth.Principal{Kind: auth.KindUser, ID: id, Name: "Ada", Role: auth.RoleEditor}
	mustScan(t, e.d, &folder, `UPDATE agents SET owner_id = $2 WHERE id = $1 RETURNING folder_ids[1]::text`, e.agent, id)
	e.folder = parse(t, folder)
	cards := objects.New(
		shelf{name: "custom_agent", cards: map[string]objects.Card{e.agent: {Title: "Latency watcher", Text: "Custom agent, version 3."}}},
		shelf{name: "dashboard", cards: map[string]objects.Card{"d1": {Title: "Checkout latency", Text: "Version 14."}}},
	)
	e.builder = &Builder{Cards: cards, Log: activity.NewStore(e.d.DB, folders.NewAccess(e.d.DB)), Access: folders.NewAccess(e.d.DB), Now: func() time.Time { return at(30) }}
	return e
}

func (e *buildEnv) wake(t *testing.T, body, digest string, minute int, refs string) pgtype.UUID {
	t.Helper()
	id := e.post(t, chatMessage{kind: "wake", body: body, digest: digest, at: at(minute)})
	var firing string
	mustScan(t, e.d, &firing, `INSERT INTO agent_trigger_firings (workspace_id, agent_id, trigger_id, trigger_kind, fired_at, outcome, summary, hop, message_id)
VALUES ($1, $2, $3, 'rule', $4, 'woke', $5, 0, $6) RETURNING id::text`, workspaceID, e.agent, e.trigger, at(minute), body, id.String())
	if refs != "" {
		if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE messages SET refs = replace($2, '$firing', $3)::jsonb WHERE id = $1`, id.String(), refs, firing); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func (e *buildEnv) source(t *testing.T, own pgtype.UUID) Source {
	return Source{
		RunID: "11111111-1111-4111-8111-111111111111", Kind: "investigate", Intent: "ask", Finish: ResultAnswer,
		ConversationID: e.conversationID(t), ThreadID: own, MessageID: own, AgentID: parseAgent(e.agent),
		TriggerID: parseAgent(e.trigger), CreatedAt: at(22), AgentFolders: []pgtype.UUID{e.folder}, Requester: e.ada,
		Access: datasource.Access{By: e.ada},
	}
}

func parseAgent(id string) pgtype.UUID {
	var out pgtype.UUID
	_ = out.Scan(id)
	return out
}

func (e *buildEnv) changed(t *testing.T, title string) {
	t.Helper()
	e.changedIn(t, e.folder, e.ada, title)
}

func (e *buildEnv) changedIn(t *testing.T, folder pgtype.UUID, who auth.Principal, title string) {
	t.Helper()
	var dash pgtype.UUID
	if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO dashboards (workspace_id, folder_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
VALUES ($1, $2, $3, 1, 'user', $4, $5, 'direct') RETURNING id`, workspaceID, folder, title, who.ID, who.Name).Scan(&dash); err != nil {
		t.Fatal(err)
	}
	by := actor.Of(who, origin.Origin{Kind: origin.Web}, "")
	(&changesEnv{}).append(t, e.d.DB, activity.Entry{Type: activity.TypeDashboardVersionCreated, TargetID: dash, Owner: activity.OnDashboard(dash), Actor: by, Data: map[string]any{"title": title}})
}

func TestBuildAssemblesACustomAgentWakeFromEveryLayer(t *testing.T) {
	e := newBuildEnv(t)
	e.wake(t, "rule fired once", `{"v":1,"root":"rule fired once","run":{"id":"r1","state":"succeeded","result_kind":"answer"},"answer":{"title":"cart deploy"}}`, 1, "")
	quiet := e.wake(t, "rule fired twice", "", 2, "")
	own := e.wake(t, "p99_latency for checkout > 800 (now 1.2)", "", 20,
		`{"wake":{"firing_id":"$firing","trigger_kind":"rule","hop":0},"objects":[{"kind":"dashboard","id":"d1"},{"kind":"dashboard","id":"gone"}]}`)
	e.post(t, chatMessage{kind: "message", body: "Ada asks: is it the cart?", thread: own.String(), at: at(21)})
	e.post(t, chatMessage{kind: "message", body: "written after the run started", thread: own.String(), at: at(23)})
	e.changed(t, "Checkout latency")

	in, err := e.builder.Build(t.Context(), e.d.Queries(), e.source(t, own))
	if err != nil {
		t.Fatal(err)
	}
	if in.Version != Version || in.Run.Place.ChatID != e.conversation || in.Run.Place.ThreadID == nil || *in.Run.Place.ThreadID != own.String() || in.Run.Place.MessageID != own.String() {
		t.Errorf("run = %+v", in.Run)
	}
	if in.Finish != (Finish{Result: ResultAnswer, Tool: EndTool}) {
		t.Errorf("finish = %+v", in.Finish)
	}
	if d := in.Layers.Definition; d.Kind != KindCustomAgent || d.Name != "Latency watcher" || !strings.Contains(d.Scope, "Payments") {
		t.Errorf("definition = %+v", d)
	}
	if s := in.Layers.Subject; s == nil || s.Kind != "custom_agent" || s.ID != e.agent || s.Title != "Latency watcher" {
		t.Errorf("subject = %+v", s)
	}
	if c := in.Layers.Cause; c.Kind != "wake" || c.Wake == nil || c.Wake.Value != "1.2" {
		t.Errorf("cause = %+v", c)
	}
	if len(in.Layers.Thread) != 1 || in.Layers.Thread[0].Body != "Ada asks: is it the cart?" {
		t.Errorf("thread = %+v", in.Layers.Thread)
	}
	if len(in.Layers.Chat.Digests) != 1 || in.Layers.Chat.Digests[0].Title != "cart deploy" {
		t.Errorf("chat digests = %+v", in.Layers.Chat.Digests)
	}
	if ids := threadIDs(in.Layers.Siblings); fmt.Sprint(ids) != fmt.Sprint([]string{quiet.String()}) {
		t.Errorf("siblings = %v, want only the wake the chat layer does not already hold", ids)
	}
	if len(in.Layers.References) != 1 || in.Layers.References[0].ID != "d1" || in.LeftOut.References != 1 {
		t.Errorf("references = %+v, left out %d", in.Layers.References, in.LeftOut.References)
	}
	if len(in.Layers.Changes) != 1 || !strings.Contains(in.Layers.Changes[0], "Checkout latency") || in.Seen == nil || in.Seen.Agent != e.agent || in.Seen.Conversation != "" || in.Seen.Xid == 0 {
		t.Errorf("changes = %v, seen %+v", in.Layers.Changes, in.Seen)
	}

	if err := MoveBookmark(t.Context(), e.d.Queries(), *in.Seen); err != nil {
		t.Fatal(err)
	}
	if err := MoveBookmark(t.Context(), e.d.Queries(), Bookmark{Agent: in.Seen.Agent, Xid: 1}); err != nil {
		t.Fatal(err)
	}
	again, err := e.builder.Build(t.Context(), e.d.Queries(), e.source(t, own))
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Layers.Changes) != 0 {
		t.Errorf("a second run saw %v again", again.Layers.Changes)
	}

	other := e.source(t, own)
	other.Requester.ID = "44444444-4444-4444-8444-444444444444"
	other.Access.By = other.Requester
	asked, err := e.builder.Build(t.Context(), e.d.Queries(), other)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked.Layers.Changes) != 1 || asked.Seen != nil {
		t.Errorf("a run for someone other than the agent's owner saw %v and kept %+v", asked.Layers.Changes, asked.Seen)
	}
}

func threadIDs(ds []Digest) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.ThreadID
	}
	return out
}

func TestBuildReadsTheObserversBookmarkFromItsChat(t *testing.T) {
	e := newBuildEnv(t)
	observer := e.agentRow(t, `SELECT id::text FROM agents WHERE builtin AND owner_id IS NULL AND workspace_id = $1`, workspaceID)
	var home string
	mustScan(t, e.d, &home, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id)
VALUES ($1, 'home', 'private', 'user', $2) RETURNING id::text`, workspaceID, e.ada.ID)
	ask := e.postIn(t, home, chatMessage{kind: "message", body: "is checkout slow?", at: at(20)})
	e.changed(t, "Checkout latency")
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE conversations SET seen_xid = pg_current_xact_id(), seen_seq = 1 << 40 WHERE id = $1`, home); err != nil {
		t.Fatal(err)
	}
	src := Source{
		RunID: "22222222-2222-4222-8222-222222222222", Kind: "ask", Intent: "ask", Finish: ResultAnswer,
		ConversationID: parse(t, home), MessageID: ask, AgentID: observer, CreatedAt: at(20), Requester: e.ada,
		Access: datasource.Access{By: e.ada},
	}

	in, err := e.builder.Build(t.Context(), e.d.Queries(), src)
	if err != nil {
		t.Fatal(err)
	}
	if in.Layers.Definition.Kind != KindObserver || !strings.HasPrefix(in.Layers.Definition.Scope, "Ada can read") {
		t.Errorf("definition = %+v", in.Layers.Definition)
	}
	if in.Run.Place.ThreadID != nil || in.Layers.Subject != nil || in.LeftOut.Subject != 0 {
		t.Errorf("an inline Home ask = %+v, subject %+v", in.Run.Place, in.Layers.Subject)
	}
	if len(in.Layers.Changes) != 0 || in.Seen == nil || in.Seen.Conversation != home || in.Seen.Agent != "" {
		t.Errorf("the chat's bookmark is past every change, yet it saw %v, seen %+v", in.Layers.Changes, in.Seen)
	}

	src.AgentID = pgtype.UUID{}
	in, err = e.builder.Build(t.Context(), e.d.Queries(), src)
	if err != nil || in.Layers.Definition.Kind != KindObserver || in.Layers.Definition.Name != "Observer" {
		t.Errorf("a run with no agent row = %+v, %v", in.Layers.Definition, err)
	}
	src.MessageID = parse(t, "33333333-3333-4333-8333-333333333333")
	if _, err := e.builder.Build(t.Context(), e.d.Queries(), src); !errors.Is(err, ErrNoInput) {
		t.Errorf("a run whose start message is gone: %v", err)
	}
	src.MessageID = ask
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE conversations SET visibility = 'shared' WHERE id = $1`, home); err != nil {
		t.Fatal(err)
	}
	if in, err := e.builder.Build(t.Context(), e.d.Queries(), src); err != nil || in.Seen != nil || len(in.Layers.Changes) != 1 {
		t.Errorf("a shared chat kept %+v and saw %v, %v", in.Seen, in.Layers.Changes, err)
	}
}

func TestBuildGivesAnInlineAskInAnAgentsChatTheAgentsDefinitionAndTheObserversBookmark(t *testing.T) {
	e := newBuildEnv(t)
	ask := e.post(t, chatMessage{kind: "message", body: "what moved overnight?", at: at(20)})
	e.changed(t, "Checkout latency")
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE agents SET seen_xid = pg_current_xact_id(), seen_seq = 1 << 40 WHERE id = $1`, e.agent); err != nil {
		t.Fatal(err)
	}
	observer := e.agentRow(t, `SELECT id::text FROM agents WHERE builtin AND owner_id IS NULL AND workspace_id = $1`, workspaceID)
	src := Source{
		RunID: "33333333-3333-4333-8333-333333333333", Kind: "ask", Intent: "ask", Finish: ResultAnswer,
		ConversationID: e.conversationID(t), MessageID: ask, AgentID: observer, CreatedAt: at(20), Requester: e.ada,
		Access: datasource.Access{By: e.ada},
	}

	in, err := e.builder.Build(t.Context(), e.d.Queries(), src)
	if err != nil {
		t.Fatal(err)
	}
	src.AgentID = pgtype.UUID{}
	if bare, err := e.builder.Build(t.Context(), e.d.Queries(), src); err != nil || bare.Layers.Definition != in.Layers.Definition {
		t.Errorf("a run with no agent row = %+v, %v, want %+v", bare.Layers.Definition, err, in.Layers.Definition)
	}
	if d := in.Layers.Definition; d.Kind != KindCustomAgent || d.Name != "Latency watcher" || d.Instructions != "Find the first service that moved." || !strings.Contains(d.Scope, "Payments") {
		t.Errorf("definition = %+v, want the agent's instructions and scope", d)
	}
	if in.Run.Place.ThreadID != nil || in.Layers.Cause.Message.Body != "what moved overnight?" {
		t.Errorf("an inline ask = %+v, cause %+v", in.Run.Place, in.Layers.Cause)
	}
	if len(in.Layers.Changes) != 1 {
		t.Errorf("changes = %v, want the one change the agent's own bookmark is past, as the run is not the agent's", in.Layers.Changes)
	}

	var private string
	mustScan(t, e.d, &private, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, owner_kind, owner_id)
VALUES ($1, 'agent', $2, 'private', 'user', $3) RETURNING id::text`, workspaceID, e.agent, e.ada.ID)
	src.AgentID = observer
	src.ConversationID = parse(t, private)
	src.MessageID = e.postIn(t, private, chatMessage{kind: "message", body: "explain this agent", at: at(21)})
	in, err = e.builder.Build(t.Context(), e.d.Queries(), src)
	if err != nil || in.Layers.Definition.Kind != KindObserver {
		t.Errorf("a private chat about the agent = %+v, %v, want Observer's definition", in.Layers.Definition, err)
	}
}

func TestBuildRefusesARunWithNoChatNoResultOrNoAccess(t *testing.T) {
	t.Parallel()
	b := &Builder{}
	chat := pgtype.UUID{Valid: true}
	if _, err := b.Build(context.Background(), nil, Source{Finish: ResultAnswer}); !errors.Is(err, ErrNoInput) {
		t.Errorf("no chat: %v", err)
	}
	if _, err := b.Build(context.Background(), nil, Source{ConversationID: chat}); !errors.Is(err, ErrNoInput) {
		t.Errorf("a suggest run: %v", err)
	}
	if _, err := b.Build(context.Background(), nil, Source{ConversationID: chat, Finish: ResultAnswer}); !errors.Is(err, datasource.ErrNoAccess) {
		t.Errorf("no access: %v", err)
	}
}

type failingLevels struct{}

func (failingLevels) Levels(context.Context, auth.Principal) (folders.Levels, error) {
	return folders.Levels{}, errRead
}

func TestBuildFailsWhenTheRequestersFoldersCannotBeRead(t *testing.T) {
	t.Parallel()
	b := &Builder{Access: failingLevels{}}
	src := Source{ConversationID: pgtype.UUID{Valid: true}, Finish: ResultAnswer, Access: datasource.Access{System: true}}
	if _, err := b.Build(context.Background(), nil, src); !errors.Is(err, errRead) {
		t.Errorf("err = %v", err)
	}
}

func TestBuildGivesAPickedCustomAgentItsDefinitionAndTheChatsBookmarkNotTheAgents(t *testing.T) {
	e := newBuildEnv(t)
	var home string
	mustScan(t, e.d, &home, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id)
VALUES ($1, 'home', 'private', 'user', $2) RETURNING id::text`, workspaceID, e.ada.ID)
	ask := e.postIn(t, home, chatMessage{kind: "message", body: "is checkout slow?", at: at(20)})
	e.changed(t, "Checkout latency")
	src := Source{
		RunID: "44444444-4444-4444-8444-444444444444", Kind: "ask", Intent: "ask", Finish: ResultAnswer,
		ConversationID: parse(t, home), MessageID: ask, AgentID: parseAgent(e.agent), Picked: true, CreatedAt: at(20), Requester: e.ada,
		Access: datasource.Access{By: e.ada},
	}

	in, err := e.builder.Build(t.Context(), e.d.Queries(), src)
	if err != nil {
		t.Fatal(err)
	}
	if d := in.Layers.Definition; d.Kind != KindCustomAgent || d.Name != "Latency watcher" || d.Instructions != "Find the first service that moved." ||
		!strings.HasPrefix(d.Scope, "Ada can read") || strings.Contains(d.Scope, "datasource") {
		t.Errorf("definition = %+v, want the agent's text and the writer's own scope, not the agent's", d)
	}
	if in.Seen == nil || in.Seen.Conversation != home || in.Seen.Agent != "" || len(in.Layers.Changes) != 1 {
		t.Errorf("a picked run saw %v and keeps %+v, want the chat's bookmark", in.Layers.Changes, in.Seen)
	}

	src.Picked = false
	if own, err := e.builder.Build(t.Context(), e.d.Queries(), src); err != nil || own.Seen == nil || own.Seen.Agent != e.agent || own.Seen.Conversation != "" {
		t.Errorf("the agent's own run keeps %+v, %v, want the agent's bookmark", own.Seen, err)
	}
}

func TestSourceOfMarksARunThatNamesItsAgentInItsInputAsPicked(t *testing.T) {
	t.Parallel()
	agent := parseAgent("55555555-5555-4555-8555-555555555555")
	observer := parseAgent("66666666-6666-4666-8666-666666666666")
	picked, err := SourceOf(revisions.Run{AgentID: observer, Input: revisions.Input{AgentID: agent}}, revisions.Request{}, nil, datasource.Access{})
	if err != nil || !picked.Picked || !picked.Asked || picked.AgentID != agent {
		t.Errorf("a picked run = %+v, %v", picked, err)
	}
	own, err := SourceOf(revisions.Run{AgentID: agent}, revisions.Request{CustomAgent: &revisions.AgentScope{}}, nil, datasource.Access{})
	if err != nil || own.Picked || own.Asked {
		t.Errorf("a scheduled run = %+v, %v", own, err)
	}
	asked, err := SourceOf(revisions.Run{AgentID: agent}, revisions.Request{CustomAgent: &revisions.AgentScope{Asked: true}}, nil, datasource.Access{})
	if err != nil || !asked.Asked {
		t.Errorf("a question = %+v, %v", asked, err)
	}
}

func TestSourceOfNamesWhatTheRunMustSave(t *testing.T) {
	t.Parallel()
	trigger, folder := "33333333-3333-4333-8333-333333333333", "44444444-4444-4444-8444-444444444444"
	cases := []struct {
		req  revisions.Request
		want string
	}{
		{revisions.Request{Intent: revisions.IntentAsk}, ResultAnswer},
		{revisions.Request{Intent: revisions.IntentApply, Source: revisions.SourceObservebase}, ResultVersion},
		{revisions.Request{Intent: revisions.IntentApply, Source: revisions.SourcePrompt}, ResultProposal},
		{revisions.Request{Intent: revisions.IntentSuggest, Source: revisions.SourceSuggest}, ""},
	}
	for _, c := range cases {
		if got, err := SourceOf(revisions.Run{}, c.req, nil, datasource.Access{}); err != nil || got.Finish != c.want {
			t.Errorf("%+v finishes with %q, %v, want %q", c.req, got.Finish, err, c.want)
		}
	}
	run := revisions.Run{ID: parseAgent(trigger), RunKind: "investigate", Intent: "ask"}
	write := []pgtype.UUID{parseAgent(folder)}
	src, err := SourceOf(run, revisions.Request{RequestedBy: dana, CustomAgent: &revisions.AgentScope{TriggerID: trigger, FolderIDs: []string{folder}}}, write, datasource.Access{By: dana})
	if err != nil || src.TriggerID != parseAgent(trigger) || !slices.Equal(src.AgentFolders, write) || !slices.Equal(src.WriteFolders, write) ||
		src.Requester.ID != dana.ID || src.Access.By.ID != dana.ID || src.RunID != trigger {
		t.Errorf("source = %+v, %v", src, err)
	}
	if _, err := SourceOf(run, revisions.Request{CustomAgent: &revisions.AgentScope{FolderIDs: []string{"nope"}}}, nil, datasource.Access{}); err == nil {
		t.Error("a malformed folder id widened the agent's scope")
	}
}

type faultyReads struct {
	Reads
	fail string
}

func (f faultyReads) GetDefinitionAgent(ctx context.Context, id pgtype.UUID) (dbsqlc.GetDefinitionAgentRow, error) {
	if f.fail == "definition" {
		return dbsqlc.GetDefinitionAgentRow{}, errRead
	}
	return f.Reads.GetDefinitionAgent(ctx, id)
}

func (f faultyReads) GetCauseMessage(ctx context.Context, id pgtype.UUID) (dbsqlc.GetCauseMessageRow, error) {
	if f.fail == "cause" {
		return dbsqlc.GetCauseMessageRow{}, errRead
	}
	return f.Reads.GetCauseMessage(ctx, id)
}

func (f faultyReads) GetTranscriptSubject(ctx context.Context, id pgtype.UUID) (dbsqlc.GetTranscriptSubjectRow, error) {
	if f.fail == "subject" {
		return dbsqlc.GetTranscriptSubjectRow{}, errRead
	}
	return f.Reads.GetTranscriptSubject(ctx, id)
}

func (f faultyReads) ListThreadLayerMessages(ctx context.Context, arg dbsqlc.ListThreadLayerMessagesParams) ([]dbsqlc.ListThreadLayerMessagesRow, error) {
	if f.fail == "thread" {
		return nil, errRead
	}
	return f.Reads.ListThreadLayerMessages(ctx, arg)
}

func (f faultyReads) ListChatLayerDigests(ctx context.Context, arg dbsqlc.ListChatLayerDigestsParams) ([]dbsqlc.ListChatLayerDigestsRow, error) {
	if f.fail == "chat" {
		return nil, errRead
	}
	return f.Reads.ListChatLayerDigests(ctx, arg)
}

func (f faultyReads) GetSiblingChat(ctx context.Context, id pgtype.UUID) (dbsqlc.GetSiblingChatRow, error) {
	if f.fail == "siblings" {
		return dbsqlc.GetSiblingChatRow{}, errRead
	}
	return f.Reads.GetSiblingChat(ctx, id)
}

func (f faultyReads) GetAgentBookmark(ctx context.Context, id pgtype.UUID) (dbsqlc.GetAgentBookmarkRow, error) {
	if f.fail == "bookmark" {
		return dbsqlc.GetAgentBookmarkRow{}, errRead
	}
	return f.Reads.GetAgentBookmark(ctx, id)
}

func (f faultyReads) GetAgentNotebook(ctx context.Context, id pgtype.UUID) (dbsqlc.GetAgentNotebookRow, error) {
	if f.fail == "notebook" {
		return dbsqlc.GetAgentNotebookRow{}, errRead
	}
	return f.Reads.GetAgentNotebook(ctx, id)
}

func (f faultyReads) ListAgentNotes(ctx context.Context, id pgtype.UUID) ([]dbsqlc.ListAgentNotesRow, error) {
	if f.fail == "notes" {
		return nil, errRead
	}
	return f.Reads.ListAgentNotes(ctx, id)
}

func TestAFailedReadOfAnyLayerFailsTheBuild(t *testing.T) {
	e := newBuildEnv(t)
	own := e.wake(t, "rule fired", "", 20, `{"objects":[{"kind":"dashboard","id":"d1"}]}`)
	e.notebook(t, e.folder)
	for _, fail := range []string{"notebook", "notes", "definition", "cause", "subject", "thread", "chat", "siblings", "bookmark"} {
		if _, err := e.builder.Build(t.Context(), faultyReads{Reads: e.d.Queries(), fail: fail}, e.source(t, own)); !errors.Is(err, errRead) {
			t.Errorf("a failed %s read: %v", fail, err)
		}
	}
	for _, kind := range []string{"custom_agent", "dashboard"} {
		b := *e.builder
		b.Cards = objects.New(shelf{name: "custom_agent", err: map[bool]error{true: errRead}[kind == "custom_agent"], cards: map[string]objects.Card{e.agent: {Title: "w"}}},
			shelf{name: "dashboard", err: errRead})
		if _, err := b.Build(t.Context(), e.d.Queries(), e.source(t, own)); !errors.Is(err, errRead) {
			t.Errorf("a failed %s card: %v", kind, err)
		}
	}
	src := e.source(t, own)
	src.Requester.ID = "not a uuid"
	b := *e.builder
	b.Access = okLevels{}
	if _, err := b.Build(t.Context(), e.d.Queries(), src); err == nil {
		t.Error("a requester with no audience built a run input")
	}
	b.Log = nil
	if in, err := b.Build(t.Context(), e.d.Queries(), src); err != nil || len(in.Layers.Changes) != 0 {
		t.Errorf("with no activity log: %v, %v", in.Layers.Changes, err)
	}
}

type okLevels struct{}

func (okLevels) Levels(context.Context, auth.Principal) (folders.Levels, error) {
	return folders.Levels{}, nil
}

func TestBuildLeavesOutWhatAnAdminOnlyFolderHoldsUnlessTheRunWritesThere(t *testing.T) {
	e := newBuildEnv(t)
	var id string
	mustScan(t, e.d, &id, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', 'Ben', 'ben@example.com', 'Ben') RETURNING id),
m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $1, id, 'admin' FROM u) SELECT id::text FROM u`, workspaceID)
	ben := auth.Principal{Kind: auth.KindUser, ID: id, Name: "Ben", Role: auth.RoleAdmin}
	payroll := foldertest.AdminsOnly(t, e.d, "Payroll")
	e.changed(t, "Checkout latency")
	e.changedIn(t, payroll, ben, "Salaries")
	b := *e.builder
	b.Cards = objects.New(
		shelf{name: "custom_agent", cards: map[string]objects.Card{e.agent: {Title: "Latency watcher"}}},
		shelf{name: "dashboard", cards: map[string]objects.Card{"d2": {Title: "Salaries", Folder: payroll.String(), AdminsOnly: true}}},
	)
	own := e.wake(t, "rule fired", "", 20, `{"objects":[{"kind":"dashboard","id":"d2"}]}`)
	src := e.source(t, own)
	open := parse(t, func() string {
		var f string
		mustScan(t, e.d, &f, `SELECT folder_ids[1]::text FROM agents WHERE id = $1`, e.agent)
		return f
	}())
	src.Requester, src.Access, src.AgentFolders = ben, datasource.Access{By: ben}, []pgtype.UUID{open, payroll}

	in, err := b.Build(t.Context(), e.d.Queries(), src)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Layers.References) != 0 || in.LeftOut.References != 1 || fmt.Sprint(in.Layers.Changes) != "[1 dashboard changed (Checkout latency: 1 change)]" {
		t.Errorf("a run read by users who are not Admins saw %+v and %v", in.Layers.References, in.Layers.Changes)
	}

	src.WriteFolders = []pgtype.UUID{payroll}
	in, err = b.Build(t.Context(), e.d.Queries(), src)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Layers.References) != 1 || len(in.Layers.Changes) != 1 || !strings.Contains(in.Layers.Changes[0], "Salaries") {
		t.Errorf("a run that writes into Payroll saw %+v and %v", in.Layers.References, in.Layers.Changes)
	}

	src.AgentFolders, src.WriteFolders = nil, nil
	src.Access = datasource.Access{By: ben, Audience: datasource.AudienceEveryone}
	in, err = b.Build(t.Context(), e.d.Queries(), src)
	if err != nil || len(in.Layers.Changes) != 1 {
		t.Errorf("an agent with no folders reads what the requester reads: %v, %v", in.Layers.Changes, err)
	}
}
