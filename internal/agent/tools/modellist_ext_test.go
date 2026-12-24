package tools_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/modellists"
	"github.com/observebase/observebase/internal/revisions"
)

func callModelList(ctx context.Context, t *testing.T, reg *tools.Registry, name string, input any) (tools.Result, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	res, err := reg.CallClaim(ctx, name, raw)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	b, _ := json.Marshal(res.Content)
	var body map[string]any
	_ = json.Unmarshal(b, &body)
	return res, body
}

func codeOf(body map[string]any) any { return body["code"] }

func TestOnlyTheBuiltInAgentListsModels(t *testing.T) {
	t.Parallel()
	queue := modellists.New(modellists.Config{Timeout: time.Second})
	reg := tools.New(tools.Deps{ModelListQueue: queue})
	outsider := claims.WithClaimer(t.Context(), claims.Claimer{Kind: revisions.AssignServiceAccount, ID: "sa"})
	for name, input := range map[string]map[string]any{
		"claim_model_list":  {"wait_seconds": 0},
		"finish_model_list": {"id": "x", "failure": "error"},
	} {
		if _, body := callModelList(outsider, t, reg, name, input); codeOf(body) != "not_a_worker" {
			t.Errorf("%s by a service account = %v", name, body)
		}
		if _, body := callModelList(t.Context(), t, reg, name, input); codeOf(body) != "not_a_worker" {
			t.Errorf("%s by no claimer = %v", name, body)
		}
	}
	builtin := claims.WithClaimer(t.Context(), claims.Claimer{Kind: revisions.AssignBuiltin, ID: "harness"})
	bare := tools.New(tools.Deps{})
	if _, body := callModelList(builtin, t, bare, "claim_model_list", map[string]any{"wait_seconds": 0}); codeOf(body) != "not_a_worker" {
		t.Errorf("claim without a queue = %v", body)
	}
}

func TestTheBuiltInAgentClaimsAndFinishesAModelList(t *testing.T) {
	t.Parallel()
	queue := modellists.New(modellists.Config{Timeout: time.Second})
	reg := tools.New(tools.Deps{ModelListQueue: queue})
	builtin := claims.WithClaimer(t.Context(), claims.Claimer{Kind: revisions.AssignBuiltin, ID: "harness"})

	if _, body := callModelList(builtin, t, reg, "claim_model_list", map[string]any{"wait_seconds": 0}); body["request"] != nil {
		t.Fatalf("claim on an empty queue = %v", body)
	}
	if _, body := callModelList(builtin, t, reg, "claim_model_list", map[string]any{"wait_seconds": 99}); codeOf(body) != "invalid_request" {
		t.Errorf("wait_seconds 99 = %v", body)
	}
	type listed struct {
		models []listing.Model
		err    error
	}
	done := make(chan listed, 1)
	go func() {
		models, err := queue.List(t.Context(), listing.Request{Provider: "openai", BaseURL: "http://vllm:8000/v1", APIKey: "sk-test"})
		done <- listed{models, err}
	}()
	var request map[string]any
	for request == nil {
		_, body := callModelList(builtin, t, reg, "claim_model_list", map[string]any{"wait_seconds": 1})
		request, _ = body["request"].(map[string]any)
	}
	if request["provider"] != "openai" || request["base_url"] != "http://vllm:8000/v1" || request["api_key"] != "sk-test" || request["timeout_seconds"] != float64(1) {
		t.Errorf("request = %v", request)
	}
	id := request["id"]
	for _, tc := range []struct {
		name  string
		input map[string]any
	}{
		{"neither models nor failure", map[string]any{"id": id}},
		{"both", map[string]any{"id": id, "models": []any{}, "failure": "error"}},
		{"no id", map[string]any{"models": []any{}}},
	} {
		if _, body := callModelList(builtin, t, reg, "finish_model_list", tc.input); codeOf(body) != "invalid_request" {
			t.Errorf("%s = %v", tc.name, body)
		}
	}
	_, body := callModelList(builtin, t, reg, "finish_model_list", map[string]any{"id": id, "models": []any{map[string]any{"id": "llama", "label": "Llama"}}})
	if body["done"] != true {
		t.Fatalf("finish = %v", body)
	}
	if got := <-done; got.err != nil || len(got.models) != 1 || got.models[0].Label != "Llama" {
		t.Errorf("list = %+v", got)
	}
	if _, body := callModelList(builtin, t, reg, "finish_model_list", map[string]any{"id": id, "failure": "error"}); codeOf(body) != "not_found" {
		t.Errorf("finish after the request ended = %v", body)
	}
}
