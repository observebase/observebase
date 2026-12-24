package dashboards

import (
	"context"

	"github.com/observebase/observebase/internal/queryterms"
	"github.com/observebase/observebase/pkg/spec"
)

func (st store) indexed(ctx context.Context, in newVersion) newVersion {
	terms := st.termsOf(ctx, in.spec)
	in.terms = &terms
	return in
}

func (st store) termsOf(ctx context.Context, d *spec.Dashboard) queryterms.Terms {
	return queryterms.Of(d, st.guard.DatasourceTypes(ctx))
}
