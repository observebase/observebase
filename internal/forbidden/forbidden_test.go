package forbidden

import (
	"errors"
	"fmt"
	"testing"
)

func TestTheMessageNamesWhatIsNeeded(t *testing.T) {
	t.Parallel()
	cases := []struct {
		body Body
		want string
	}{
		{NeedsRole("admin"), "your role does not allow this; it needs the Admin role"},
		{NeedsAccess("edit", "Payments"), "your role does not allow this; it needs Edit on Payments"},
		{NeedsAccess("manage", ""), "your role does not allow this; it needs Manage on the folder"},
		{Body{Error: AccessMessage, Code: Code}, AccessMessage},
	}
	for _, c := range cases {
		if got := c.body.Message(); got != c.want {
			t.Errorf("Message() = %q, want %q", got, c.want)
		}
		if c.body.Code != Code {
			t.Errorf("Code = %q", c.body.Code)
		}
	}
}

func TestBodyOfFindsTheWrappedBodyOrFallsBackToTheRoleMessage(t *testing.T) {
	t.Parallel()
	base := errors.New("no")
	err := fmt.Errorf("wrapped: %w", Need(base, NeedsRole("editor")))
	if got, want := BodyOf(err), NeedsRole("editor"); got != want {
		t.Errorf("BodyOf = %+v, want %+v", got, want)
	}
	if !errors.Is(err, base) || err.Error() != "wrapped: no" {
		t.Errorf("Need hides its error: %v", err)
	}
	if got, want := BodyOf(base), (Body{Error: RoleMessage, Code: Code}); got != want {
		t.Errorf("BodyOf(plain) = %+v, want %+v", got, want)
	}
}
