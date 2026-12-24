package tools

import (
	"context"
	"encoding/json"

	"github.com/observebase/observebase/internal/auth"
)

const (
	nameListModels = "list_models"

	descListModels = "List the models the built-in agent may run on. Each has its id in provider/model form, which model of start_run and rerun_run takes (the bare model name works for the server's own provider, and for any other when no two providers list it), its provider, model name and label, the efforts that model takes (efforts, for effort of start_run and rerun_run), default_effort (null when the provider picks), and priced, whether the server can compute its cost. default_model is the id a run without model uses. With no model configured models is empty. Nothing here changes anything."

	schemaListModels = `{"type":"object","properties":{},"additionalProperties":false}`
)

func init() { registerEntries((*Registry).modelEntries) }

func (r *Registry) modelEntries() []entry {
	return []entry{
		{Tool{Name: nameListModels, Description: descListModels, InputSchema: json.RawMessage(schemaListModels), ReadOnly: true, MinRole: auth.RoleViewer}, r.listModels},
	}
}

func (r *Registry) listModels(ctx context.Context, input json.RawMessage) (Result, error) {
	var in struct{}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	models, err := r.deps.Models.For(ctx)
	if err != nil {
		return Result{}, err
	}
	return success("Listed the models", models.View()), nil
}
