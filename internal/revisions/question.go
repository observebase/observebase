package revisions

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	MaxQuestions            = 4
	MinQuestionOptions      = 2
	MaxQuestionOptions      = 4
	MaxQuestionLabelRunes   = 40
	MaxQuestionRunes        = 500
	MaxOptionLabelRunes     = 80
	MaxOptionRunes          = 200
	MaxQuestionAnswerRunes  = 2000
	MaxConversationBytes    = 1 << 20
	QuestionWaitDays        = 7
	noAnswerText            = "No answer"
	decidedByAgentText      = "Decide for me"
	recommendedOptionSuffix = " (recommended)"
)

type QuestionState string

const (
	QuestionOpen      QuestionState = "open"
	QuestionAnswered  QuestionState = "answered"
	QuestionWithdrawn QuestionState = "withdrawn"
	QuestionExpired   QuestionState = "expired"
)

type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Recommended bool   `json:"recommended"`
}

type Question struct {
	Label    string           `json:"label"`
	Question string           `json:"question"`
	Options  []QuestionOption `json:"options"`
	Multiple bool             `json:"multiple"`
}

type QuestionAnswer struct {
	Choices     []string `json:"choices"`
	Text        string   `json:"text"`
	DecideForMe bool     `json:"decide_for_me"`
}

type Asked struct {
	ID             pgtype.UUID
	RunID          pgtype.UUID
	MessageID      pgtype.UUID
	State          QuestionState
	Questions      []Question
	Answers        []QuestionAnswer
	Reply          string
	AskedAt        time.Time
	ExpiresAt      time.Time
	SettledAt      time.Time
	AnsweredByID   pgtype.UUID
	AnsweredByName string
	Requester      auth.Principal
	Thread         *AskingThread
}

type AskingThread struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type InvalidQuestionError struct{ Message string }

func (e *InvalidQuestionError) Error() string { return e.Message }

func invalidQuestion(format string, args ...any) error {
	return &InvalidQuestionError{Message: fmt.Sprintf(format, args...)}
}

func tooLong(text string, limit int) bool {
	return utf8.RuneCountInString(text) > limit
}

func CleanQuestions(in []Question) ([]Question, error) {
	if len(in) == 0 || len(in) > MaxQuestions {
		return nil, invalidQuestion("questions must hold 1 to %d questions", MaxQuestions)
	}
	out := make([]Question, len(in))
	for i, q := range in {
		cleaned, err := cleanQuestion(q)
		if err != nil {
			return nil, fmt.Errorf("question %d: %w", i+1, err)
		}
		if slices.ContainsFunc(out[:i], func(earlier Question) bool { return sameQuestion(earlier.Question, cleaned.Question) }) {
			return nil, invalidQuestion("question %d repeats an earlier one", i+1)
		}
		out[i] = cleaned
	}
	return out, nil
}

func cleanQuestion(q Question) (Question, error) {
	q.Label, q.Question = strings.TrimSpace(q.Label), strings.TrimSpace(q.Question)
	switch {
	case q.Label == "" || tooLong(q.Label, MaxQuestionLabelRunes):
		return Question{}, invalidQuestion("label must be 1 to %d characters", MaxQuestionLabelRunes)
	case q.Question == "" || tooLong(q.Question, MaxQuestionRunes):
		return Question{}, invalidQuestion("question must be 1 to %d characters", MaxQuestionRunes)
	case len(q.Options) < MinQuestionOptions || len(q.Options) > MaxQuestionOptions:
		return Question{}, invalidQuestion("options must hold %d to %d options", MinQuestionOptions, MaxQuestionOptions)
	}
	options := make([]QuestionOption, len(q.Options))
	for i, o := range q.Options {
		o.Label, o.Description = strings.TrimSpace(o.Label), strings.TrimSpace(o.Description)
		switch {
		case o.Label == "" || tooLong(o.Label, MaxOptionLabelRunes):
			return Question{}, invalidQuestion("an option's label must be 1 to %d characters", MaxOptionLabelRunes)
		case o.Description == "" || tooLong(o.Description, MaxOptionRunes):
			return Question{}, invalidQuestion("an option's description must be 1 to %d characters", MaxOptionRunes)
		case o.Recommended && i > 0:
			return Question{}, invalidQuestion("only the first option can be recommended; put the option you recommend first")
		case slices.ContainsFunc(options[:i], func(earlier QuestionOption) bool { return earlier.Label == o.Label }):
			return Question{}, invalidQuestion("two options have the label %q", o.Label)
		}
		options[i] = o
	}
	q.Options = options
	return q, nil
}

func sameQuestion(a, b string) bool {
	normal := func(s string) string {
		return strings.TrimRight(strings.Join(strings.Fields(strings.ToLower(s)), " "), "?!. ")
	}
	return normal(a) == normal(b)
}

