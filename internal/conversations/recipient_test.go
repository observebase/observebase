package conversations

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/internal/revisions"
)

type caseAgent struct {
	Kind string  `json:"kind"`
	ID   *string `json:"id"`
}

type recipientCase struct {
	Name   string `json:"name"`
	Thread struct {
		Agent *caseAgent `json:"agent"`
		Off   bool       `json:"off"`
	} `json:"thread"`
	Body         string `json:"body"`
	To           string `json:"to"`
	BuiltinAgent bool   `json:"builtinAgent"`
	Want         struct {
		Error       *string    `json:"error"`
		Agent       *caseAgent `json:"agent"`
		Sticky      string     `json:"sticky"`
		Unavailable bool       `json:"unavailable"`
	} `json:"want"`
}

func assigneeFrom(t *testing.T, a *caseAgent) *revisions.Assignee {
	t.Helper()
	if a == nil {
		return nil
	}
	out := &revisions.Assignee{Kind: revisions.AssigneeKind(a.Kind)}
	if a.ID != nil {
		id, err := db.ParseUUID(*a.ID)
		if err != nil {
			t.Fatal(err)
		}
		out.ID = id
	}
	return out
}

func TestTheRecipientRuleMatchesTheSharedCases(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../spec/examples/threads/recipient-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []recipientCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	stickyNames := map[stickyChange]string{stickyKeep: "keep", stickyOff: "off", stickyFollow: "follow"}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()
			to, err := ParseTo(tc.To)
			if err != nil {
				t.Fatal(err)
			}
			mentions, err := ParseMentions(tc.Body)
			var got Recipient
			if err == nil {
				got, err = recipientOf(threadAgent{Agent: assigneeFrom(t, tc.Thread.Agent), Off: tc.Thread.Off}, mentions, to, tc.BuiltinAgent)
			}
			if tc.Want.Error != nil {
				var invalid *InvalidInputError
				if !errors.As(err, &invalid) || invalid.Code != *tc.Want.Error {
					t.Fatalf("err = %v, want %s", err, *tc.Want.Error)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := assigneeFrom(t, tc.Want.Agent)
			if fmt.Sprint(got.Agent) != fmt.Sprint(want) || stickyNames[got.Sticky] != tc.Want.Sticky || got.Unavailable != tc.Want.Unavailable {
				t.Errorf("got agent %v sticky %s unavailable %v, want %v %s %v", got.Agent, stickyNames[got.Sticky], got.Unavailable, want, tc.Want.Sticky, tc.Want.Unavailable)
			}
		})
	}
}

func TestOnlyTheThreadAgentMachineMovesTheThreadsAgent(t *testing.T) {
	t.Parallel()
	agent := &revisions.Assignee{Kind: revisions.AssignBuiltin}
	for _, tc := range []struct {
		state   threadAgent
		want    AgentState
		turnOff bool
	}{
		{threadAgent{}, AgentNone, false},
		{threadAgent{Agent: agent}, AgentFollowing, true},
		{threadAgent{Agent: agent, Off: true}, AgentOff, false},
	} {
		if got := tc.state.state(); got != tc.want || tc.state.allows(AgentTurnOff) != tc.turnOff {
			t.Errorf("%+v = %s, turn off %v", tc.state, got, tc.state.allows(AgentTurnOff))
		}
	}
}

func TestAMentionIsCutFromThePromptOnlyWhereItIsAWholeHandle(t *testing.T) {
	t.Parallel()
	grant := "@[Desk](mcp:66666666-6666-4666-8666-666666666666)"
	grantMention := Mention{GrantID: mustUUID(t, "66666666-6666-4666-8666-666666666666")}
	for _, tc := range []struct {
		body   string
		target Mention
		want   string
	}{
		{"@observer why is it slow?", Mention{Agent: AgentObserver}, "why is it slow?"},
		{"ask @observer, then @observer again", Mention{Agent: AgentObserver}, "ask , then  again"},
		{"mail me@observer.dev about it", Mention{Agent: AgentObserver}, "mail me@observer.dev about it"},
		{"@observed is not a handle", Mention{Agent: AgentObserver}, "@observed is not a handle"},
		{grant + " check " + grant, grantMention, "check"},
		{grant + " and @observer", grantMention, "and @observer"},
		{"@observer", Mention{Agent: AgentObserver}, ""},
		{"@observers and @observer-bot are not handles", Mention{Agent: AgentObserver}, "@observers and @observer-bot are not handles"},
	} {
		if got := withoutMention(tc.body, tc.target, nil); got != tc.want {
			t.Errorf("withoutMention(%q) = %q, want %q", tc.body, got, tc.want)
		}
	}
	if got := withoutMentionSyntax("Ask @observer and @[Ed](user:66666666-6666-4666-8666-666666666666) to check @observed"); got != "Ask observer and Ed to check @observed" {
		t.Errorf("withoutMentionSyntax = %q", got)
	}
	if got := withoutMentionSyntax("Ask @observer, not @observers"); got != "Ask observer, not @observers" {
		t.Errorf("withoutMentionSyntax(observer) = %q", got)
	}
	twice, err := ParseMentions("@observer and @observer")
	if err != nil || len(twice) != 1 || twice[0].Agent != AgentObserver {
		t.Errorf("twice = %+v %v", twice, err)
	}
	parsed, err := ParseMentions("@[A](user:66666666-6666-4666-8666-666666666666) @[A again](user:66666666-6666-4666-8666-666666666666) @[B](service_account:77777777-7777-4777-8777-777777777777) @observer @observer")
	if err != nil || len(parsed) != 3 || len(parsed.Agents()) != 2 || parsed[0].Name != "A" {
		t.Errorf("parsed = %+v %v", parsed, err)
	}
}

