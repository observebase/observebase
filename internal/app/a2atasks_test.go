package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/inbound"
	a2aserve "github.com/observebase/observebase/internal/a2a/serve"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/revisions"
)

func a2aCall(t *testing.T, b booted, path, key, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("A2A-Version", "1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		_ = json.Unmarshal(raw, &out)
	}
	if out == nil {
		out = map[string]any{"raw": string(raw)}
	}
	return resp.StatusCode, out
}

func TestAServiceAccountThatTakesA2ATasksAsksTheBuiltInAgent(t *testing.T) {
	dir := t.TempDir()
	caller, _, err := opaquetoken.New("obk_")
	if err != nil {
		t.Fatal(err)
	}
	plain, _, err := opaquetoken.New("obk_")
	if err != nil {
		t.Fatal(err)
	}
	accounts := writeFile(t, dir, "accounts.yaml", "serviceAccounts:\n"+
		"  - name: a2a-caller\n    role: editor\n    takesA2ATasks: true\n    keyFile: "+writeFile(t, dir, "caller.key", caller, 0o600)+"\n"+
		"  - name: plain\n    role: admin\n    keyFile: "+writeFile(t, dir, "plain.key", plain, 0o600)+"\n", 0o600)
	b, _, stop := bootAdmin(t, map[string]string{"OBSERVEBASE_SERVICE_ACCOUNTS_FILE": accounts, "OBSERVEBASE_LLM_PROVIDER": "anthropic", "OBSERVEBASE_LLM_API_KEY": "sk-test", "PATH": fakeHarnessDir(t, filepath.Join(dir, "harness.token")) + ":" + os.Getenv("PATH")})

	status, card := b.do(http.MethodGet, "/.well-known/agent-card.json", "", "")
	if status != http.StatusOK || card["name"] == nil {
		t.Fatalf("card = %d %v", status, card)
	}
	if caps, _ := card["capabilities"].(map[string]any); caps["pushNotifications"] != true {
		t.Errorf("the card does not offer push notifications: %v", caps)
	}

	send := `{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"messageId":"m1","role":"ROLE_USER","parts":[{"text":"Why is checkout slow?"}]},"configuration":{"returnImmediately":true,"taskPushNotificationConfig":{"url":"https://hooks.example/a","token":"tok"}}}}`
	if status, body := a2aCall(t, b, "/a2a", plain, send); status != http.StatusForbidden || body["code"] != "a2a_not_allowed" {
		t.Errorf("a key without the switch = %d %v", status, body)
	}
	if status, body := a2aCall(t, b, "/a2a", "obk_nope", send); status != http.StatusUnauthorized {
		t.Errorf("an unknown key = %d %v", status, body)
	}
	status, sent := a2aCall(t, b, "/a2a", caller, send)
	result, _ := sent["result"].(map[string]any)
	task, _ := result["task"].(map[string]any)
	id, _ := task["id"].(string)
	if status != http.StatusOK || id == "" || task["contextId"] != id {
		t.Fatalf("send = %d %v", status, sent)
	}
	if status, got := a2aCall(t, b, "/a2a", caller, `{"jsonrpc":"2.0","id":2,"method":"GetTask","params":{"id":"`+id+`"}}`); status != http.StatusOK || !strings.Contains(fmtJSON(got), id) {
		t.Errorf("get = %d %v", status, got)
	}
	pushGet := `{"jsonrpc":"2.0","id":4,"method":"GetTaskPushNotificationConfig","params":{"taskId":"` + id + `","id":"default"}}`
	if status, got := a2aCall(t, b, "/a2a", caller, pushGet); status != http.StatusOK || !strings.Contains(fmtJSON(got), "https://hooks.example/a") || !strings.Contains(fmtJSON(got), "tok") {
		t.Errorf("the push config set by the message = %d %v", status, got)
	}
	pushSet := `{"jsonrpc":"2.0","id":5,"method":"CreateTaskPushNotificationConfig","params":{"taskId":"` + id + `","id":"p","url":"https://hooks.example/b","authentication":{"scheme":"Bearer","credentials":"c"}}}`
	if status, got := a2aCall(t, b, "/a2a", caller, pushSet); status != http.StatusOK || !strings.Contains(fmtJSON(got), "https://hooks.example/b") {
		t.Errorf("replace the push config = %d %v", status, got)
	}
	pushList := `{"jsonrpc":"2.0","id":6,"method":"ListTaskPushNotificationConfigs","params":{"taskId":"` + id + `"}}`
	if status, got := a2aCall(t, b, "/a2a", caller, pushList); status != http.StatusOK || strings.Contains(fmtJSON(got), "hooks.example/a") || !strings.Contains(fmtJSON(got), `"credentials":"c"`) {
		t.Errorf("list the push configs = %d %v", status, got)
	}
	pushDelete := `{"jsonrpc":"2.0","id":7,"method":"DeleteTaskPushNotificationConfig","params":{"taskId":"` + id + `","id":"p"}}`
	if status, got := a2aCall(t, b, "/a2a", caller, pushDelete); status != http.StatusOK || got["error"] != nil {
		t.Errorf("delete the push config = %d %v", status, got)
	}
	if status, got := a2aCall(t, b, "/a2a", caller, pushList); status != http.StatusOK || strings.Contains(fmtJSON(got), "hooks.example") {
		t.Errorf("list after delete = %d %v", status, got)
	}
	if status, got := a2aCall(t, b, "/a2a/v1/tasks/"+id+":cancel", caller, `{}`); status != http.StatusOK {
		t.Errorf("cancel over REST = %d %v", status, got)
	}
	if _, got := a2aCall(t, b, "/a2a", caller, `{"jsonrpc":"2.0","id":4,"method":"CancelTask","params":{"id":"`+id+`"}}`); !strings.Contains(fmtJSON(got), "TASK_STATE_CANCELED") {
		t.Errorf("a second cancel = %v", got)
	}
	for _, missing := range []string{"not-a-task", "00000000-0000-4000-8000-000000000001"} {
		if _, got := a2aCall(t, b, "/a2a", caller, `{"jsonrpc":"2.0","id":5,"method":"GetTask","params":{"id":"`+missing+`"}}`); got["error"] == nil {
			t.Errorf("get %s = %v", missing, got)
		}
	}
	follow := `{"jsonrpc":"2.0","id":6,"method":"SendMessage","params":{"message":{"messageId":"m3","role":"ROLE_USER","contextId":"` + id + `","parts":[{"text":"Dig into it"},{"data":{"skill":"investigate"},"metadata":{"schema":"task.v1"}}]},"configuration":{"returnImmediately":true}}}`
	status, followed := a2aCall(t, b, "/a2a", caller, follow)
	result, _ = followed["result"].(map[string]any)
	task, _ = result["task"].(map[string]any)
	if status != http.StatusOK || task["contextId"] != id || task["id"] == id {
		t.Fatalf("a follow-up in the same context = %d %v", status, followed)
	}
	_, listed := a2aCall(t, b, "/a2a", caller, `{"jsonrpc":"2.0","id":7,"method":"ListTasks","params":{"contextId":"`+id+`","includeArtifacts":true}}`)
	if tasks, _ := listed["result"].(map[string]any)["tasks"].([]any); len(tasks) != 2 {
		t.Errorf("the context's tasks = %v", listed)
	}
	_, listed = a2aCall(t, b, "/a2a", caller, `{"jsonrpc":"2.0","id":8,"method":"ListTasks","params":{"contextId":"not-a-context"}}`)
	if tasks, _ := listed["result"].(map[string]any)["tasks"].([]any); len(tasks) != 0 {
		t.Errorf("an unknown context's tasks = %v", listed)
	}

	build := `{"jsonrpc":"2.0","id":3,"method":"SendMessage","params":{"message":{"messageId":"m2","role":"ROLE_USER","parts":[{"text":"A checkout dashboard"},{"data":{"skill":"build-dashboard"},"metadata":{"schema":"task.v1"}}]},"configuration":{"returnImmediately":true}}}`
	status, built := a2aCall(t, b, "/a2a", caller, build)
	result, _ = built["result"].(map[string]any)
	task, _ = result["task"].(map[string]any)
	buildID, _ := task["id"].(string)
	if status != http.StatusOK || buildID == "" {
		t.Fatalf("build = %d %v", status, built)
	}
	if status, run := b.do(http.MethodGet, "/api/v1/runs/"+buildID, caller, ""); status != http.StatusOK || !strings.Contains(fmtJSON(run["request"]), `"kind":"build"`) {
		t.Errorf("the build run = %d %v", status, run)
	}

	if status, body := b.do(http.MethodPatch, "/api/v1/workspace/settings", plain, `{"settings":{"builtin_agent":"off"}}`); status != http.StatusOK {
		t.Fatalf("turn off = %d %v", status, body)
	}
	if status, body := b.do(http.MethodGet, "/.well-known/agent-card.json", "", ""); status != http.StatusNotFound || body["code"] != "agent_off" {
		t.Errorf("card with the agent off = %d %v", status, body)
	}
	if status, body := a2aCall(t, b, "/a2a", caller, send); status != http.StatusNotFound || body["code"] != "agent_off" {
		t.Errorf("send with the agent off = %d %v", status, body)
	}
	stop()
}

