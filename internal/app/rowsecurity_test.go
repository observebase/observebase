package app

import (
	"context"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestRowSecurityThatCannotBeMeasuredReadsAsUnknown(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	ctx, cancel := context.WithCancel(workspace.With(t.Context(), workspace.Default()))
	cancel()
	if got := rowSecurity(ctx, d.DB, logger); got != "unknown" {
		t.Errorf("row security = %s, want unknown", got)
	}
	logs.AssertSafeFailure(t, logs.Find(t, "row security not measured"), "row_security_unmeasured")
	for _, record := range logs.Records(t) {
		if record["msg"] == "row security" {
			t.Errorf("an unmeasured start logged %v", record)
		}
	}
	if got := rowSecurity(workspace.With(t.Context(), workspace.Default()), d.DB, logger); got != "enforced" {
		t.Errorf("row security = %s, want enforced", got)
	}
}
