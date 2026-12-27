package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

type runQuestion struct {
	State     string        `json:"state"`
	Questions []askedOfUser `json:"questions"`
	CanAnswer bool          `json:"can_answer"`
}

type askedOfUser struct {
	Label    string `json:"label"`
	Question string `json:"question"`
	Options  []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
		Recommended bool   `json:"recommended"`
	} `json:"options"`
	Multiple bool `json:"multiple"`
}

type givenAnswer struct {
	Choices     []string `json:"choices,omitempty"`
	Text        string   `json:"text,omitempty"`
	DecideForMe bool     `json:"decide_for_me,omitempty"`
}

func (r agentRequest) asks() bool {
	return r.Question != nil && r.Question.State == "open"
}

func (q runQuestion) text() string {
	var lines []string
	for i, asked := range q.Questions {
		lines = append(lines, fmt.Sprintf("%d. %s: %s", i+1, text(asked.Label), text(asked.Question)))
		for _, o := range asked.Options {
			label := text(o.Label)
			if o.Recommended {
				label += " (recommended)"
			}
			lines = append(lines, "   - "+label+": "+text(o.Description))
		}
	}
	return strings.Join(lines, "\n")
}

func (q askedOfUser) has(label string) bool {
	for _, o := range q.Options {
		if o.Label == label {
			return true
		}
	}
	return false
}

func (q askedOfUser) answer(given string) givenAnswer {
	if q.has(given) {
		return givenAnswer{Choices: []string{given}}
	}
	var choices []string
	for part := range strings.SplitSeq(given, ",") {
		choices = append(choices, strings.TrimSpace(part))
	}
	if q.Multiple && !slices.ContainsFunc(choices, func(c string) bool { return !q.has(c) }) {
		return givenAnswer{Choices: choices}
	}
	return givenAnswer{Text: given}
}

func (a *app) answerQuestionCommand() *cobra.Command {
	var given []string
	var decide bool
	cmd := &cobra.Command{
		Use:   "answer-question <run-id>",
		Short: "Answer the question an agent run waits on",
		Long:  "answer-question gives a waiting run of yours the answer it asked for, so that it continues.\nSend one --answer for each question, in their order: the label of an option, several labels with commas between them when the question allows more than one, or an answer in your own words.\n--decide-for-me lets the agent decide every question you gave no --answer.\nobservebase status shows the questions; only the user who started the run can answer.",
		Args:  exactArgs(1, "one run id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			if len(given) == 0 && !decide {
				return usagef("give --answer for each question, or --decide-for-me")
			}
			return a.runAnswerQuestion(cmd, id, given, decide)
		},
	}
	cmd.Flags().StringArrayVar(&given, "answer", nil, "the answer to the next question: an option's label or your own words")
	cmd.Flags().BoolVar(&decide, "decide-for-me", false, "let the agent decide the questions without an --answer")
	return cmd
}

func (a *app) runAnswerQuestion(cmd *cobra.Command, id string, given []string, decide bool) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.get(cmd.Context(), "runs/"+id, nil)
	if err != nil {
		return err
	}
	read, err := decode[requestEnvelope](data)
	if err != nil {
		return err
	}
	if !read.Request.asks() {
		return fmt.Errorf("run %s waits for no answer", id)
	}
	body, err := answersFor(read.Request.Question.Questions, given, decide)
	if err != nil {
		return err
	}
	data, err = c.do(cmd.Context(), http.MethodPost, "runs/"+id+"/question/answer", nil, body)
	if err != nil {
		return answerQuestionError(err, id)
	}
	answered, err := decode[requestEnvelope](data)
	if err != nil {
		return err
	}
	out := a.output()
	if a.json {
		out.body(data)
		return nil
	}
	printRequest(out, answered.Request)
	return nil
}

func answersFor(questions []askedOfUser, given []string, decide bool) ([]byte, error) {
	if len(given) > len(questions) || len(given) < len(questions) && !decide {
		return nil, usagef("the agent asked %d questions and you gave %d answers; add --decide-for-me to leave the rest to the agent", len(questions), len(given))
	}
	answers := make([]givenAnswer, len(questions))
	for i, q := range questions {
		if i < len(given) {
			answers[i] = q.answer(given[i])
		} else {
			answers[i] = givenAnswer{DecideForMe: true}
		}
	}
	encoded, err := json.Marshal(map[string]any{"answers": answers})
	if err != nil {
		return nil, fmt.Errorf("encode the answers: %w", err)
	}
	return encoded, nil
}

func answerQuestionError(err error, id string) error {
	var api *apiError
	if errors.As(err, &api) {
		switch {
		case api.status == http.StatusForbidden:
			return fmt.Errorf("only the user who started run %s can answer its question", id)
		case api.code == "question_settled":
			return fmt.Errorf("run %s waits for no answer", id)
		}
	}
	return err
}
