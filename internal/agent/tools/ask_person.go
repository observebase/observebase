package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	nameAskPerson      = revisions.AskPersonTool
	nameAnswerQuestion = "answer_question"

	codeQuestionRefused = "question_refused"
	codeAskedBefore     = "asked_before"

	maxSavedConversation = (revisions.MaxConversationBytes + 2) / 3 * 4

	descAskPerson = "Ask the user who started this run 1 to 4 questions, and wait for the answer. Ask only for what you can't read yourself and what changes the work: which of two services they mean, which environment, which way to fix it. Give 2 to 4 options for each question, put the one you recommend first and mark it recommended. The user can also type another answer or let you decide. Call it alone, before you save anything: the run stops here and continues with the answer as this call's result, which can take days. Never ask for permission with it: propose_action does that."

	schemaAskPerson = `{"type":"object","properties":{"questions":{"type":"array","minItems":1,"maxItems":4,"items":{"type":"object","properties":{` +
		`"label":{"type":"string","minLength":1,"maxLength":40,"description":"A few words that name the question, such as Environment."},` +
		`"question":{"type":"string","minLength":1,"maxLength":500,"description":"The question, in one or two sentences."},` +
		`"options":{"type":"array","minItems":2,"maxItems":4,"items":{"type":"object","properties":{` +
		`"label":{"type":"string","minLength":1,"maxLength":80,"description":"The choice, in a few words."},` +
		`"description":{"type":"string","minLength":1,"maxLength":200,"description":"What the choice means, in one line."},` +
		`"recommended":{"type":"boolean","description":"True on the first option when you recommend it."}},"required":["label","description"],"additionalProperties":false}},` +
		`"multiple":{"type":"boolean","description":"True when the user may choose more than one option."}},"required":["label","question","options"],"additionalProperties":false}}},"required":["questions"],"additionalProperties":false}`

	descAnswerQuestion = "Answer the question that a run of yours waits on, so that the run continues. get_run shows it in question: its questions with their options, and can_answer. Send one answer for each question, in their order: choices are option labels, text is an answer in your own words, and decide_for_me lets the agent choose. Give only what the user told you. Only the user who started the run can answer: anyone else gets forbidden on a run they can see and not_found on any other. A run that waits for no answer gives question_settled."

	schemaAnswerQuestion = `{"type":"object","properties":{` +
		`"id":{"type":"string","format":"uuid","description":"The run that waits, from get_run or list_runs."},` +
		`"answers":{"type":"array","minItems":1,"maxItems":4,"items":{"type":"object","properties":{` +
		`"choices":{"type":"array","maxItems":4,"items":{"type":"string","maxLength":80},"description":"Labels of the chosen options; more than one only when the question allows several."},` +
		`"text":{"type":"string","maxLength":2000,"description":"An answer in the user's own words."},` +
		`"decide_for_me":{"type":"boolean","description":"True lets the agent decide; send it without choices and text."}},"additionalProperties":false}}},"required":["id","answers"],"additionalProperties":false}`
)

var errRunQuestionsNotConfigured = errors.New("run questions are not configured")

type RunQuestions interface {
	AskPerson(ctx context.Context, id pgtype.UUID, claimEpoch int, questions []revisions.Question, conversation []byte) error
	AnswerQuestions(ctx context.Context, id pgtype.UUID, by auth.Principal, answers []revisions.QuestionAnswer) (revisions.Run, error)
}

type Asking struct {
	Alone        bool
	Conversation []byte
}

type askingKey struct{}

func WithAsking(ctx context.Context, a Asking) context.Context {
	return context.WithValue(ctx, askingKey{}, a)
}

func init() { registerEntries((*Registry).questionEntries) }

func (r *Registry) questionEntries() []entry {
	return []entry{
		{Tool{Name: nameAskPerson, Description: descAskPerson, InputSchema: json.RawMessage(schemaAskPerson), AgentOnly: true, ReadOnly: true, AsksPerson: true, MinRole: auth.RoleViewer}, r.askPerson},
		{Tool{Name: nameAnswerQuestion, Description: descAnswerQuestion, InputSchema: json.RawMessage(schemaAnswerQuestion), MinRole: auth.RoleViewer}, r.answerQuestion},
	}
}

type askedOut struct {
	Waiting bool `json:"waiting"`
}

func (r *Registry) askPerson(ctx context.Context, input json.RawMessage) (Result, error) {
	var in struct {
		Questions []revisions.Question `json:"questions"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	run, _ := RunFrom(ctx)
	asking, _ := ctx.Value(askingKey{}).(Asking)
	switch {
	case !run.MayAsk:
		return toolError(codeNotInThisRun, revisions.ErrMayNotAsk.Error()+"; choose yourself and say in the result what you assumed"), nil
	case !asking.Alone:
		return toolError(codeQuestionRefused, "call ask_person alone in its turn, and not from code"), nil
	case r.deps.RunQuestions == nil:
		return Result{}, errRunQuestionsNotConfigured
	}
	id, err := db.ParseUUID(run.RequestID)
	if err != nil {
		return Result{}, err
	}
	conversation := asking.Conversation
	if len(conversation) > revisions.MaxConversationBytes {
		conversation = nil
	}
	if err := r.deps.RunQuestions.AskPerson(ctx, id, run.ClaimEpoch, in.Questions, conversation); err != nil {
		return questionRefusal(err)
	}
	return success("Asked the user who started the run", askedOut{Waiting: true}), nil
}

func questionRefusal(err error) (Result, error) {
	var invalidQuestion *revisions.InvalidQuestionError
	var before *revisions.AskedBeforeError
	switch {
	case errors.As(err, &invalidQuestion):
		return invalid("%s", err.Error()), nil
	case errors.As(err, &before):
		return toolError(codeAskedBefore, fmt.Sprintf("this run already asked %q and the answer was: %s", before.Question, before.Answer)), nil
	case errors.Is(err, revisions.ErrMayNotAsk), errors.Is(err, revisions.ErrAskSettled), errors.Is(err, revisions.ErrAskLeaksAnswer):
		return toolError(codeQuestionRefused, err.Error()+"; choose yourself and say in the result what you assumed"), nil
	}
	return Result{}, err
}

func (r *Registry) answerQuestion(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Runs == nil || r.deps.RunQuestions == nil {
		return Result{}, errRunQuestionsNotConfigured
	}
	var in struct {
		ID      string                     `json:"id"`
		Answers []revisions.QuestionAnswer `json:"answers"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, err := db.ParseUUID(in.ID)
	if err != nil {
		return invalid("id must be a UUID"), nil
	}
	principal, _ := auth.FromContext(ctx)
	row, err := r.deps.RunQuestions.AnswerQuestions(ctx, id, principal, in.Answers)
	if err != nil {
		return runFailure(ctx, err)
	}
	return r.startedRun(ctx, row.ID, principal, "Answered the question of run "+id.String())
}