func TestAnAgentTokenNamesAnAgentRowAndIsCutFromThePrompt(t *testing.T) {
	t.Parallel()
	const row = "99999999-9999-4999-8999-999999999999"
	token := "@[Triage](agent:" + row + ")"
	parsed, err := ParseMentions("ask " + token + " now " + token)
	if err != nil || len(parsed) != 1 {
		t.Fatalf("parsed = %+v %v", parsed, err)
	}
	mention := parsed[0]
	if mention.Kind() != mentionAgentRow || mention.RefID() != row || mention.Name != "Triage" || !mention.isAgent() {
		t.Errorf("mention = %+v", mention)
	}
	if got := withoutMention("ask "+token+" now", mention, nil); got != "ask  now" {
		t.Errorf("withoutMention = %q", got)
	}
	if got := withoutMentionSyntax("ask " + token); got != "ask Triage" {
		t.Errorf("withoutMentionSyntax = %q", got)
	}
	if got := (Mention{A2AAgentID: mustUUID(t, row)}); got.Kind() != mentionA2A || got.RefID() != row {
		t.Errorf("a recorded A2A mention = %s %s", got.Kind(), got.RefID())
	}
}

func mustUUID(t *testing.T, raw string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMentionsSortAgentsFirstThenByName(t *testing.T) {
	t.Parallel()
	user := func(name, id string) Mention { return Mention{UserID: mustUUID(t, id), Name: name} }
	ms := []Mention{
		user("Bea", "22222222-2222-4222-8222-222222222222"),
		{Agent: AgentObserver, Name: AgentObserver},
		user("Al", "33333333-3333-4333-8333-333333333333"),
		user("Al", "11111111-1111-4111-8111-111111111111"),
		{ServiceAccountID: mustUUID(t, "44444444-4444-4444-8444-444444444444"), Name: "pager"},
	}
	sortMentions(ms)
	var got []string
	for _, m := range ms {
		got = append(got, m.Kind()+":"+m.Name+":"+m.RefID()[:1])
	}
	if strings.Join(got, " ") != "user:Al:1 user:Al:3 user:Bea:2 service_account:pager:4 agent:observer:o" {
		t.Errorf("sorted = %v", got)
	}
	if n := len([]rune(capName(strings.Repeat("é", 300)))); n != maxNameRunes {
		t.Errorf("capped name = %d runes", n)
	}
}

func TestAMessageAskedOnABlockPointsAtTheThreadAnchorOnlyOnTheSameBlock(t *testing.T) {
	t.Parallel()
	block, other := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	thread := Thread{BlockID: block}
	if err := json.Unmarshal([]byte(`{"kind":"title","pos":{"x":0,"y":0}}`), &thread.Anchor); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		message           Message
		anchored, blocked bool
		want              string
	}{
		{Message{}, true, true, block},
		{Message{BlockID: block}, true, true, block},
		{Message{BlockID: other}, false, true, other},
	} {
		p, err := pointOfMessage(thread, tc.message)
		if err != nil || (len(p.Anchor) > 0) != tc.anchored || p.BlockID.String() != tc.want {
			t.Errorf("%+v = %+v %v", tc.message, p, err)
		}
	}
	if p, err := pointOfMessage(Thread{}, Message{}); err != nil || p.BlockID.Valid || p.Anchor != nil {
		t.Errorf("no block = %+v %v", p, err)
	}
	if _, err := pointOfMessage(Thread{BlockID: "x"}, Message{}); err == nil {
		t.Error("a malformed block id was taken")
	}
}

