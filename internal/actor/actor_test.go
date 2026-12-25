package actor

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/origin"
)

const (
	userID = "11111111-1111-1111-1111-111111111111"
	runID  = "22222222-2222-2222-2222-222222222222"
)

func TestTheLabelIsObserverForARunAndTheUserOtherwise(t *testing.T) {
	t.Parallel()
	cases := []struct {
		a    Actor
		want string
	}{
		{Actor{Name: "Ada"}, "Ada"},
		{Actor{}, "Unknown"},
		{Actor{Name: "Ada", RunID: runID, Origin: origin.Origin{Kind: origin.MCP}}, "Observer"},
		{Actor{Name: "Ada", Origin: origin.Origin{Kind: origin.MCP, Client: " claude-code "}}, "Ada"},
		{Actor{Origin: origin.Origin{Kind: origin.MCP}}, "Unknown"},
	}
	for _, c := range cases {
		if got := c.a.Label(); got != c.want {
			t.Errorf("Label(%+v) = %q, want %q", c.a, got, c.want)
		}
	}
	long := []struct {
		a    Actor
		want string
	}{
		{Actor{Name: "Ada"}, "Ada"},
		{Actor{}, "Unknown"},
		{Actor{Name: "Ada", RunID: runID, Origin: origin.Origin{Kind: origin.MCP}}, "Observer for Ada"},
		{Actor{Name: "Ada", Origin: origin.Origin{Kind: origin.MCP, Client: " claude-code "}}, "Ada (via Claude Code)"},
		{Actor{Name: "Ada", Origin: origin.Origin{Kind: origin.MCP}}, "Ada (via MCP)"},
	}
	for _, c := range long {
		if got := c.a.LongLabel(); got != c.want {
			t.Errorf("LongLabel(%+v) = %q, want %q", c.a, got, c.want)
		}
	}
	for raw, want := range map[string]string{"Cursor-VSCode": "Cursor", "Visual Studio Code": "VS Code", "codex-mcp-client": "Codex", "  other ": "other"} {
		if got := ClientName(raw); got != want {
			t.Errorf("ClientName(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestAConnectedAgentIsNeverAttributedToTheRunInItsContext(t *testing.T) {
	t.Parallel()
	p := auth.Principal{Kind: auth.KindUser, ID: userID, Email: "ada@example.com"}
	ctx := origin.With(WithRun(context.Background(), runID), origin.Origin{Kind: origin.Web})
	if RunIn(ctx) != runID || RunIn(context.Background()) != "" {
		t.Fatalf("RunIn is wrong")
	}
	want := Actor{Kind: auth.KindUser, ID: userID, Name: "ada@example.com", Origin: origin.Origin{Kind: origin.Web}, RunID: runID}
	if got := In(ctx, p, ""); got != want {
		t.Errorf("In(run) = %+v, want %+v", got, want)
	}
	want.RunID = "explicit"
	if got := In(AsConnectedAgent(ctx), p, "explicit"); got != want {
		t.Errorf("In(connected) = %+v, want %+v", got, want)
	}
	want.RunID = ""
	if got := In(AsConnectedAgent(ctx), p, ""); got != want {
		t.Errorf("In(connected, no run) = %+v, want %+v", got, want)
	}
	p.Name = "Ada"
	if got := Of(p, origin.Origin{}, "").Name; got != "Ada" {
		t.Errorf("Of prefers the name: %q", got)
	}
}

func TestColumnsRoundTripAndFeedTheAuditLog(t *testing.T) {
	t.Parallel()
	a := Actor{Kind: auth.KindServiceAccount, ID: userID, Name: "ci", Origin: origin.Origin{Kind: origin.MCP, Client: "zed"}, RunID: runID}
	c, err := a.Columns()
	if err != nil {
		t.Fatal(err)
	}
	if got := FromColumns(c); got != a {
		t.Errorf("FromColumns = %+v, want %+v", got, a)
	}
	by := c.AuditBy()
	want := &audit.By{
		Actor:  audit.Actor{Kind: "service_account", ID: uuid.NullUUID{UUID: uuid.MustParse(userID), Valid: true}, Name: "ci"},
		Origin: audit.Origin{Kind: "mcp", Client: "zed"},
		RunID:  uuid.NullUUID{UUID: uuid.MustParse(runID), Valid: true},
	}
	if !reflect.DeepEqual(by, want) {
		t.Errorf("AuditBy = %+v, want %+v", by, want)
	}
	if ruled := (Columns{Kind: string(KindAlertRule), Name: "Errors"}).AuditBy(); ruled.Actor.Kind != audit.ActorSystem || ruled.Actor.Name != "Errors" {
		t.Errorf("AuditBy of an alert rule = %+v, want the system by the rule's name", ruled.Actor)
	}
	noRun, err := Actor{Kind: auth.KindUser, ID: userID}.Columns()
	if err != nil || noRun.RunID.Valid || noRun.Origin.Valid {
		t.Errorf("no run columns = %+v, %v", noRun, err)
	}
	if got := FromColumns(Columns{ID: pgtype.UUID{}}); got.Origin != (origin.Origin{}) {
		t.Errorf("null origin = %+v", got.Origin)
	}
	if _, err := (Actor{ID: "nope"}).Columns(); err == nil {
		t.Errorf("a bad id was accepted")
	}
	if _, err := (Actor{ID: userID, RunID: "nope"}).Columns(); err == nil {
		t.Errorf("a bad run id was accepted")
	}
}

func TestTheJSONNamesTheAgentAndWhoItActedFor(t *testing.T) {
	t.Parallel()
	s := func(v string) *string { return &v }
	cases := []struct {
		a    Actor
		want JSON
	}{
		{
			Actor{Kind: auth.KindUser, ID: userID, Name: "Ada", Origin: origin.Origin{Kind: origin.MCP, Client: "cursor"}},
			JSON{
				Kind: "user", ID: userID, Name: "Ada", Origin: s("mcp"), Client: s("Cursor"), Label: "Ada",
				ActingFor: &ActingForJSON{Kind: "user", ID: userID, Name: "Ada"},
				Agent:     &AgentJSON{Kind: "mcp", Name: "Cursor", Client: s("Cursor")},
			},
		},
		{
			Actor{Kind: auth.KindServiceAccount, ID: userID, Name: "ci", Origin: origin.Origin{Kind: origin.MCP}},
			JSON{
				Kind: "service_account", ID: userID, Name: "ci", Origin: s("mcp"), Label: "ci",
				ActingFor: &ActingForJSON{Kind: "service_account", ID: userID, Name: "ci"},
				Agent:     &AgentJSON{Kind: "service_account", Name: "ci"},
			},
		},
		{
			Actor{Kind: auth.KindServiceAccount, ID: userID, Origin: origin.Origin{Kind: origin.MCP}},
			JSON{
				Kind: "service_account", ID: userID, Origin: s("mcp"), Label: "Unknown",
				ActingFor: &ActingForJSON{Kind: "service_account", ID: userID, Name: "Unknown"},
				Agent:     &AgentJSON{Kind: "service_account", Name: "Service account"},
			},
		},
		{
			Actor{Kind: auth.KindUser, ID: userID, Name: "Ada", RunID: runID, Origin: origin.Origin{Kind: origin.Web}, Agent: Agent{Kind: AgentBuiltin, Name: "Observer"}},
			JSON{
				Kind: "user", ID: userID, Name: "Ada", Origin: s("web"), RunID: s(runID), Label: "Observer",
				ActingFor: &ActingForJSON{Kind: "user", ID: userID, Name: "Ada"},
				Agent:     &AgentJSON{Kind: "builtin", Name: "Observer"},
			},
		},
		{
			Actor{Kind: auth.KindUser, ID: userID, Name: "Ada", RunID: runID, Origin: origin.Origin{Kind: origin.Web}, Agent: Agent{Kind: AgentCustom, Name: "Checkout watcher"}},
			JSON{
				Kind: "user", ID: userID, Name: "Ada", Origin: s("web"), RunID: s(runID), Label: "Checkout watcher",
				ActingFor: &ActingForJSON{Kind: "user", ID: userID, Name: "Ada"},
				Agent:     &AgentJSON{Kind: "custom", Name: "Checkout watcher"},
			},
		},
		{
			Actor{Kind: auth.KindUser, ID: userID, Name: "Ada", RunID: runID, Origin: origin.Origin{Kind: origin.Web}, Agent: Agent{Kind: AgentCustom, Name: "Checkout watcher", Deleted: true}},
			JSON{
				Kind: "user", ID: userID, Name: "Ada", Origin: s("web"), RunID: s(runID), Label: "Checkout watcher",
				ActingFor: &ActingForJSON{Kind: "user", ID: userID, Name: "Ada"},
				Agent:     &AgentJSON{Kind: "custom", Name: "Checkout watcher", Deleted: true},
			},
		},
		{
			Actor{Kind: auth.KindUser, ID: userID, Name: "Ada", RunID: runID, Origin: origin.Origin{Kind: origin.Web}, Agent: Agent{Kind: AgentA2A, Name: "Incident bot"}},
			JSON{
				Kind: "user", ID: userID, Name: "Ada", Origin: s("web"), RunID: s(runID), Label: "Incident bot",
				ActingFor: &ActingForJSON{Kind: "user", ID: userID, Name: "Ada"},
				Agent:     &AgentJSON{Kind: "a2a", Name: "Incident bot"},
			},
		},
		{
			Actor{Kind: auth.KindServiceAccount, ID: userID, Name: "pager", RunID: runID, Origin: origin.Origin{Kind: origin.Web}, Agent: Agent{Kind: AgentServiceAccount, Name: "pager"}},
			JSON{
				Kind: "service_account", ID: userID, Name: "pager", Origin: s("web"), RunID: s(runID), Label: "pager",
				ActingFor: &ActingForJSON{Kind: "service_account", ID: userID, Name: "pager"},
				Agent:     &AgentJSON{Kind: "service_account", Name: "pager"},
			},
		},
		{
			Actor{Kind: auth.KindUser, ID: userID, Name: "Ada", RunID: runID, Origin: origin.Origin{Kind: origin.MCP, Client: "cursor"}, Agent: Agent{Kind: AgentMCP, Name: "Cursor"}},
			JSON{
				Kind: "user", ID: userID, Name: "Ada", Origin: s("mcp"), Client: s("Cursor"), RunID: s(runID), Label: "Cursor",
				ActingFor: &ActingForJSON{Kind: "user", ID: userID, Name: "Ada"},
				Agent:     &AgentJSON{Kind: "mcp", Name: "Cursor", Client: s("Cursor")},
			},
		},
		{
			Actor{Kind: auth.KindUser, ID: userID, Name: "Ada", RunID: runID, Origin: origin.Origin{Kind: origin.Web, Client: "cursor"}},
			JSON{
				Kind: "user", ID: userID, Name: "Ada", Origin: s("web"), RunID: s(runID), Label: "Observer",
				ActingFor: &ActingForJSON{Kind: "user", ID: userID, Name: "Ada"},
				Agent:     &AgentJSON{Kind: "builtin", Name: "Observer"},
			},
		},
		{
			Actor{Kind: auth.KindUser, ID: userID, Name: "Ada"},
			JSON{Kind: "user", ID: userID, Name: "Ada", Label: "Ada"},
		},
	}
	for _, c := range cases {
		if got := c.a.JSON(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("JSON(%+v) = %+v, want %+v", c.a, got, c.want)
		}
	}
}

func TestTheLabelNamesTheAgentOfARunByKind(t *testing.T) {
	t.Parallel()
	on := func(kind, name string) Actor {
		return Actor{Name: "Ada", RunID: runID, Agent: Agent{Kind: kind, Name: name}}
	}
	cases := []struct {
		a           Actor
		label, long string
	}{
		{on(AgentBuiltin, "Observer"), "Observer", "Observer for Ada"},
		{on(AgentCustom, "Checkout watcher"), "Checkout watcher", "Checkout watcher"},
		{on(AgentA2A, "Incident bot"), "Incident bot", "Incident bot"},
		{on(AgentServiceAccount, "pager"), "pager", "pager"},
		{on(AgentMCP, "claude-code"), "Claude Code", "Claude Code"},
		{on(AgentMCP, ""), "Ada", "Ada"},
		{on(AgentCustom, ""), "Ada", "Ada"},
	}
	for _, c := range cases {
		if got := c.a.Label(); got != c.label {
			t.Errorf("Label(%+v) = %q, want %q", c.a.Agent, got, c.label)
		}
		if got := c.a.LongLabel(); got != c.long {
			t.Errorf("LongLabel(%+v) = %q, want %q", c.a.Agent, got, c.long)
		}
	}
}

func TestAConnectedAgentInARunIsNamedByItsOwnNameNotByTheClientOrTheUser(t *testing.T) {
	t.Parallel()
	a := Actor{Kind: auth.KindUser, ID: userID, Name: "Ada", RunID: runID, Origin: origin.Origin{Kind: origin.MCP, Client: "cursor"}, Agent: Agent{Kind: AgentMCP, Name: "claude-code"}}
	got := a.JSON()
	if got.Label != "Claude Code" || got.Agent == nil || got.Agent.Name != "Claude Code" || got.Agent.Client == nil || *got.Agent.Client != "Cursor" || got.ActingFor == nil || got.ActingFor.Name != "Ada" {
		t.Errorf("JSON = %+v, agent %+v", got, got.Agent)
	}
}

func TestAConnectedAgentIsNamedByItsKindWhateverTheOrigin(t *testing.T) {
	t.Parallel()
	a := Actor{Kind: auth.KindUser, ID: userID, Name: "Ada", RunID: runID, Origin: origin.Origin{Kind: origin.Web}, Agent: Agent{Kind: AgentMCP}}
	if got := a.JSON().Agent; got == nil || got.Kind != "mcp" || got.Name != "MCP" {
		t.Errorf("agent = %+v", got)
	}
}

func TestAReaderSeesASavedOrA2AAgentOnlyWhenItsOwnerAnAdminOrInAVisibleFolder(t *testing.T) {
	t.Parallel()
	owner, other, folder := mustUUID(t, userID), mustUUID(t, runID), mustUUID(t, "33333333-3333-3333-3333-333333333333")
	saved := func(kind string) Actor {
		return Actor{Name: "Ada", RunID: runID, Agent: Agent{Kind: kind, Name: "Checkout watcher", ownerKind: "user", owner: owner, folder: folder}}
	}
	cases := []struct {
		name   string
		reader Reader
		seen   bool
	}{
		{"the owner", Reader{Kind: "user", ID: owner}, true},
		{"an admin", Reader{Kind: "user", ID: other, Admin: true}, true},
		{"a reader of the agent's folder", Reader{Kind: "user", ID: other, Folders: []pgtype.UUID{folder}}, true},
		{"someone else", Reader{Kind: "user", ID: other}, false},
		{"a key with the owner's id", Reader{Kind: "service_account", ID: owner}, false},
		{"someone with other folders", Reader{Kind: "user", ID: other, Folders: []pgtype.UUID{other}}, false},
	}
	for _, kind := range []string{AgentCustom, AgentA2A} {
		generic := map[string]string{AgentCustom: "Custom agent", AgentA2A: "A2A agent"}[kind]
		for _, c := range cases {
			want := generic
			if c.seen {
				want = "Checkout watcher"
			}
			got := saved(kind).Redacted(c.reader)
			if got.Label() != want || got.JSON().Agent.Name != want || got.JSON().Agent.Kind != kind {
				t.Errorf("%s agent, %s: label %q, agent %+v, want %q", kind, c.name, got.Label(), got.JSON().Agent, want)
			}
		}
	}
	deleted := Actor{RunID: runID, Agent: Agent{Kind: AgentCustom, Name: "Gone"}}
	if got := deleted.Redacted(Reader{Kind: "user", ID: owner}); got.Agent.Name != "Custom agent" {
		t.Errorf("the owner of a deleted agent reads %q", got.Agent.Name)
	}
	if got := deleted.Redacted(Reader{Admin: true}); got.Agent.Name != "Gone" {
		t.Errorf("an admin reads %q", got.Agent.Name)
	}
	for _, kind := range []string{AgentBuiltin, AgentServiceAccount, AgentMCP} {
		a := Actor{RunID: runID, Agent: Agent{Kind: kind, Name: "pager"}}
		if got := a.Redacted(Reader{}); got.Agent.Name != "pager" {
			t.Errorf("a %s agent was renamed to %q", kind, got.Agent.Name)
		}
	}
}

func TestASightLoadsTheReaderOnceAndOnlyForAPrivateAgent(t *testing.T) {
	t.Parallel()
	loads := 0
	sight := NewSight(func(context.Context) (Reader, error) {
		loads++
		return Reader{}, nil
	})
	user := Actor{Name: "Ada"}
	if got, err := sight.Of(t.Context(), user); err != nil || got != user || loads != 0 {
		t.Fatalf("a user = %+v, %v, loads %d", got, err, loads)
	}
	saved := Actor{RunID: runID, Agent: Agent{Kind: AgentCustom, Name: "Checkout watcher"}}
	for range 2 {
		got, err := sight.Of(t.Context(), saved)
		if err != nil || got.Agent.Name != "Custom agent" {
			t.Fatalf("a custom agent = %+v, %v", got, err)
		}
	}
	if loads != 1 {
		t.Errorf("the reader was loaded %d times", loads)
	}
	broken := NewSight(func(context.Context) (Reader, error) { return Reader{}, context.Canceled })
	if _, err := broken.Of(t.Context(), saved); !errors.Is(err, context.Canceled) {
		t.Errorf("a reader that cannot load = %v", err)
	}
}

func mustUUID(t *testing.T, raw string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		t.Fatal(err)
	}
	return id
}
