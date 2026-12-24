package revisions

import "context"

type buildNewKey struct{}

func WithBuildNew(ctx context.Context, buildNew bool) context.Context {
	return context.WithValue(ctx, buildNewKey{}, buildNew)
}

func buildNewColumn(ctx context.Context) bool {
	buildNew, _ := ctx.Value(buildNewKey{}).(bool)
	return buildNew
}
