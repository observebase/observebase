package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/route"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

type fakeRunThreads struct {
	err   error
	none  bool
	asked []revisions.ThreadRequest
	read  revisions.ChatRun
}

func (f *fakeRunThreads) StartThreads(_ context.Context, _ auth.Principal, id pgtype.UUID, _ int32, asked []revisions.ThreadRequest) ([]revisions.StartedThread, error) {
	f.asked = asked
	if f.err != nil || f.none {
		return nil, f.err
	}
	return []revisions.StartedThread{{ThreadID: id, RunID: id, Title: asked[0].Title}}, nil
}

func (f *fakeRunThreads) ChatRun(context.Context, pgtype.UUID, pgtype.UUID) (revisions.ChatRun, error) {
	return f.read, f.err
}

const threadRunID = "01a264bc-a787-7d32-88a7-77d7f063624a"

func TestStartThreadsPassesTheJobsOnAndSaysWhyTheyWereRefused(t *testing.T) {
	t.Parallel()
	broken := errors.New("postgres is gone")
	for name, tc := range map[string]struct {
		offered bool
		refusal error
		want    string
		failed  error
	}{
		"started":            {offered: true, want: threadRunID},
		"not in this run":    {want: codeNotInThisRun},
		"no place":           {offered: true, refusal: &revisions.ThreadRoomError{Free: 1}, want: "at most 1 now"},
		"a paused agent":     {offered: true, refusal: &revisions.AgentRefusal{Code: "agent_paused", Message: "the agent is paused"}, want: "the agent is paused"},
		"no access any more": {offered: true, refusal: revisions.ErrForbidden, want: codeThreadsRefused},
		"a bad title":        {offered: true, refusal: &revisions.StartError{Message: "title must not be empty"}, want: codeInvalidRequest},
		"a failed server":    {offered: true, refusal: broken, failed: broken},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			threads := &fakeRunThreads{err: tc.refusal}
			ctx := WithRun(t.Context(), Run{RequestID: threadRunID, StartsThreads: tc.offered})
			res, err := New(Deps{RunThreads: threads}).startThreads(ctx, json.RawMessage(`{"threads":[{"title":"Checkout","request":"Look"}]}`))
			if !errors.Is(err, tc.failed) {
				t.Fatalf("err = %v", err)
			}
			if tc.failed == nil && !strings.Contains(fmt.Sprint(res.Content), tc.want) {
				t.Errorf("result = %+v, want %q", res.Content, tc.want)
			}
			if tc.offered && (len(threads.asked) != 1 || threads.asked[0] != revisions.ThreadRequest{Title: "Checkout", Request: "Look"}) {
				t.Errorf("asked %+v", threads.asked)
			}
		})
	}
}

func TestStartThreadsOpensAnEmptyThreadBelowTheReply(t *testing.T) {
	t.Parallel()
	threads := &fakeRunThreads{none: true}
	ctx := WithRun(t.Context(), Run{RequestID: threadRunID, StartsThreads: true})
	res, err := New(Deps{RunThreads: threads}).startThreads(ctx, json.RawMessage(`{"threads":[{"title":"Cart checks"}],"message":"I opened an empty thread."}`))
	if err != nil || res.IsError || res.Step != "Your reply opens an empty thread" {
		t.Errorf("result = %+v, %v", res, err)
	}
}

func TestOnlyARunInTheMainChatIsOfferedThreadsWhateverItsTaskOrAgent(t *testing.T) {
	t.Parallel()
	tool := toolByName(t, registry(false), nameStartThreads)
	for _, run := range []Run{{Mode: ModeCreate}, {Mode: ModeInvestigate, Task: route.Measure}, {Mode: ModeInvestigate, CustomAgent: "a"}} {
		if tool.OfferedInRun(run) {
			t.Errorf("offered in %+v", run)
		}
		run.StartsThreads = true
		if !tool.OfferedInRun(run) {
			t.Errorf("not offered in %+v", run)
		}
	}
}

func TestACustomAgentReadsOnlyTheRunsOfItsOwnChatUnlessItsListHasGetRun(t *testing.T) {
	t.Parallel()
	id := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	run := Run{Mode: ModeInvestigate, ChatID: threadRunID, CustomAgent: "a"}
	if !toolByName(t, registry(false), nameGetRun).OfferedInRun(run) {
		t.Error("get_run is not offered in a chat")
	}
	threads := &fakeRunThreads{read: revisions.ChatRun{InChat: true}}
	r := New(Deps{RunThreads: threads})
	if res, refused, err := r.guardRunRead(WithRun(t.Context(), run), id); refused || err != nil {
		t.Errorf("a run of the chat = %+v, %v", res, err)
	}
	threads.read = revisions.ChatRun{}
	if res, refused, err := r.guardRunRead(WithRun(t.Context(), run), id); !refused || err != nil {
		t.Errorf("a run of another chat = %+v, %v", res, err)
	}
}

func TestAnAnswerNamesThreadsOnlyInAChat(t *testing.T) {
	t.Parallel()
	in := []string{threadRunID, threadRunID}
	if ids, _, ok := usedThreads(in, Run{ChatID: "c"}); !ok || len(ids) != 1 {
		t.Errorf("threads = %v, %v", ids, ok)
	}
	if _, _, ok := usedThreads(in, Run{}); ok {
		t.Error("an answer outside a chat named threads")
	}
	if _, _, ok := usedThreads([]string{"x"}, Run{ChatID: "c"}); ok {
		t.Error("a malformed id was taken")
	}
}

func TestAQuestionAboutADashboardMayStartThreads(t *testing.T) {
	t.Parallel()
	run := Run{Mode: ModeInvestigate, ChatID: "c", DashboardID: "d", StartsThreads: true}
	if message := writeScopeViolation(nameStartThreads, run, WriteScope{}, newObject(nil), nil); message != "" {
		t.Errorf("start_threads is refused: %s", message)
	}
}
