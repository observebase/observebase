package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
)

const (
	codeProvisioned       = folders.CodeProvisioned
	codeRestrictedContent = folders.CodeRestrictedContent
	provisionedHint       = " (" + nameDuplicateDashboard + " makes an editable copy)"
	restrictedContentHint = "; use a folder whose admins_only is true (see " + nameListFolders + "), or %s set a folder to Admins only with `observebase folders permissions admins-only`"
)

func restrictedRefusal(ctx context.Context, err error) (Result, bool) {
	if errors.Is(err, folders.ErrRestrictedAnswer) {
		return toolError(folders.CodeRestrictedAnswer, err.Error()), true
	}
	if folders.LinkedRefusal(err) {
		return toolError(folders.CodeAdminsOnlyFolder, err.Error()), true
	}
	if errors.Is(err, folders.ErrProvisioned) {
		return failure("Save rejected: "+codeProvisioned, errorBody{Code: codeProvisioned, Message: err.Error() + provisionedHint}), true
	}
	var restricted *folders.RestrictedContentError
	if !errors.As(err, &restricted) {
		return Result{}, false
	}
	return failure("Save rejected: "+codeRestrictedContent, errorBody{Code: codeRestrictedContent, Message: restricted.Error() + restrictedContentAdvice(ctx)}), true
}

func restrictedContentAdvice(ctx context.Context) string {
	if caller, ok := auth.FromContext(ctx); ok && caller.Role.AtLeast(auth.RoleAdmin) {
		return fmt.Sprintf(restrictedContentHint, "you can")
	}
	return fmt.Sprintf(restrictedContentHint, "ask an Admin to")
}
