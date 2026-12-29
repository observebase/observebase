package cli

import (
	"fmt"
	"slices"
)

const (
	runSucceeded = "succeeded"
	runCanceled  = "canceled"
)

type runStateView struct {
	word    string
	settled bool
}

var runStates = map[string]runStateView{
	"queued":         {word: "Queued"},
	"running":        {word: "Running"},
	"canceling":      {word: "Stopping"},
	"input_required": {word: "Waiting for input"},
	runSucceeded:     {word: "Done", settled: true},
	"failed":         {word: "Failed", settled: true},
	runCanceled:      {word: "Canceled", settled: true},
}

func requestStateWord(state string) string {
	if view, ok := runStates[state]; ok {
		return view.word
	}
	return text(state)
}

func runInFlight(state string) bool {
	view, known := runStates[state]
	return known && !view.settled
}

func (r agentRequest) nextStep() string {
	allowed := func(action string) bool { return slices.Contains(r.AllowedActions, action) }
	switch {
	case r.asks():
		return r.Question.text() + fmt.Sprintf("\nAnswer it: observebase answer-question %s", text(r.ID))
	case allowed("continue") && allowed("keep_build"):
		return fmt.Sprintf("Save it in the browser, or continue it: observebase continue %s", text(r.ID))
	case allowed("continue"):
		return fmt.Sprintf("Continue it: observebase continue %s", text(r.ID))
	case allowed("retry") && r.State != runSucceeded:
		return fmt.Sprintf("Run it again: observebase retry %s", text(r.ID))
	}
	return ""
}

func (r agentRequest) waiting() string {
	if r.WaitsUntil == nil {
		return ""
	}
	agent := "its agent"
	if r.AssignedTo != nil && r.AssignedTo.Name != nil {
		agent = text(*r.AssignedTo.Name)
	}
	return fmt.Sprintf("Waiting for %s to take it, until %s", agent, text(*r.WaitsUntil))
}

func (r agentRequest) notes() []string {
	var notes []string
	if r.QueuePosition != nil {
		notes = append(notes, fmt.Sprintf("Queued, position %d", *r.QueuePosition))
	}
	if waiting := r.waiting(); waiting != "" {
		notes = append(notes, waiting)
	}
	if r.ContinuedBy != nil {
		notes = append(notes, fmt.Sprintf("Continued by %s", text(*r.ContinuedBy)))
	}
	if r.RetriedBy != nil {
		notes = append(notes, fmt.Sprintf("Retried by %s", text(*r.RetriedBy)))
	}
	if step := r.nextStep(); step != "" {
		notes = append(notes, step)
	}
	return notes
}

func (r agentRequest) failure() error {
	if r.asks() {
		return &runEnded{id: r.ID, state: r.State, message: "the agent waits for your answer\n" + r.nextStep()}
	}
	reason := "the agent gave no reason"
	if r.Error != nil && *r.Error != "" {
		reason = text(*r.Error)
	}
	ending := "failed"
	if r.State == runCanceled {
		ending = runCanceled
	}
	message := fmt.Sprintf("observebase %s: %s", ending, reason)
	if step := r.nextStep(); step != "" {
		message += "\n" + step
	}
	return &runEnded{id: r.ID, state: r.State, message: message}
}

type runEnded struct {
	id      string
	state   string
	message string
}

func (e *runEnded) Error() string { return e.message }

type interruptedWait struct{ id string }

func (e interruptedWait) Error() string {
	return "still running on the server: observebase status " + e.id
}

func (e interruptedWait) Unwrap() error { return errInterrupted }
