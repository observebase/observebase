package inbound_test

import (
	"testing"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/inbound"
	"github.com/observebase/observebase/internal/a2a/serve"
)

func TestAMessageToATaskThatWaitsAnswersItsQuestion(t *testing.T) {
	t.Parallel()
	runs := newRuns()
	runs.runs["r1"] = &inbound.Run{ID: "r1", ThreadID: "c1", State: inbound.RunWaiting, Question: "Which region?"}
	tasks := inbound.New(runs)
	waiting, err := tasks.Get(t.Context(), "r1")
	if err != nil || waiting.State != a2a.StateInputRequired || waiting.Message != "Which region?" {
		t.Fatalf("the task = %+v, %v", waiting, err)
	}
	if _, err := tasks.Continue(t.Context(), serve.Message{TaskID: "r1"}); err == nil {
		t.Error("an empty answer was taken")
	}
	went, err := tasks.Continue(t.Context(), serve.Message{TaskID: "r1", Text: "eu-west"})
	if err != nil || went.ID != "r1" || went.State != a2a.StateSubmitted || len(runs.replies) != 1 || runs.replies[0] != "eu-west" || len(runs.starts) != 0 {
		t.Errorf("the task went on as %+v, %v, with replies %v and %d new runs", went, err, runs.replies, len(runs.starts))
	}
}
