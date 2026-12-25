package links

import (
	"context"
	"net/url"
)

type servedPaths interface {
	BasePath(ctx context.Context) string
}

type Base struct {
	public *url.URL
	served servedPaths
	multi  bool
}

func NewBase(public *url.URL, served servedPaths, multi bool) Base {
	return Base{public: public, served: served, multi: multi}
}

func (b Base) For(ctx context.Context) *url.URL {
	return b.Under(ctx, b.public)
}

func (b Base) Under(ctx context.Context, root *url.URL) *url.URL {
	prefix := b.prefix(ctx)
	if root == nil || prefix == "" {
		return root
	}
	return root.JoinPath(prefix) //nolint:gosec // the prefix is made of a stored workspace slug
}

func (b Base) Path(ctx context.Context) *url.URL {
	prefix := b.prefix(ctx)
	if prefix == "" {
		return nil
	}
	return &url.URL{Path: prefix}
}

func (b Base) prefix(ctx context.Context) string {
	if !b.multi || b.served == nil {
		return ""
	}
	return b.served.BasePath(ctx)
}
