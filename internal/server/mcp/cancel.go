package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync"

	mcplib "github.com/mark3labs/mcp-go/mcp"

	"github.com/observebase/observebase/internal/opaquetoken"
)

func credentialKey(cred Credential, header string) string {
	if cred.OAuth && cred.Claimer != nil {
		return "grant:" + cred.Claimer.ID
	}
	_, token, _ := strings.Cut(header, " ")
	return "token:" + string(opaquetoken.Hash(token))
}

type callKey [sha256.Size]byte

func callKeyOf(credential string, id mcplib.RequestId) callKey {
	return sha256.Sum256([]byte(credential + id.String()))
}

type callKeyContext struct{}

type runningCall struct {
	key    callKey
	cancel context.CancelFunc
}

type runningCalls struct {
	mu    sync.Mutex
	calls map[*runningCall]struct{}
}

func (r *runningCalls) start(ctx context.Context) (context.Context, func()) {
	key, ok := ctx.Value(callKeyContext{}).(callKey)
	if !ok {
		return ctx, func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	call := &runningCall{key: key, cancel: cancel}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls[call] = struct{}{}
	return ctx, func() {
		cancel()
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.calls, call)
	}
}

func (r *runningCalls) cancel(key callKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for call := range r.calls {
		if call.key == key {
			call.cancel()
		}
	}
}

func (h *handler) takeCancel(ctx context.Context, credential string, body []byte) (context.Context, []byte) {
	var msg struct {
		Method string           `json:"method"`
		ID     mcplib.RequestId `json:"id"`
		Params json.RawMessage  `json:"params"`
	}
	if json.Unmarshal(body, &msg) != nil {
		return ctx, body
	}
	if msg.Method != string(mcplib.MethodNotificationCancelled) {
		return context.WithValue(ctx, callKeyContext{}, callKeyOf(credential, msg.ID)), body
	}
	var params struct {
		RequestID mcplib.RequestId `json:"requestId"`
	}
	if json.Unmarshal(msg.Params, &params) == nil && !params.RequestID.IsNil() {
		h.running.cancel(callKeyOf(credential, params.RequestID))
	}
	return ctx, withoutParam(body, "requestId")
}
