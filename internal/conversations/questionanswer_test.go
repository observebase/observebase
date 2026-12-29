package conversations_test

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/studio"
)

var answeredAloud = regexp.MustCompile(`\n\nada answered on \d{1,2} \w+ \d{4} at \d{2}:\d{2} UTC:\n> eu-west$`)

type askedMessage struct {
	Body  string `json:"body"`
	Actor struct {
		RunID *string `json:"run_id"`
	} `json:"actor"`
	Question *revisions.QuestionView `json:"question"`
	Thread   *struct {
		Question *struct {
			Text string `json:"text"`
		} `json:"question"`
	} `json:"thread"`
}

func (w *world) runAsks(t *testing.T, run pgtype.UUID) {
	t.Helper()
	w.exec(t, `UPDATE runs SET state = 'running', attempt = 1, claim_epoch = 1, started_at = now(), lease_until = now() + interval '1 minute' WHERE id = $1`, run)
	questions := []revisions.Question{{Label: "Region", Question: "Which region?", Options: []revisions.QuestionOption{
		{Label: "eu-west", Description: "Ireland", Recommended: true}, {Label: "us-east", Description: "Virginia"},
	}}}
	if err := w.queue.AskPerson(t.Context(), run, 1, questions, []byte("private words")); err != nil {
		t.Fatal(err)
	}
}

func (w *world) chatMessages(t *testing.T, as, chat, query string) []askedMessage {
	t.Helper()
	rec := w.api.do(t, as, http.MethodGet, "/api/v1/chats/"+chat+"/messages"+query, "")
	wantStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), "private words") {
		t.Error("the saved conversation is in the chat")
	}
	return decode[struct {
		Messages []askedMessage `json:"messages"`
	}](t, rec).Messages
}

func (w *world) replyOf(t *testing.T, run string) string {
	t.Helper()
	return w.text(t, `SELECT r.state || '|' || q.state || '|' || coalesce(q.reply, '') FROM runs r JOIN run_questions q ON q.run_id = r.id WHERE r.id = $1`, id(t, run))
}

