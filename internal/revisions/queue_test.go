package revisions

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestANewDashboardAskIsQueuedClaimedAndEndsWithoutASave(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	view := w.start(ada, map[string]any{"prompt": "Show checkout latency"})
	if view["state"] != "queued" || view["kind"] != "build" || view["intent"] != "ask" {
		t.Fatalf("started = %v", view)
	}
	id := view["id"].(string)
	claimed := w.claim(builtin)
	if claimed.Request.ID != id || claimed.Request.Attempt != 1 || claimed.Request.ClaimEpoch != 1 || !claimed.FirstClaim {
		t.Fatalf("claimed = %+v", claimed.Request)
	}
	ended, err := w.svc.End(t.Context(), claimed.Row, Ending{})
	if err != nil {
		t.Fatal(err)
	}
	if ended.State != "failed" || ended.FailureCode.String != string(FailureNoToolCall) {
		t.Errorf("ended = %s %s", ended.State, ended.FailureCode.String)
	}
	got := w.get(ada, id)
	if got["state"] != "failed" || got["error"] != noSaveMessage || fmt.Sprint(got["allowed_actions"]) != "[retry rerun pin archive]" || got["finished_at"] == nil {
		t.Errorf("the ended run reads %v", got)
	}
	if got := w.want(ada, http.MethodPost, "/runs/"+id+"/cancel", nil, http.StatusConflict); got["code"] != CodeRequestFinished {
		t.Errorf("canceling an ended run = %v", got)
	}
	if _, err := w.svc.End(t.Context(), claimed.Row, Ending{}); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("ending twice = %v", err)
	}
}
