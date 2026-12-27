package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

type fakeRunQuestions struct {
	err          error
	asked        int
	conversation []byte
}

func (f *fakeRunQuestions) AskPerson(_ context.Context, _ pgtype.UUID, _ int, _ []revisions.Question, conversation []byte) error {
	f.asked++
	f.conversation = conversation
	return f.err
}

func (f *fakeRunQuestions) AnswerQuestions(context.Context, pgtype.UUID, auth.Principal, []revisions.QuestionAnswer) (revisions.Run, error) {
	return revisions.Run{}, f.err
}

func TestAskPersonIsRefusedWithAReasonTheAgentCanActOn(t *testing.T) {
	t.Parallel()
	broken := errors.New("postgres is gone")
	for name, tc := range map[string]struct {
		mayNot  bool
		crowded bool
		refusal error
		failed  error
		code    string
		asked   int
	}{
		"a run that may ask":     {asked: 1},
		"a scheduled run":        {mayNot: true, code: codeNotInThisRun},
		"beside another call":    {crowded: true, code: codeQuestionRefused},
		"a question asked twice": {refusal: &revisions.AskedBeforeError{Question: "Which one?", Answer: "Staging"}, code: codeAskedBefore, asked: 1},
		"a bad question":         {refusal: &revisions.InvalidQuestionError{Message: "label"}, code: codeInvalidRequest, asked: 1},
		"a run told to conclude": {refusal: revisions.ErrAskSettled, code: codeQuestionRefused, asked: 1},
		"a failed server":        {refusal: broken, failed: broken, asked: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			questions := &fakeRunQuestions{err: tc.refusal}
			r := New(Deps{RunQuestions: questions})
			ctx := WithRun(t.Context(), Run{RequestID: "01a264bc-a787-7d32-88a7-77d7f063624a", ClaimEpoch: 3, MayAsk: !tc.mayNot})
			ctx = WithAsking(ctx, Asking{Alone: !tc.crowded, Conversation: []byte("words")})
			res, err := r.askPerson(ctx, json.RawMessage(`{"questions":[{"label":"a","question":"b","options":[]}]}`))
			if !errors.Is(err, tc.failed) || questions.asked != tc.asked {
				t.Fatalf("err = %v, asked %d", err, questions.asked)
			}
			if tc.asked == 1 && string(questions.conversation) != "words" {
				t.Errorf("the conversation arrived as %q", questions.conversation)
			}
			if tc.failed == nil && (res.IsError != (tc.code != "") || !strings.Contains(fmt.Sprint(res.Content), tc.code)) {
				t.Errorf("result = %+v, want code %q", res, tc.code)
			}
		})
	}
}

func TestAskPersonDropsAConversationThatIsTooLarge(t *testing.T) {
	t.Parallel()
	questions := &fakeRunQuestions{}
	ctx := WithRun(t.Context(), Run{RequestID: "01a264bc-a787-7d32-88a7-77d7f063624a", MayAsk: true})
	ctx = WithAsking(ctx, Asking{Alone: true, Conversation: make([]byte, revisions.MaxConversationBytes+1)})
	if _, err := New(Deps{RunQuestions: questions}).askPerson(ctx, json.RawMessage(`{"questions":[]}`)); err != nil || questions.asked != 1 || questions.conversation != nil {
		t.Errorf("asked %d times with %d bytes, %v", questions.asked, len(questions.conversation), err)
	}
}

func TestAskPersonIsOfferedOnlyToARunThatMayAsk(t *testing.T) {
	t.Parallel()
	tool := toolByName(t, registry(false), nameAskPerson)
	for _, run := range runShapes() {
		if got := tool.OfferedInRun(run); got != run.MayAsk {
			t.Errorf("ask_person offered = %v in %+v", got, run)
		}
	}
	if !tool.OfferedInRun(Run{Mode: ModeInvestigate, MayAsk: true, CustomAgent: "a", Tools: []string{"query_datasource"}}) {
		t.Error("a custom agent's tool list hides ask_person")
	}
}
