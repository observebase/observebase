package proposals

import (
	"slices"
	"strings"

	"github.com/observebase/observebase/pkg/spec"
)

type PanelCounts struct {
	Added   int `json:"added"`
	Changed int `json:"changed"`
	Removed int `json:"removed"`
	Moved   int `json:"moved"`
}

type PanelChange struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Type     spec.PanelType  `json:"type"`
	Change   spec.ChangeKind `json:"change"`
	Fields   []string        `json:"fields"`
	Comments *int            `json:"comments"`
}

func panelPreview(base, head *spec.Dashboard, changes []spec.UnitChange, diff []spec.Change) ([]PanelChange, PanelCounts) {
	fields := map[string][]string{}
	for _, c := range diff {
		id, field, ok := panelField(c.Path)
		if !ok || field == "" || slices.Contains(fields[id], field) {
			continue
		}
		fields[id] = append(fields[id], field)
	}
	out := []PanelChange{}
	var counts PanelCounts
	for _, c := range changes {
		if c.Kind != spec.UnitPanel {
			continue
		}
		from := head
		if c.Change == spec.ChangeRemoved {
			from = base
		}
		entry := PanelChange{ID: c.ID, Change: c.Change, Fields: []string{}}
		if e, ok := from.FindPanel(c.ID); ok {
			entry.Title, entry.Type = e.Panel.Title, e.Panel.Type
		}
		if c.Change != spec.ChangeAdded && c.Change != spec.ChangeRemoved {
			entry.Fields = append(entry.Fields, fields[c.ID]...)
			slices.Sort(entry.Fields)
		}
		switch c.Change {
		case spec.ChangeAdded:
			counts.Added++
		case spec.ChangeChanged:
			counts.Changed++
		case spec.ChangeRemoved:
			counts.Removed++
		case spec.ChangeMoved:
			counts.Moved++
		}
		out = append(out, entry)
	}
	return out, counts
}

func panelField(path string) (string, string, bool) {
	if path == "" {
		return "", "", false
	}
	t := strings.Split(path[1:], "/")
	if len(t) < 2 || t[0] != "panels" {
		return "", "", false
	}
	if len(t) >= 3 && t[2] == "panels" {
		if len(t) == 3 {
			return "", "", false
		}
		t = t[2:]
	}
	field := ""
	if len(t) > 2 {
		field = unescapePointer(t[2])
	}
	return unescapePointer(t[1]), field, true
}

func unescapePointer(s string) string {
	return strings.NewReplacer("~1", "/", "~0", "~").Replace(s)
}

func removedPanels(changes []PanelChange) []string {
	ids := []string{}
	for _, c := range changes {
		if c.Change == spec.ChangeRemoved {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

func withComments(changes []PanelChange, counts map[string]int) {
	for i := range changes {
		if changes[i].Change == spec.ChangeRemoved {
			n := counts[changes[i].ID]
			changes[i].Comments = &n
		}
	}
}

func targetVersion(i Item) *int {
	switch i.State {
	case StateOpen:
		next := i.LatestVersion + 1
		return &next
	case StateMerged:
		return i.MergedVersion
	}
	return nil
}
