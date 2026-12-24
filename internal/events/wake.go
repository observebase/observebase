package events

import "sync"

type Wake struct {
	reads sync.Map
}

func OncePerWake[T any](w *Wake, key any, read func() (T, error)) (T, error) {
	if w == nil {
		return read()
	}
	shared, _ := w.reads.LoadOrStore(key, sync.OnceValues(read))
	got, err := shared.(func() (T, error))()
	if err != nil {
		return read()
	}
	return got, nil
}
