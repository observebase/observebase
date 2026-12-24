package scheduler

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/observebase/observebase/internal/workspace"
)

func PerWorkspace(served workspace.Set, fn func(context.Context) error) func(context.Context) error {
	var mu sync.Mutex
	var next int
	return func(ctx context.Context) error {
		all := served.All()
		if len(all) == 0 {
			return nil
		}
		mu.Lock()
		start := next % len(all)
		next = start + 1
		mu.Unlock()
		deadline, bounded := ctx.Deadline()
		var errs []error
		for i := range all {
			if err := ctx.Err(); err != nil {
				errs = append(errs, err)
				break
			}
			w := all[(start+i)%len(all)]
			wctx, cancel := ctx, context.CancelFunc(func() {})
			if bounded && len(all) > 1 {
				wctx, cancel = context.WithTimeout(ctx, time.Until(deadline)/time.Duration(len(all)-i))
			}
			if err := fn(workspace.With(wctx, w)); err != nil {
				errs = append(errs, err)
			}
			cancel()
		}
		return errors.Join(errs...)
	}
}
