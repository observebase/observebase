package tools

import (
	"context"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
)

const reasonSuggestInstead = "a run changes a live block it did not create only when a user who can edit the page asks for it in the page's discussion, and not in a comment on a block; use " + nameSuggestBlockChange + " instead"

func pageBlockViolation(scope WriteScope, id string) string {
	switch {
	case id == "":
		return missingTarget
	case scope.created(id), sameID(scope.Editable, id):
		return ""
	}
	return reasonSuggestInstead
}

func (r *Registry) withEditableBlock(ctx context.Context, run Run, targets []Target) WriteScope {
	scope := WriteScopeFrom(ctx)
	for _, target := range targets {
		if target.Kind == TargetPageBlock && !scope.created(target.ID) && r.mayEditBlock(ctx, run, target.ID) {
			scope.Editable = target.ID
		}
	}
	return scope
}

func (r *Registry) mayEditBlock(ctx context.Context, run Run, blockID string) bool {
	block, blockErr := db.ParseUUID(blockID)
	id, runErr := db.ParseUUID(run.RequestID)
	if blockErr != nil || runErr != nil || r.deps.Observations == nil || !run.ThreadAsk {
		return false
	}
	principal, _ := auth.FromContext(ctx)
	may, err := r.deps.Observations.RunMayEditBlock(ctx, principal, id, block)
	return err == nil && may
}
