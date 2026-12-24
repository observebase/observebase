package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
)

type fading struct{}

func (fading) Name() string { return "note" }

func (fading) Card(_ context.Context, _ auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	return objects.Card{Ref: ref, Title: "Fading"}, nil
}

func (fading) State(context.Context, auth.Principal, objects.Ref) (lifecycle.View, error) {
	return lifecycle.View{}, objects.ErrNotFound
}

func TestDescribeAnswersNotFoundForAStateGoneAfterItsCard(t *testing.T) {
	t.Parallel()
	r := New(Deps{Objects: objects.New(fading{})})
	ctx := auth.WithPrincipal(t.Context(), auth.Principal{Kind: auth.KindUser, ID: "ada", Role: auth.RoleViewer})
	res, err := r.describe(ctx, json.RawMessage(`{"kind":"note","id":"n"}`))
	if err != nil || !res.IsError || res.Content.(errorBody).Code != codeNotFound {
		t.Errorf("a state gone after its card = %+v, %v", res, err)
	}
}
