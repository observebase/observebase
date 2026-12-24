package tools

import "testing"

func TestOnlyReactAddsAReactionAndTheLimitRefusalNamesItsCode(t *testing.T) {
	t.Parallel()
	if !AddsReaction(nameReact) || AddsReaction(nameUnreact) || AddsReaction(nameSaveAnswer) {
		t.Error("only react adds a reaction")
	}
	if eb := errorOf(t, ReactionLimitReached()); eb.Code != codeReactionLimit {
		t.Errorf("limit refusal = %+v", eb)
	}
}
