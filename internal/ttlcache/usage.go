package ttlcache

import (
	"slices"
	"sync"
	"sync/atomic"
	"weak"
)

type Usage struct {
	Name      string
	Entries   int
	Sized     bool
	Bytes     int64
	Evictions uint64
}

type family struct {
	sized     bool
	evictions atomic.Uint64
	live      []func() (entries int, cost int64, alive bool)
}

func (f *family) total() (entries int, cost int64) {
	f.live = slices.DeleteFunc(f.live, func(size func() (int, int64, bool)) bool {
		n, c, alive := size()
		entries, cost = entries+n, cost+c
		return !alive
	})
	return entries, cost
}

var (
	familiesMu sync.Mutex
	families   = map[string]*family{}
)

func join[K comparable, V any](c *Cache[K, V], name string, sized bool) *family {
	ref := weak.Make(c)
	familiesMu.Lock()
	defer familiesMu.Unlock()
	f := families[name]
	if f == nil {
		f = &family{sized: sized}
		families[name] = f
	}
	f.total()
	f.live = append(f.live, func() (int, int64, bool) {
		held := ref.Value()
		if held == nil {
			return 0, 0, false
		}
		held.mu.Lock()
		defer held.mu.Unlock()
		return len(held.items), held.cost, true
	})
	return f
}

func Usages() []Usage {
	familiesMu.Lock()
	defer familiesMu.Unlock()
	usages := make([]Usage, 0, len(families))
	for name, f := range families {
		u := Usage{Name: name, Sized: f.sized, Evictions: f.evictions.Load()}
		entries, cost := f.total()
		u.Entries = entries
		if f.sized {
			u.Bytes = cost
		}
		usages = append(usages, u)
	}
	return usages
}
