package workspaces

import (
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

type Sets struct {
	Served *workspace.Served
	Kept   *workspace.Served
	Known  *workspace.Served
}

func NewSets() Sets {
	return Sets{Served: workspace.NewServed(), Kept: workspace.NewServed(), Known: workspace.NewServed()}
}

func (s Sets) Track(rows []dbsqlc.ListWorkspacesRow) []dbsqlc.ListWorkspacesRow {
	order := make([]workspace.Workspace, 0, len(rows))
	known, kept, active := map[workspace.Workspace]bool{}, map[workspace.Workspace]bool{}, map[workspace.Workspace]bool{}
	var activeRows []dbsqlc.ListWorkspacesRow
	for _, row := range rows {
		ws := workspace.Workspace{ID: row.ID.Bytes}
		order = append(order, ws)
		known[ws] = true
		s.Known.Serve(ws, row.Slug)
		if State(row.State) == StateDeleting {
			continue
		}
		kept[ws] = true
		s.Kept.Serve(ws, row.Slug)
		if State(row.State) == StateActive {
			active[ws] = true
			activeRows = append(activeRows, row)
		}
	}
	retireMissing(s.Served, active)
	retireMissing(s.Kept, kept)
	retireMissing(s.Known, known)
	for _, set := range []*workspace.Served{s.Served, s.Kept, s.Known} {
		set.Order(order)
	}
	return activeRows
}

func (s Sets) OtherSlugs() []string {
	var out []string
	for _, w := range s.Known.All() {
		if w != workspace.Default() {
			out = append(out, s.Known.Slug(w))
		}
	}
	return out
}

func retireMissing(set *workspace.Served, want map[workspace.Workspace]bool) {
	for _, ws := range set.All() {
		if !want[ws] {
			set.Retire(ws)
		}
	}
}
