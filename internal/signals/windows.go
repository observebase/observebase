package signals

type windowRead struct {
	services  map[string]Window
	truncated bool
}

func newWindowRead() *windowRead { return &windowRead{services: map[string]Window{}} }

func (w *windowRead) has(name string) bool {
	_, ok := w.services[name]
	return ok
}

func pairWindows(current, previous *windowRead) []ServiceReading {
	readings := newServiceReadings()
	for name, w := range current.services {
		if previous.truncated && !previous.has(name) {
			continue
		}
		readings.get(name).Current = w
	}
	for name, w := range previous.services {
		if current.truncated && !current.has(name) {
			continue
		}
		readings.get(name).Previous = w
	}
	return readings.list()
}
