package once

import "sync"

func PerKey[K comparable, V any](read func(K) (V, error)) func(K) (V, error) {
	reads := map[K]func() (V, error){}
	return func(key K) (V, error) {
		if reads[key] == nil {
			reads[key] = sync.OnceValues(func() (V, error) { return read(key) })
		}
		return reads[key]()
	}
}
