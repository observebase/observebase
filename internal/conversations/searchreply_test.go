package conversations

import (
	"testing"

	"github.com/observebase/observebase/internal/revisions"
)

func TestASucceededSearchRepliesWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	body, err := succeededBody(t.Context(), nil, revisions.Run{RunKind: revisions.KindSearch})
	if err != nil || body != "Here are the matching lines." {
		t.Errorf("reply = %q, %v", body, err)
	}
}
