package workspace

import (
	"context"
	"sync"

	"github.com/google/uuid"
)

type Keyed[T any] struct {
	fresh func() T

	mu sync.Mutex
	by map[uuid.UUID]T
}

func NewKeyed[T any](fresh func() T) *Keyed[T] {
	return &Keyed[T]{fresh: fresh, by: map[uuid.UUID]T{}}
}

func (k *Keyed[T]) For(ctx context.Context) T {
	w, _ := From(ctx)
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.by[w.ID]
	if !ok {
		v = k.fresh()
		k.by[w.ID] = v
	}
	return v
}

func (k *Keyed[T]) Each(visit func(T)) {
	k.mu.Lock()
	all := make([]T, 0, len(k.by))
	for _, v := range k.by {
		all = append(all, v)
	}
	k.mu.Unlock()
	for _, v := range all {
		visit(v)
	}
}
