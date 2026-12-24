package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"
	mcplib "github.com/mark3labs/mcp-go/mcp"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
)

type heldCall struct {
	ctx     context.Context
	release context.CancelFunc
	reply   <-chan reply
}

func (w *world) holdTools() <-chan *heldCall {
	started := make(chan *heldCall)
	w.handler.call = func(ctx context.Context, _ string, _ json.RawMessage) (tools.Result, error) {
		released, release := context.WithCancel(context.WithoutCancel(ctx))
		defer release()
		started <- &heldCall{ctx: ctx, release: release}
		select {
		case <-released.Done():
			return tools.Result{Content: map[string]any{"folders": []any{}}}, nil
		case <-ctx.Done():
			return tools.Result{}, ctx.Err()
		}
	}
	return started
}

type wire struct {
	name   string
	modern bool
}

var wires = []wire{{"with an initialize handshake", false}, {"with the version in each request", true}}

func (v wire) post(w *world, token, id, method string, params map[string]any) reply {
	message := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if id != "" {
		message["id"] = json.RawMessage(id)
	}
	extra := http.Header{}
	if v.modern {
		params["_meta"] = map[string]any{
			mcplib.MetaKeyProtocolVersion:    mcplib.LATEST_PROTOCOL_VERSION,
			mcplib.MetaKeyClientCapabilities: map[string]any{},
		}
		extra.Set(mcplib.HeaderProtocolVersion, mcplib.LATEST_PROTOCOL_VERSION)
		extra.Set(mcplib.HeaderMethod, method)
		if name, ok := params["name"].(string); ok {
			extra.Set(mcplib.HeaderName, name)
		}
	}
	body, err := json.Marshal(message)
	if err != nil {
		w.t.Error(err)
	}
	return w.raw(raw{header: "Bearer " + token, body: string(body), extra: extra})
}

func (v wire) start(w *world, started <-chan *heldCall, token, id string) *heldCall {
	w.t.Helper()
	answered := make(chan reply, 1)
	go func() {
		answered <- v.post(w, token, id, "tools/call", map[string]any{"name": "list_folders", "arguments": map[string]any{}})
	}()
	select {
	case call := <-started:
		call.reply = answered
		return call
	case early := <-answered:
		w.t.Fatalf("a call answered %d %s before its tool ran", early.StatusCode, early.body)
		return nil
	}
}

func (v wire) cancel(w *world, token, id string) {
	w.t.Helper()
	if got := v.post(w, token, "", "notifications/cancelled", map[string]any{"requestId": json.RawMessage(id)}); got.StatusCode != http.StatusAccepted {
		w.t.Errorf("a cancel answered %d %s", got.StatusCode, got.body)
	}
}

func (c *heldCall) failed(t *testing.T) bool {
	t.Helper()
	got := readAll(t, <-c.reply)
	result, ok := got["result"].(map[string]any)
	if !ok {
		t.Fatalf("a held call answered %v", got)
	}
	return result["isError"] == true
}

func (w *world) secondKey(account auth.Principal) string {
	w.t.Helper()
	token, hash, err := opaquetoken.New("obk_")
	if err != nil {
		w.t.Fatal(err)
	}
	w.d.Exec(w.t, `INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, workspace_id) VALUES ($1, 'k2', 'obk_', $2, $3)`, account.ID, hash, workspace.DefaultID)
	return token
}

func TestACancelStopsOnlyACallOfTheSameCredential(t *testing.T) {
	t.Parallel()
	other := workspace.Workspace{ID: uuid.New()}
	w := newWorld(t, options{served: []workspace.Workspace{other}})
	ada, ben := w.user("ada", auth.RoleEditor), w.user("ben", auth.RoleEditor)
	w.addWorkspace(other, "Elsewhere")
	_, adas := w.oauthGrant(ada, "Cursor", "direct")
	_, adasSecond := w.oauthGrant(ada, "Cursor", "direct")
	_, adasElsewhere := w.oauthGrantIn(other, ada, "Cursor", "direct")
	_, bens := w.oauthGrant(ben, "Cursor", "direct")
	bot, botKey := w.key("bot", auth.RoleEditor, false)
	_, otherKey := w.key("other-bot", auth.RoleEditor, false)
	w.start(ada, "Checkout latency")
	adasRun := w.claimToken()
	w.start(ben, "Checkout latency")
	bensRun := w.claimToken()
	started := w.holdTools()

	for _, tc := range []struct{ name, caller, canceler string }{
		{"another user", adas, bens},
		{"another grant of the same user", adas, adasSecond},
		{"the same user in another workspace", adas, adasElsewhere},
		{"a service account", adas, botKey},
		{"a user cancelling a service account's call", botKey, adas},
		{"another service account", botKey, otherKey},
		{"another key of the same service account", botKey, w.secondKey(bot)},
		{"another run", adasRun, bensRun},
		{"the requester of a run", adasRun, adas},
	} {
		for _, v := range wires {
			t.Run(tc.name+" "+v.name, func(t *testing.T) {
				call := v.start(w, started, tc.caller, "1")
				v.cancel(w, tc.canceler, "1")
				if call.ctx.Err() != nil {
					t.Error("another credential's cancel reached the call")
				}
				call.release()
				if call.failed(t) {
					t.Error("the call did not finish")
				}

				own := v.start(w, started, tc.caller, "1")
				v.cancel(w, tc.caller, "1")
				if own.ctx.Err() == nil {
					t.Error("the caller could not cancel its own call")
					own.release()
				}
				if !own.failed(t) {
					t.Error("a cancelled call finished")
				}
			})
		}
	}
}

