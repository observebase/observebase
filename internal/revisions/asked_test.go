package revisions

import (
	"slices"
	"testing"
)

func TestAParkedRunMovesOnlyByAnAnswerOrAnEnd(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		from   State
		action Action
		to     State
	}{
		{StateRunning, ActionAwaitInput, StateInputRequired},
		{StateInputRequired, ActionAnswer, StateQueued},
		{StateInputRequired, ActionCancel, StateCanceled},
		{StateInputRequired, ActionExpire, StateFailed},
	} {
		move, ok := RunMachine.Find(c.from, c.action)
		if !ok || !slices.Contains(move.To, c.to) {
			t.Errorf("%s from %s = %+v, %v; want a move to %s", c.action, c.from, move, ok, c.to)
		}
	}
	for _, from := range []State{StateQueued, StateCanceling, StateSucceeded, StateFailed, StateCanceled} {
		if _, ok := RunMachine.Find(from, ActionAwaitInput); ok {
			t.Errorf("a run in %s can park", from)
		}
	}
	if slices.Contains(RunMachine.From(ActionClaim), string(StateInputRequired)) {
		t.Error("a parked run can be claimed before it is answered")
	}
}

func TestAParkedRunReadsAsRunning(t *testing.T) {
	t.Parallel()
	if got := StateInputRequired.Status(); got != StatusRunning {
		t.Errorf("status of a parked run = %s, want %s", got, StatusRunning)
	}
}
