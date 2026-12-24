package contract

import (
	"time"
)

type claimed struct {
	runID, token   string
	attempt, epoch int
	offer          map[string]any
}

func num(v any) int {
	f, _ := v.(float64)
	return int(f)
}

func (s *stack) claimAs(worker string, wantRun string) claimed {
	s.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		offer := s.mustTool(worker, "claim_run", map[string]any{"wait_seconds": 2})
		run, _ := offer["run"].(map[string]any)
		if run != nil {
			c := claimed{runID: run["id"].(string), attempt: num(run["attempt"]), epoch: num(run["claim_epoch"]), offer: offer}
			if sess, ok := offer["session"].(map[string]any); ok {
				c.token, _ = sess["token"].(string)
			}
			if wantRun != "" && c.runID != wantRun {
				s.t.Fatalf("claimed run %s, want %s", c.runID, wantRun)
			}
			return c
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("no run to claim: %v", offer)
		}
	}
}

func (s *stack) claimBuiltIn(wantRun string) claimed {
	s.t.Helper()
	return s.claimAs(s.harness, wantRun)
}

func (s *stack) finish(worker string, c claimed, outcome, message string) map[string]any {
	s.t.Helper()
	args := map[string]any{"run_id": c.runID, "attempt": c.attempt, "claim_epoch": c.epoch, "outcome": outcome}
	if message != "" {
		args["message"] = message
	}
	return s.mustTool(worker, "finish_run", args)
}

func (s *stack) answer(worker string, c claimed, finding map[string]any) {
	s.t.Helper()
	s.mustTool(c.token, "save_answer", finding)
	s.finish(worker, c, "succeeded", "")
}

func (s *stack) run(p user, id string) map[string]any {
	s.t.Helper()
	return s.want(p, "GET", "/runs/"+id, nil, 200)
}
