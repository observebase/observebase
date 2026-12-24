package runsession

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/revisions"
)

const maxMadeCalls = 200

type MadeCall struct {
	Key   string `json:"key"`
	Ended bool   `json:"ended,omitempty"`
}

func leavesATrace(name string) bool {
	return writesOutsideRun(name) || tools.CallsMCPSource(name)
}

func callKey(name string, input json.RawMessage) string {
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	var fields map[string]any
	canonical := []byte(input)
	if decoder.Decode(&fields) == nil {
		for field, value := range fields {
			if object, isObject := value.(map[string]any); value == nil || (isObject && len(object) == 0) {
				delete(fields, field)
			}
		}
		if encoded, err := json.Marshal(fields); err == nil {
			canonical = encoded
		}
	}
	sum := sha256.Sum256(append([]byte(name+"\n"), canonical...))
	return hex.EncodeToString(sum[:16])
}

func (s *State) noteCall(key string) {
	if len(s.Calls) >= maxMadeCalls {
		oldest := max(slices.IndexFunc(s.Calls, func(c MadeCall) bool { return c.Ended }), 0)
		s.Calls = slices.Delete(s.Calls, oldest, oldest+1)
	}
	s.Calls = append(s.Calls, MadeCall{Key: key})
}

func (s *State) noteCallEnded(key string, d dispatched) {
	at := slices.IndexFunc(s.Calls, func(c MadeCall) bool { return c.Key == key && !c.Ended })
	if at < 0 || d.err != nil {
		return
	}
	code := ""
	if d.res.IsError {
		code = refusalCode(d.content)
	}
	switch {
	case code == tools.ContextCodeSourceDown:
	case code != "" || d.res.OnlyRead:
		s.Calls = slices.Delete(s.Calls, at, at+1)
	default:
		s.Calls[at].Ended = true
	}
}

func (s *State) heldBy(epoch int) {
	if s.Holder == epoch {
		return
	}
	s.Holder = epoch
	s.Calls, s.Earlier = nil, distinctCalls(slices.Concat(s.Earlier, s.Calls))
}

func distinctCalls(calls []MadeCall) []MadeCall {
	var out []MadeCall
	for _, call := range calls {
		at := slices.IndexFunc(out, func(c MadeCall) bool { return c.Key == call.Key })
		if at < 0 {
			out = append(out, call)
		} else {
			out[at].Ended = out[at].Ended && call.Ended
		}
	}
	return out
}

func (sess *session) refuseRepeat(ctx context.Context, call Call, key string) *tools.Result {
	at := slices.IndexFunc(sess.state.Earlier, func(c MadeCall) bool { return c.Key == key })
	if at < 0 {
		return nil
	}
	earlier := sess.state.Earlier[at]
	sess.state.Earlier = slices.Delete(sess.state.Earlier, at, at+1)
	refused := tools.MayHaveRun(call.Name)
	if earlier.Ended {
		refused = tools.AlreadyRan(call.Name, sess.earlierResult(ctx, call))
	}
	return &refused
}

func (sess *session) earlierResult(ctx context.Context, call Call) string {
	if !tools.RecordsCall(call.Name) {
		return ""
	}
	run, err := revisions.LoadRun(ctx, sess.q, sess.id)
	if err != nil {
		return ""
	}
	steps, err := run.StepsWithCalls(ctx, sess.q)
	if err != nil {
		return ""
	}
	kept := func(input string) string { return callKey(call.Name, json.RawMessage(input)) }
	wanted := kept(revisions.NewStepCall(call.Input, nil).Input)
	for _, step := range slices.Backward(steps) {
		if step.Tool == call.Name && step.Status == "ok" && kept(step.Input) == wanted {
			return step.Output
		}
	}
	return ""
}