func TestAStartTheServerCannotTakeNowIsUnavailable(t *testing.T) {
	for _, err := range []error{revisions.ErrUnavailable, revisions.ErrTooManyRequests} {
		var refusal *a2aserve.Refusal
		if got := startRefusal(err); !errors.As(got, &refusal) || refusal.Kind != a2aserve.KindUnavailable || refusal.Public != err.Error() {
			t.Errorf("%v -> %#v", err, got)
		}
	}
	var refusal *a2aserve.Refusal
	if got := startRefusal(revisions.ErrForbidden); !errors.As(got, &refusal) || refusal.Kind != a2aserve.KindForbidden {
		t.Errorf("forbidden -> %#v", got)
	}
}

func fmtJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func TestAnA2ACallWithNoCallerIsUnauthenticated(t *testing.T) {
	runs := a2aRuns{}
	if _, err := runs.Start(t.Context(), inbound.Start{Prompt: "p"}); !errors.Is(err, a2a.ErrUnauthenticated) {
		t.Errorf("start = %v", err)
	}
	if _, err := runs.Get(t.Context(), "id", true); !errors.Is(err, a2a.ErrUnauthenticated) {
		t.Errorf("get = %v", err)
	}
	if _, err := runs.List(t.Context(), inbound.Query{}); !errors.Is(err, a2a.ErrUnauthenticated) {
		t.Errorf("list = %v", err)
	}
	if _, err := runs.Cancel(t.Context(), "id"); !errors.Is(err, a2a.ErrUnauthenticated) {
		t.Errorf("cancel = %v", err)
	}
	wakes, done, err := runs.Changes(t.Context())
	done()
	if wakes != nil || err != nil {
		t.Errorf("changes without a broker = %v %v", wakes, err)
	}
}

func TestATaskIsDatedByItsLatestTime(t *testing.T) {
	created := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	started, finished := created.Add(time.Minute), created.Add(time.Hour)
	at := func(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
	for _, c := range []struct {
		row  revisions.Run
		want time.Time
	}{
		{revisions.Run{CreatedAt: at(created), StartedAt: at(started), FinishedAt: at(finished)}, finished},
		{revisions.Run{CreatedAt: at(created), StartedAt: at(started)}, started},
		{revisions.Run{CreatedAt: at(created)}, created},
		{revisions.Run{}, time.Time{}},
	} {
		if got := latest(c.row); !got.Equal(c.want) {
			t.Errorf("latest = %v, want %v", got, c.want)
		}
	}
}
