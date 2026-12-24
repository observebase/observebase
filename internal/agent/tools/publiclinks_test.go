package tools

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/public"
)

func TestAPublicLinkRefusalBecomesItsCode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		code string
		says string
	}{
		{folders.ErrNotFound, codeNotFound, "dashboard not found, or you cannot see it"},
		{folders.ErrNoAccess, codeNotFound, "dashboard not found, or you cannot see it"},
		{dashboards.ErrNotFound, codeNotFound, "dashboard not found, or you cannot see it"},
		{observations.ErrNotFound, codeNotFound, "observation not found, or you cannot see it"},
		{observations.ErrRevisionNotFound, codeNotFound, "list_rcas lists them"},
		{forbidden.Need(folders.ErrForbidden, forbidden.NeedsAccess("manage", "Team")), codeForbiddenRole, "it needs Manage on Team"},
		{public.ErrPersonalFolder, codePersonalFolder, "move it to a shared folder first"},
		{public.ErrRCAPersonalFolder, codePersonalFolder, "move it to a shared folder first"},
		{public.ErrAdminsOnly, folders.CodeAdminsOnlyFolder, "only Admins can read"},
		{public.ErrRCAAdminsOnly, folders.CodeAdminsOnlyFolder, "only Admins can read"},
		{public.ErrUserScoped, codeUserScoped, "identity"},
		{public.ErrRCAUserScoped, codeUserScoped, "who is viewing"},
		{public.ErrInvalidMode, codeInvalidRequest, "frozen or free"},
		{public.ErrInvalidLabel, codeInvalidRequest, "80 characters"},
		{public.ErrInvalidExpiry, codeInvalidExpiry, "future"},
		{fmt.Errorf("%w: %q", public.ErrUnknownVariable, "env"), codeUnknownVariable, `"env"`},
		{fmt.Errorf("%w: %q", public.ErrSelectionNotAllowed, "env"), codeSelectionNotAllowed, "or make the link frozen"},
		{fmt.Errorf("%w: %q: %w", public.ErrOptionsUnavailable, "env", errors.New("upstream said: table secret_x")), codeOptionsUnavailable, "create a frozen link"},
		{public.ErrTooManyLinks, codeTooManyLinks, "revoke one first"},
		{public.ErrTooManyRCALinks, codeTooManyLinks, "revoke one first"},
	} {
		res, err := publicLinkFailure(tc.err)
		if err != nil {
			t.Fatalf("%v: %v", tc.err, err)
		}
		body := errorOf(t, res)
		if body.Code != tc.code || !strings.Contains(body.Message, tc.says) || strings.Contains(body.Message, "secret_x") {
			t.Errorf("%v = %+v", tc.err, body)
		}
	}
	denied, _ := publicLinkFailure(forbidden.Need(folders.ErrForbidden, forbidden.NeedsAccess("manage", "Team")))
	if body := errorOf(t, denied); body.NeededAccess != "manage" {
		t.Errorf("a missing Manage names no level: %+v", body)
	}
	other := errors.New("database gone")
	if res, err := publicLinkFailure(other); !errors.Is(err, other) || res.IsError {
		t.Errorf("an unknown error = %+v, %v", res, err)
	}
}

func TestAPublicLinkToolWithoutItsServiceFailsInsteadOfAnswering(t *testing.T) {
	t.Parallel()
	r := New(Deps{})
	for _, name := range []string{nameCreatePublicLink, nameListPublicLinks} {
		entry := r.entries[name]
		if _, err := entry.handle(t.Context(), []byte(`{"dashboard_id":"0190a5c0-0000-7000-8000-00000000abcd"}`)); !errors.Is(err, errPublicLinksNotConfigured) {
			t.Errorf("%s without public links = %v", name, err)
		}
	}
}