func cleanAnswers(questions []Question, in []QuestionAnswer) ([]QuestionAnswer, error) {
	if len(in) != len(questions) {
		return nil, invalidQuestion("answers must hold one answer for each of the %d questions, in their order", len(questions))
	}
	out := make([]QuestionAnswer, len(in))
	for i, a := range in {
		cleaned, err := cleanAnswer(questions[i], a)
		if err != nil {
			return nil, fmt.Errorf("answer %d: %w", i+1, err)
		}
		out[i] = cleaned
	}
	return out, nil
}

func cleanAnswer(q Question, a QuestionAnswer) (QuestionAnswer, error) {
	a.Text = strings.TrimSpace(a.Text)
	answered := len(a.Choices) > 0 || a.Text != ""
	switch {
	case a.DecideForMe && answered:
		return QuestionAnswer{}, invalidQuestion("decide_for_me goes without choices and text")
	case !a.DecideForMe && !answered:
		return QuestionAnswer{}, invalidQuestion("give choices, text or decide_for_me")
	case !q.Multiple && len(a.Choices) > 1:
		return QuestionAnswer{}, invalidQuestion("this question takes one choice")
	case !q.Multiple && len(a.Choices) == 1 && a.Text != "":
		return QuestionAnswer{}, invalidQuestion("this question takes a choice or text, not both")
	case tooLong(a.Text, MaxQuestionAnswerRunes):
		return QuestionAnswer{}, invalidQuestion("text must be at most %d characters", MaxQuestionAnswerRunes)
	}
	choices := make([]string, 0, len(a.Choices))
	for _, choice := range a.Choices {
		if !slices.ContainsFunc(q.Options, func(o QuestionOption) bool { return o.Label == choice }) {
			return QuestionAnswer{}, invalidQuestion("%q is not the label of an option", choice)
		}
		if !slices.Contains(choices, choice) {
			choices = append(choices, choice)
		}
	}
	a.Choices = choices
	return a, nil
}

func questionsText(questions []Question) string {
	blocks := make([]string, len(questions))
	for i, q := range questions {
		lines := []string{q.Question}
		for _, o := range q.Options {
			label := o.Label
			if o.Recommended {
				label += recommendedOptionSuffix
			}
			lines = append(lines, "- "+label+": "+o.Description)
		}
		blocks[i] = strings.Join(lines, "\n")
	}
	return strings.Join(blocks, "\n\n")
}

func (a QuestionAnswer) words() string {
	if a.DecideForMe {
		return decidedByAgentText
	}
	parts := slices.Clone(a.Choices)
	if a.Text != "" {
		parts = append(parts, a.Text)
	}
	return strings.Join(parts, ", ")
}

func answersText(questions []Question, answers []QuestionAnswer) string {
	if len(answers) == 1 {
		return answers[0].words()
	}
	lines := make([]string, len(answers))
	for i, a := range answers {
		lines[i] = "- " + questions[i].Label + ": " + a.words()
	}
	return strings.Join(lines, "\n")
}

func saidBy(name string, at time.Time, words string) string {
	return "\n\n" + name + " answered on " + at.UTC().Format("2 January 2006 at 15:04 UTC") + ":\n> " + strings.ReplaceAll(words, "\n", "\n> ")
}

func (a Asked) answerTo(question string) (string, bool) {
	at := slices.IndexFunc(a.Questions, func(q Question) bool { return sameQuestion(q.Question, question) })
	switch {
	case at < 0:
		return "", false
	case at < len(a.Answers):
		return a.Answers[at].words(), true
	case a.Reply != "":
		return a.Reply, true
	}
	return noAnswerText, true
}

func (a Asked) Waited() time.Duration {
	if a.SettledAt.IsZero() {
		return 0
	}
	return a.SettledAt.Sub(a.AskedAt)
}

func askedOf(row dbsqlc.ListRunQuestionsRow) (Asked, error) {
	out := Asked{
		ID: row.ID, RunID: row.RunID, MessageID: row.MessageID, State: QuestionState(row.State), Reply: row.Reply.String,
		AskedAt: row.AskedAt.Time.UTC(), ExpiresAt: row.ExpiresAt.Time.UTC(), AnsweredByID: row.AnsweredByID, AnsweredByName: row.AnsweredByName.String,
		Requester: auth.Principal{Kind: auth.PrincipalKind(row.RequestedByKind), ID: row.RequestedByID.String()},
	}
	if row.StartedThreadID.Valid {
		out.Thread = &AskingThread{ID: row.StartedThreadID.String(), Title: row.StartedThreadTitle}
	}
	if row.SettledAt.Valid {
		out.SettledAt = row.SettledAt.Time.UTC()
	}
	if err := json.Unmarshal(row.Questions, &out.Questions); err != nil {
		return Asked{}, errors.New("decode the questions of a run")
	}
	if len(row.Answers) > 0 {
		if err := json.Unmarshal(row.Answers, &out.Answers); err != nil {
			return Asked{}, errors.New("decode the answers of a run")
		}
	}
	return out, nil
}
