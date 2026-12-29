package revisions

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func option(label string) QuestionOption {
	return QuestionOption{Label: label, Description: "What it means"}
}

func question(text string) Question {
	return Question{Label: "Environment", Question: text, Options: []QuestionOption{option("Production"), option("Staging")}}
}

func TestQuestionsThatAPersonCouldNotAnswerAreRefused(t *testing.T) {
	t.Parallel()
	with := func(change func(*Question)) []Question {
		q := question("Which one?")
		change(&q)
		return []Question{q}
	}
	for want, in := range map[string][]Question{
		"1 to 4 questions":       {},
		"label must be":          with(func(q *Question) { q.Label = " " }),
		"question must be":       with(func(q *Question) { q.Question = strings.Repeat("a", MaxQuestionRunes+1) }),
		"2 to 4 options":         with(func(q *Question) { q.Options = q.Options[:1] }),
		"description must be":    with(func(q *Question) { q.Options[0].Description = "" }),
		"only the first option":  with(func(q *Question) { q.Options[1].Recommended = true }),
		"two options have":       with(func(q *Question) { q.Options[1].Label = "Production" }),
		"repeats an earlier one": {question("Which one?"), question("which  ONE")},
	} {
		if _, err := CleanQuestions(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	if got, err := CleanQuestions([]Question{question(" Which one? ")}); err != nil || got[0].Question != "Which one?" {
		t.Errorf("a good question = %+v, %v", got, err)
	}
}

func TestAnswersMustFitTheirQuestions(t *testing.T) {
	t.Parallel()
	one, several := question("Which one?"), question("Which ones?")
	several.Multiple = true
	for name, tc := range map[string]struct {
		question Question
		answer   QuestionAnswer
		words    string
	}{
		"a choice":                {one, QuestionAnswer{Choices: []string{"Staging"}}, "Staging"},
		"own words":               {one, QuestionAnswer{Text: " both "}, "both"},
		"left to the agent":       {one, QuestionAnswer{DecideForMe: true}, "Decide for me"},
		"several and words":       {several, QuestionAnswer{Choices: []string{"Staging", "Production", "Staging"}, Text: "and mine"}, "Staging, Production, and mine"},
		"nothing":                 {one, QuestionAnswer{}, ""},
		"two choices of one":      {one, QuestionAnswer{Choices: []string{"Staging", "Production"}}, ""},
		"a choice and words":      {one, QuestionAnswer{Choices: []string{"Staging"}, Text: "x"}, ""},
		"a choice nobody offered": {one, QuestionAnswer{Choices: []string{"Moon"}}, ""},
		"decided and chosen":      {one, QuestionAnswer{Choices: []string{"Staging"}, DecideForMe: true}, ""},
	} {
		got, err := cleanAnswers([]Question{tc.question}, []QuestionAnswer{tc.answer})
		switch {
		case tc.words == "" && err == nil:
			t.Errorf("%s was taken", name)
		case tc.words != "" && (err != nil || got[0].words() != tc.words):
			t.Errorf("%s = %+v, %v", name, got, err)
		}
	}
	if _, err := cleanAnswers([]Question{one, several}, []QuestionAnswer{{DecideForMe: true}}); err == nil {
		t.Error("one answer to two questions was taken")
	}
}

func TestARunMayAskOnlyWhenAPersonStartedItFromAConversation(t *testing.T) {
	t.Parallel()
	asked := func(change func(*Run)) Run {
		run := Run{RunOrigin: runOriginUser, RunKind: "ask", RequestedByKind: "user", ConversationID: pgtype.UUID{Valid: true}, AssignedKind: string(AssignBuiltin)}
		run.Intent = string(IntentAsk)
		change(&run)
		return run
	}
	same := func(*Run) {}
	for name, tc := range map[string]struct {
		run   Run
		agent *AgentScope
		want  bool
	}{
		"Observer in a chat":        {asked(same), nil, true},
		"Observer in a thread":      {asked(func(r *Run) { r.RunOrigin = runOriginMention }), nil, true},
		"a task from another agent": {asked(func(r *Run) { r.RunOrigin = runOriginA2A }), nil, true},
		"an asked custom agent":     {asked(same), &AgentScope{Asked: true}, true},
		"Run now":                   {asked(same), &AgentScope{}, false},
		"a trigger":                 {asked(func(r *Run) { r.RunOrigin = runOriginAgent }), &AgentScope{TriggerID: "t"}, false},
		"a service account":         {asked(func(r *Run) { r.RequestedByKind = "service_account" }), nil, false},
		"no conversation":           {asked(func(r *Run) { r.ConversationID = pgtype.UUID{} }), nil, false},
		"a search":                  {asked(func(r *Run) { r.RunKind = KindSearch }), nil, false},
		"a suggestion":              {asked(func(r *Run) { r.Intent = string(IntentSuggest) }), nil, false},
		"a connected agent":         {asked(func(r *Run) { r.AssignedKind = string(AssignMCP) }), nil, false},
	} {
		if got := tc.run.mayAsk(tc.agent); got != tc.want {
			t.Errorf("%s may ask = %v", name, got)
		}
	}
}

func TestEveryLineOfAnAnswerIsQuotedUnderTheNameOfWhoGaveItAndWhen(t *testing.T) {
	questions := []Question{{Label: "Region"}, {Label: "Window"}}
	words := answersText(questions, []QuestionAnswer{{Choices: []string{"eu-west"}, Text: "and\n\nus-east"}, {DecideForMe: true}})
	got := saidBy("Ada", time.Date(2026, 12, 27, 15, 50, 0, 0, time.FixedZone("IST", 19800)), words)
	want := "\n\nAda answered on 27 December 2026 at 10:20 UTC:\n> - Region: eu-west, and\n> \n> us-east\n> - Window: Decide for me"
	if got != want {
		t.Errorf("the answer reads %q, want %q", got, want)
	}
}
