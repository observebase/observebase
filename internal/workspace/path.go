package workspace

import (
	"context"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/workspacepath"
)

var nowhere = Workspace{ID: uuid.Max}

func Nowhere() Workspace {
	return nowhere
}

type Name struct {
	Slug      string
	Workspace Workspace
}

func (n Name) Base() string {
	return workspacepath.Base(n.Slug)
}

type namedKey struct{}

func WithNamed(ctx context.Context, n Name) context.Context {
	return With(context.WithValue(ctx, namedKey{}, n), n.Workspace)
}

func Named(ctx context.Context) (Name, bool) {
	n, ok := ctx.Value(namedKey{}).(Name)
	return n, ok
}

func (s *Served) BasePath(ctx context.Context) string {
	w, ok := From(ctx)
	if s == nil || !ok {
		return ""
	}
	slug := s.Slug(w)
	if slug == "" {
		return ""
	}
	return workspacepath.Base(slug)
}

func (s *Served) ToSearch(ctx context.Context) []Workspace {
	named, ok := Named(ctx)
	if !ok {
		return s.All()
	}
	if !s.Serves(named.Workspace) {
		return nil
	}
	return []Workspace{named.Workspace}
}
