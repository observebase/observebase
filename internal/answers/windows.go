package answers

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/observebase/observebase/pkg/spec"
)

type Window struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

func (w Window) Range() spec.TimeRange {
	return evidenceTime(w.From, w.To)
}

func (f Answer) WindowOf(panelID string) Window {
	return windowOf(f.Windows, panelID, f.From, f.To)
}

func (c Conclusion) WindowOf(panelID string) Window {
	return windowOf(c.Windows, panelID, c.From, c.To)
}

func windowOf(windows map[string]Window, panelID string, from, to time.Time) Window {
	if w, ok := windows[panelID]; ok {
		return w
	}
	return Window{From: from, To: to}
}

type Evidence struct {
	Dashboard *spec.Dashboard
	Windows   map[string]Window
}

func encodeWindows(windows map[string]Window) ([]byte, error) {
	if len(windows) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(windows)
	if err != nil {
		return nil, fmt.Errorf("encode evidence windows: %w", err)
	}
	return raw, nil
}

func windowsOf(raw []byte) map[string]Window {
	var windows map[string]Window
	if len(raw) == 0 || json.Unmarshal(raw, &windows) != nil {
		return nil
	}
	for id, w := range windows {
		windows[id] = Window{From: w.From.UTC(), To: w.To.UTC()}
	}
	return windows
}
