package contract

import "fmt"

func textDashboard(title string) map[string]any {
	return map[string]any{"specVersion": "0", "title": title, "panels": []any{
		map[string]any{"id": "notes", "type": "text", "title": "Notes", "gridPos": map[string]any{"x": 0, "y": 0, "w": 12, "h": 6}, "content": "Checkout notes"},
	}, "time": map[string]any{"from": "now-1h", "to": "now"}}
}

func id(m map[string]any, path ...string) string {
	var cur any = m
	for _, k := range path {
		next, ok := cur.(map[string]any)
		if !ok {
			panic(fmt.Sprintf("no %v in %v", path, m))
		}
		cur = next[k]
	}
	s, ok := cur.(string)
	if !ok {
		panic(fmt.Sprintf("no %v in %v", path, m))
	}
	return s
}
