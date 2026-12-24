package tools

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	nameClaimModelList  = "claim_model_list"
	nameFinishModelList = "finish_model_list"

	ModelListDeadline = 20 * time.Second

	descClaimModelList = "Server's own agent only. Take the next request to list a provider's models, waiting up to wait_seconds for one. request is null when none is waiting: call again. A request has the provider (anthropic or openai), its base URL (empty for the provider's own address), the key to call it with, and timeout_seconds. Call the provider's model list endpoint, never generate, and send the result with finish_model_list."

	descFinishModelList = "Server's own agent only. Send the models of a request you claimed, or the failure that stopped the call. A model is its id and the name to show a user."

	schemaClaimModelList = `{"type":"object","properties":{` +
		`"wait_seconds":{"type":"integer","minimum":0,"maximum":30,"description":"How long to wait for a request, 0 to 30 seconds. Default 30."}},"additionalProperties":false}`

	schemaFinishModelList = `{"type":"object","properties":{` +
		`"id":{"type":"string","minLength":1,"description":"The request id from claim_model_list."},` +
		`"models":{"type":"array","maxItems":1000,"items":{"type":"object","properties":{` +
		`"id":{"type":"string"},"label":{"type":"string"}},"required":["id","label"],"additionalProperties":false},"description":"The provider's models."},` +
		`"failure":{"type":"string","enum":["unauthorized","forbidden","rate_limited","not_found","unreachable","timeout","bad_response","error"],"description":"Why the call failed, instead of models."}},` +
		`"required":["id"],"additionalProperties":false}`
)

var ErrModelListEnded = errors.New("model list request not found; it has ended")

type ModelListJob struct {
	ID              string   `json:"id"`
	Provider        string   `json:"provider"`
	BaseURL         string   `json:"base_url"`
	PrivateNetworks []string `json:"private_networks"`
	APIKey          string   `json:"api_key"`
	TimeoutSeconds  int      `json:"timeout_seconds"`
}

type ModelListReport struct {
	ID      string
	Models  []listing.Model
	Failure string
}

type ModelListQueue interface {
	Claim(ctx context.Context, wait time.Duration) (*ModelListJob, error)
	Finish(ctx context.Context, report ModelListReport) error
}

func init() { registerEntries((*Registry).modelListEntries) }

func (r *Registry) modelListEntries() []entry {
	claim := func(name, desc, schema string, handle func(context.Context, json.RawMessage) (Result, error)) entry {
		return entry{Tool{Name: name, Description: desc, InputSchema: json.RawMessage(schema), Claim: true, AgentOnly: true, MinRole: auth.RoleViewer}, handle}
	}
	return []entry{
		claim(nameClaimModelList, descClaimModelList, schemaClaimModelList, r.claimModelList),
		claim(nameFinishModelList, descFinishModelList, schemaFinishModelList, r.finishModelList),
	}
}

type claimModelListAnswer struct {
	Request *ModelListJob `json:"request"`
}

func (r *Registry) claimModelList(ctx context.Context, input json.RawMessage) (Result, error) {
	var in claimRunInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	wait, res, ok := boundedInt(in.WaitSeconds, defaultClaimWait, 0, maxClaimWait, "wait_seconds")
	if !ok {
		return res, nil
	}
	return r.asModelListWorker(ctx, func(queue ModelListQueue) (Result, error) {
		job, err := queue.Claim(ctx, time.Duration(wait)*time.Second)
		if err != nil {
			return Result{}, err
		}
		if job == nil {
			return success("No model list request waiting", claimModelListAnswer{}), nil
		}
		return success("Claimed a model list request", claimModelListAnswer{Request: job}), nil
	})
}

type finishModelListInput struct {
	ID      string          `json:"id"`
	Models  []listing.Model `json:"models"`
	Failure string          `json:"failure"`
}

type finishModelListAnswer struct {
	Done bool `json:"done"`
}

func (r *Registry) finishModelList(ctx context.Context, input json.RawMessage) (Result, error) {
	var in finishModelListInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	if in.ID == "" {
		return invalid("id is required"), nil
	}
	if (in.Models == nil) == (in.Failure == "") {
		return invalid("send models or failure, not both"), nil
	}
	return r.asModelListWorker(ctx, func(queue ModelListQueue) (Result, error) {
		err := queue.Finish(ctx, ModelListReport(in))
		if errors.Is(err, ErrModelListEnded) {
			return toolError(codeNotFound, ErrModelListEnded.Error()), nil
		}
		if err != nil {
			return Result{}, err
		}
		return success("Ended a model list request", finishModelListAnswer{Done: true}), nil
	})
}

func (r *Registry) asModelListWorker(ctx context.Context, use func(ModelListQueue) (Result, error)) (Result, error) {
	claimer, ok := claims.ClaimerFrom(ctx)
	if !ok || claimer.Kind != revisions.AssignBuiltin {
		return toolError(codeNotAWorker, "only the server's own agent lists models"), nil
	}
	if r.deps.ModelListQueue == nil {
		return toolError(codeNotAWorker, "no model is configured on this server"), nil
	}
	return use(r.deps.ModelListQueue)
}