func TestRunReplyTextComesOnlyFromFixedStrings(t *testing.T) {
	t.Parallel()
	version := 4
	for _, tc := range []struct{ got, want string }{
		{closureBody(proposals.Closure{State: proposals.StateMerged, Version: &version}, true), "Merged as version 4."},
		{closureBody(proposals.Closure{State: proposals.StateMerged}, true), "Merged."},
		{closureBody(proposals.Closure{State: proposals.StateDiscarded, Reason: "no"}, false), "Discarded."},
		{closureBody(proposals.Closure{State: proposals.StateDiscarded}, true), "Discarded."},
		{sentenceEnd("done..."), "done..."},
		{sentenceEnd("done.."), "done."},
		{clip("ééé", 2), "éé"},
		{clip("é", 2), "é"},
		{failedBody(revisions.Run{Error: pgtype.Text{String: strings.Repeat("é", 600), Valid: true}}), "The run failed: " + strings.Repeat("é", maxReplyReasonRunes) + "."},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

func TestThePanelCacheKeepsTheMostRecentlyUsedVersions(t *testing.T) {
	t.Parallel()
	c := newPanelCache()
	key := func(v int) panelKey { return panelKey{version: v} }
	for v := range panelCacheSize {
		c.put(key(v), map[string]struct{}{fmt.Sprint(v): {}})
	}
	if _, ok := c.get(key(0)); !ok {
		t.Fatal("the first version is gone before the cache filled")
	}
	c.put(key(0), map[string]struct{}{"replaced": {}})
	if got, _ := c.get(key(0)); len(got) != 1 || got["0"] != struct{}{} {
		t.Errorf("a second put replaced the cached set: %v", got)
	}
	c.put(key(panelCacheSize), nil)
	if _, ok := c.get(key(1)); ok {
		t.Error("the least recently used version was kept")
	}
	if _, ok := c.get(key(0)); !ok {
		t.Error("a recently read version was evicted")
	}
}

func TestErrorsReadAsTheyAreShown(t *testing.T) {
	t.Parallel()
	target := Target{Kind: KindObservation, ID: mustUUID(t, "11111111-1111-4111-8111-111111111111")}
	if target.String() != "observation:11111111-1111-4111-8111-111111111111" {
		t.Errorf("target = %s", target)
	}
	cause := errors.New("cause")
	if err := (&InvalidInputError{Code: CodeInvalidBody, Message: "m", Cause: cause}); !errors.Is(err, cause) || err.Error() != "m" {
		t.Errorf("InvalidInputError = %v", err)
	}
	if capRefusal(revisions.ErrAgentBusy) == nil || capRefusal(revisions.ErrTooManyRequests).Code != RefusalTooManyRuns || capRefusal(errors.New("x")) != nil {
		t.Error("capRefusal")
	}
	if refusal := startRefusal(fmt.Errorf("prov-aaaaaaaa/llama: %w", revisions.ErrModelUnpriced)); refusal == nil || refusal.Code != "model_unpriced" || !strings.Contains(refusal.Message, "llama") {
		t.Errorf("startRefusal of an unpriced model = %+v", refusal)
	}
	if targetGone(nil) != nil || !errors.Is(threadGone(ErrTargetNotFound), ErrNotFound) || threadLookup(errors.New("x")).Error() != "get thread: x" {
		t.Error("error mapping")
	}
}

func TestAnAgentNamedByItsRowAndByItsOwnTokenIsOneAgent(t *testing.T) {
	t.Parallel()
	const (
		row     = "99999999-9999-4999-8999-999999999999"
		account = "77777777-7777-4777-8777-777777777777"
	)
	rows := agentRows{mustUUID(t, row): {ServiceAccountID: mustUUID(t, account), Name: "Pager"}}
	body := "@[Pager](service_account:" + account + ") @[Pager](agent:" + row + ") check"
	parsed, err := ParseMentions(body)
	if err != nil {
		t.Fatal(err)
	}
	mentions := rows.resolve(parsed)
	if len(mentions) != 1 || mentions[0].Kind() != mentionServiceAccount {
		t.Fatalf("mentions = %+v", mentions)
	}
	got, err := recipientOf(threadAgent{}, mentions, ToAuto, true)
	if err != nil || got.Agent == nil || got.Agent.Kind != revisions.AssignServiceAccount || got.Agent.ID != mustUUID(t, account) {
		t.Errorf("recipient = %+v %v", got, err)
	}
	if cut := promptOf(body, mentions.Agents(), rows); cut != "check" {
		t.Errorf("prompt = %q", cut)
	}
	if _, err := recipientOf(threadAgent{}, parsed, ToAuto, true); err == nil {
		t.Error("two unresolved agent tokens were taken for one agent")
	}
}

func TestAResolvedA2AMentionAsksThatAgentWithoutTheBuiltInAgent(t *testing.T) {
	t.Parallel()
	const row = "99999999-9999-4999-8999-999999999999"
	mentions := Mentions{{A2AAgentID: mustUUID(t, row), Name: "Triage"}}
	got, err := recipientOf(threadAgent{Agent: &revisions.Assignee{Kind: revisions.AssignBuiltin}}, mentions, ToAuto, false)
	if err != nil || got.Agent == nil || got.Agent.Kind != revisions.AssignA2A || got.Agent.ID != mustUUID(t, row) || got.Sticky != stickyFollow || got.Unavailable {
		t.Errorf("recipient = %+v %v", got, err)
	}
	other := Mentions{mentions[0], {GrantID: mustUUID(t, "66666666-6666-4666-8666-666666666666")}}
	if _, err := recipientOf(threadAgent{}, other, ToAuto, true); err == nil {
		t.Error("an A2A agent and a grant were taken for one agent")
	}
}