func TestACallStaysCancellableWhenAnotherWithTheSameIDEnds(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	_, first := w.key("first", auth.RoleEditor, false)
	_, second := w.key("second", auth.RoleEditor, false)
	started := w.holdTools()
	for _, v := range wires {
		for _, tc := range []struct{ name, caller, neighbor string }{
			{"another caller's", first, second},
			{"another caller's, started later", second, first},
			{"the same key's", first, first},
		} {
			t.Run(fmt.Sprintf("%s %s", tc.name, v.name), func(t *testing.T) {
				neighbor := v.start(w, started, tc.neighbor, "1")
				call := v.start(w, started, tc.caller, "1")
				neighbor.release()
				if neighbor.failed(t) {
					t.Error("the neighbor's call failed")
				}
				v.cancel(w, tc.caller, "1")
				if call.ctx.Err() == nil {
					t.Error("the call could no longer be cancelled")
					call.release()
				}
				if !call.failed(t) {
					t.Error("a cancelled call finished")
				}
			})
		}
	}
}

func (w *world) runningCalls() int {
	w.handler.running.mu.Lock()
	defer w.handler.running.mu.Unlock()
	return len(w.handler.running.calls)
}

func TestARunningCallIsForgottenHoweverItEnds(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	keys := make([]string, maxTotalInFlight/maxInFlight)
	for i := range keys {
		_, keys[i] = w.key(fmt.Sprintf("bot-%d", i), auth.RoleEditor, false)
	}
	entered := make(chan struct{}, maxTotalInFlight)
	release := make(chan struct{})
	w.handler.call = func(ctx context.Context, name string, _ json.RawMessage) (tools.Result, error) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return tools.Result{}, ctx.Err()
		}
		if name == "list_dashboards" {
			panic("a broken tool")
		}
		return tools.Result{Content: map[string]any{}}, nil
	}
	gone, disconnect := context.WithCancel(t.Context())
	call := func(id int, tool string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":{}}}`, id, tool)
	}

	var wg sync.WaitGroup
	for _, key := range keys {
		header := "Bearer " + key
		for range maxInFlight / 4 {
			wg.Go(func() { w.raw(raw{header: header, body: call(1, "list_folders")}) })
			wg.Go(func() { w.raw(raw{header: header, body: call(2, "list_dashboards")}) })
			wg.Go(func() { w.raw(raw{header: header, body: call(3, "list_folders"), ctx: gone}) })
			wg.Go(func() { w.raw(raw{header: header, body: call(4, "list_folders")}) })
		}
	}
	for range maxTotalInFlight {
		<-entered
	}
	if n := w.runningCalls(); n != maxTotalInFlight {
		t.Errorf("%d calls are held while %d run", n, maxTotalInFlight)
	}
	disconnect()
	for _, key := range keys {
		credential := credentialKey(Credential{}, "Bearer "+key)
		wg.Go(func() { w.handler.running.cancel(callKeyOf(credential, mcplib.NewRequestId(int64(4)))) })
	}
	eventually(t, "the cancelled and disconnected calls to be forgotten", func() bool { return w.runningCalls() == maxTotalInFlight/2 })
	close(release)
	wg.Wait()
	if n := w.runningCalls(); n != 0 {
		t.Errorf("%d calls are held after every call ended", n)
	}
}

func TestTheLibraryNeverSeesWhichRequestACancelNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body string
		stops      bool
	}{
		{"a number", `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7,"reason":"r"}}`, true},
		{"the same number written as a fraction", `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7.0}}`, true},
		{"an escaped spelling", `{"jsonrpc":"2.0","method":"notifications\/c\u0061ncelled","params":{"request\u0049d":7}}`, true},
		{"a string with the same digits", `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"7"}}`, false},
		{"null", `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":null}}`, false},
		{"an object", `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":{}}}`, false},
	} {
		h := &handler{running: runningCalls{calls: map[*runningCall]struct{}{}}}
		calling, _ := h.takeCancel(t.Context(), "token:a", []byte(`{"jsonrpc":"2.0","id":7,"method":"tools/call"}`))
		running, end := h.running.start(calling)
		_, forwarded := h.takeCancel(t.Context(), "token:a", []byte(tc.body))
		var got struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal(forwarded, &got); err != nil || got.Method != "notifications/cancelled" {
			t.Errorf("%s: forwarded %s, %v", tc.name, forwarded, err)
		}
		if _, named := got.Params["requestId"]; named {
			t.Errorf("%s: forwarded %s with the request id", tc.name, forwarded)
		}
		if stopped := running.Err() != nil; stopped != tc.stops {
			t.Errorf("%s: stopped = %v, want %v", tc.name, stopped, tc.stops)
		}
		end()
	}
}

func TestAGrantKeepsItsCallsWhenItsAccessTokenChanges(t *testing.T) {
	t.Parallel()
	cred := func(grant string) Credential {
		return Credential{OAuth: true, Claimer: &claims.Claimer{ID: grant}}
	}
	if credentialKey(cred("g1"), "Bearer oba_old") != credentialKey(cred("g1"), "Bearer oba_new") {
		t.Error("a refreshed access token names another caller")
	}
	if credentialKey(cred("g1"), "Bearer oba_old") == credentialKey(cred("g2"), "Bearer oba_old") {
		t.Error("two grants name one caller")
	}
	if credentialKey(Credential{}, "Bearer obk_a") != credentialKey(Credential{}, "bearer obk_a") {
		t.Error("the spelling of the scheme names another caller")
	}
}