func TestAMessageInTheMainChatAnswersItsOpenQuestion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	chat, _ := w.privateChat(t, ed)
	first := w.postTo(t, "ed", chat, `{"body":"Why is checkout slow?"}`, http.StatusCreated)
	w.runAsks(t, id(t, first.Run.ID))

	latest := w.chatMessages(t, "ed", chat, "")[0]
	if latest.Question == nil || !latest.Question.CanAnswer || latest.Question.State != revisions.QuestionOpen || latest.Actor.RunID == nil || !strings.Contains(latest.Body, "eu-west (recommended): Ireland") {
		t.Fatalf("the question in the chat = %+v", latest)
	}

	const body = `{"body":"The one in Ireland","client_id":"0190a5c0-0000-7000-8000-0000000000d7"}`
	answer := w.postTo(t, "ed", chat, body, http.StatusCreated)
	if answer.Run == nil || answer.Run.ID != first.Run.ID || answer.Run.Status != "queued" || answer.ThreadID != nil {
		t.Fatalf("the answer = %+v", answer)
	}
	if got := w.replyOf(t, first.Run.ID); got != "queued|answered|The one in Ireland" {
		t.Errorf("the run = %q", got)
	}
	if again := w.postTo(t, "ed", chat, body, http.StatusOK); !again.Replayed || again.MessageID != answer.MessageID {
		t.Errorf("the same answer again = %+v", again)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE data::text LIKE '%Ireland%' OR data::text LIKE '%Which region%'`); n != 0 {
		t.Errorf("%d events hold the question or its answer", n)
	}
}

func TestAThreadsQuestionLeavesTheMainChatFreeAndIsAnsweredInTheThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	chat, turn := w.privateChat(t, ed)
	inThread := `"thread_id":"` + turn.String() + `"`
	first := w.postTo(t, "ed", chat, `{"body":"And payments?",`+inThread+`}`, http.StatusCreated)
	w.runAsks(t, id(t, first.Run.ID))

	other := w.postTo(t, "ed", chat, `{"body":"Something else"}`, http.StatusCreated)
	if other.Run == nil || other.Run.ID == first.Run.ID || w.replyOf(t, first.Run.ID) != "input_required|open|" {
		t.Fatalf("a message in the main chat = %+v, and the thread's run is %s", other, w.replyOf(t, first.Run.ID))
	}
	waiting := false
	for _, m := range w.chatMessages(t, "ed", chat, "") {
		waiting = waiting || m.Thread != nil && m.Thread.Question != nil && strings.HasPrefix(m.Thread.Question.Text, "Which region?")
	}
	if !waiting {
		t.Error("the thread does not show that it waits")
	}
	answer := w.postTo(t, "ed", chat, `{"body":"us-east",`+inThread+`}`, http.StatusCreated)
	if answer.Run == nil || answer.Run.ID != first.Run.ID || w.replyOf(t, first.Run.ID) != "queued|answered|us-east" {
		t.Errorf("the answer = %+v, the run is %s", answer, w.replyOf(t, first.Run.ID))
	}
}

func TestInAGroupDiscussionOnlyTheAskerAnswersAndEveryoneSeesTheAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada, bob := w.user(t, "ada", auth.RoleEditor), w.user(t, "bob", auth.RoleEditor)
	board := w.dashboard(t, ada, w.general, "Checkout")
	thread, run := w.asked(t, "ada", board, "@observer why is it slow?")
	w.runAsks(t, run)
	listed := "target=dashboard:" + board.String()
	if !w.asking(t, "ada", listed) || w.asking(t, "bob", listed) {
		t.Errorf("asking: ada %v, bob %v", w.asking(t, "ada", listed), w.asking(t, "bob", listed))
	}
	choice := []revisions.QuestionAnswer{{Choices: []string{"eu-west"}}}
	if _, err := w.queue.AnswerQuestions(ctxAs(t, bob), run, bob, choice); !errors.Is(err, revisions.ErrNotAskedOfYou) {
		t.Errorf("bob's answer = %v", err)
	}
	w.reply(t, "bob", thread, `{"body":"I think us-east"}`)
	if got := w.replyOf(t, run.String()); got != "input_required|open|" {
		t.Fatalf("after bob's reply the run is %s", got)
	}
	if _, err := w.queue.AnswerQuestions(ctxAs(t, ada), run, ada, choice); err != nil {
		t.Fatal(err)
	}
	var shown *revisions.QuestionView
	rec := w.api.do(t, "bob", http.MethodGet, "/api/v1/threads/"+thread+"/messages", "")
	wantStatus(t, rec, http.StatusOK)
	for _, m := range decode[struct {
		Messages []askedMessage `json:"messages"`
	}](t, rec).Messages {
		if m.Question != nil {
			shown = m.Question
			if !answeredAloud.MatchString(m.Body) {
				t.Errorf("the question reads %q", m.Body)
			}
		}
	}
	if shown == nil || shown.CanAnswer || shown.State != revisions.QuestionAnswered || shown.AnsweredBy == nil || shown.AnsweredBy.ID != ada.ID {
		t.Errorf("bob sees %+v", shown)
	}
}

func TestAReplyOfTheAskerInACommentThreadAnswersTheQuestion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "ada", auth.RoleEditor)
	board := w.dashboard(t, ada, w.general, "Checkout")
	thread, run := w.asked(t, "ada", board, "@observer why is it slow?")
	w.runAsks(t, run)
	got := w.reply(t, "ada", thread, `{"body":"us-east"}`)
	if got.Message.Run == nil || got.Message.Run.ID != run.String() || w.replyOf(t, run.String()) != "queued|answered|us-east" {
		t.Errorf("the reply = %+v, the run is %s", got.Message, w.replyOf(t, run.String()))
	}
}

func (w *world) customAgentAsks(t *testing.T) (agent pgtype.UUID, chat, run string) {
	t.Helper()
	ada := w.user(t, "Ada", auth.RoleEditor)
	agent, _ = w.customAgent(t, "Watcher", ada, w.observation(t, ada, w.general, "Watcher"))
	w.exec(t, `UPDATE agents SET monthly_cap_usd = 2 WHERE id = $1`, agent)
	chat = w.ownAgentChat(t, "Ada", agent)
	run = w.postTo(t, "Ada", chat, `{"body":"What moved overnight?"}`, http.StatusCreated).Run.ID
	w.runAsks(t, id(t, run))
	return agent, chat, run
}

func (w *world) agentState(t *testing.T, agent pgtype.UUID) string {
	t.Helper()
	return w.text(t, `SELECT state FROM agents WHERE id = $1`, agent)
}

func (w *world) answerAsAda(t *testing.T, chat, run string) {
	t.Helper()
	if answer := w.postTo(t, "Ada", chat, `{"body":"eu-west"}`, http.StatusCreated); answer.Run == nil || answer.Run.ID != run {
		t.Fatalf("the answer = %+v, want it to continue the run", answer)
	}
}

func TestARunThatWaitedForAnAnswerGoesOnAfterTheMonthlyBudgetWasSpent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	agent, chat, run := w.customAgentAsks(t)
	w.exec(t, `UPDATE runs SET session = '{"attempt":1,"live":{"cost_usd":3,"model_calls":2}}' WHERE id = $1`, run)
	if err := w.custom.EnforceBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := w.agentState(t, agent); got != string(studio.StatePausedBudget) {
		t.Fatalf("the agent is %s while its run waits, want %s", got, studio.StatePausedBudget)
	}

	w.answerAsAda(t, chat, run)
	if err := w.custom.EnforceBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := w.agentState(t, agent); got != string(studio.StatePausedBudget) {
		t.Errorf("the agent is %s once the run is answered, want what the run spent to count still", got)
	}
	claimed, found, err := w.queue.Claim(t.Context(), revisions.Claimant{Kind: revisions.AssignBuiltin})
	if err != nil || !found || claimed.Request.ID != run {
		t.Fatalf("claimed %+v, %v, %v; want the answered run", claimed.Request, found, err)
	}
}

func TestARunThatWaitedForAnAnswerEndsWhenItsAgentWasPaused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	agent, chat, run := w.customAgentAsks(t)
	w.exec(t, `UPDATE agents SET state = 'paused' WHERE id = $1`, agent)

	w.answerAsAda(t, chat, run)
	if claimed, found, err := w.queue.Claim(t.Context(), revisions.Claimant{Kind: revisions.AssignBuiltin}); err != nil || found {
		t.Fatalf("claimed %+v, %v; want no run of a paused agent", claimed.Request, err)
	}
	if got := w.text(t, `SELECT state || '|' || failure_code || '|' || error FROM runs WHERE id = $1`, run); got != "failed|requester_forbidden|Watcher is paused, so this run ended" {
		t.Errorf("the run = %q", got)
	}
}
