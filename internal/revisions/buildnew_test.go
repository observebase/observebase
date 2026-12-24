package revisions

import (
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestBuildNewIsStoredClaimedAndKeptByRetryAndRerun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)

	plain := w.ask(ada, "Show checkout latency")
	if w.row(plain).Input.BuildNew {
		t.Error("a request that did not choose build_new has it set")
	}
	w.failWith(plain, FailureProviderError)

	chosen := w.start(ada, map[string]any{"prompt": "Show search latency", "build_new": true})["id"].(string)
	held := w.claim(builtin)
	if !held.Request.BuildNew {
		t.Error("the claim does not carry build_new")
	}
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError, Message: "failed"}); err != nil {
		t.Fatal(err)
	}

	retried := w.want(ada, http.MethodPost, "/runs/"+chosen+"/retry", nil, http.StatusAccepted)["request"].(map[string]any)["id"].(string)
	if !w.row(retried).Input.BuildNew {
		t.Error("a retry dropped build_new")
	}
	w.failWith(retried, FailureProviderError)

	rerun := w.want(ada, http.MethodPost, "/runs/"+retried+"/rerun", map[string]any{"time_zone": "UTC"}, http.StatusAccepted)["request"].(map[string]any)["id"].(string)
	if !w.row(rerun).Input.BuildNew {
		t.Error("a rerun dropped build_new")
	}

	retriedPlain := w.want(ada, http.MethodPost, "/runs/"+plain+"/retry", nil, http.StatusAccepted)["request"].(map[string]any)["id"].(string)
	if w.row(retriedPlain).Input.BuildNew {
		t.Error("a retry set build_new")
	}
}

func TestBuildNewIsRefusedOutsideARequestForANewDashboard(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dashboard := "00000000-0000-4000-8000-000000000001"
	for name, req := range map[string]map[string]any{
		"investigate":     {"prompt": "Why?", "kind": "investigate", "build_new": true},
		"revise":          {"prompt": "Change it", "kind": "revise", "dashboard_id": dashboard, "build_new": true},
		"ask a dashboard": {"prompt": "Why?", "dashboard_id": dashboard, "build_new": true},
	} {
		t.Run(name, func(t *testing.T) {
			got := w.want(ada, http.MethodPost, "/runs", req, http.StatusBadRequest)
			if got["code"] != "invalid_request" || !strings.Contains(got["error"].(string), "build_new") {
				t.Errorf("answer = %v", got)
			}
		})
	}
	req := map[string]any{"prompt": "Why?", "kind": "investigate", "build_new": false}
	w.start(ada, req)
}
