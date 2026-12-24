package transcript

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/objects"
)

const (
	firstRunWindow  = 7 * 24 * time.Hour
	staleBookmark   = 30 * 24 * time.Hour
	changesPageSize = 200
	maxChangedTitle = 80
)

type Summary struct {
	Groups   []Group
	Position activity.Position
	Held     bool
	Cut      bool
}

type Group struct {
	Kind    string
	Objects []Object
}

type Object struct {
	ID     string
	Title  string
	Events int
}

func (s Summary) Text() string {
	return strings.Join(s.Lines(), "\n")
}

type Scope struct {
	Folders      []pgtype.UUID
	WriteFolders []pgtype.UUID
	Scoped       bool
}

func Changes(ctx context.Context, log *activity.Store, reader folders.Audience, scope Scope, from activity.Position, now time.Time, budget int) (Summary, error) {
	recent, err := onlyRecent(ctx, log, from, now)
	if err != nil {
		return Summary{}, err
	}
	filter := activity.Filter{}
	if recent {
		filter.Since = now.Add(-firstRunWindow)
	}
	return summarize(ctx, log, narrowed(reader, scope), filter, from, budget)
}

func summarize(ctx context.Context, log *activity.Store, audience folders.Audience, filter activity.Filter, from activity.Position, budget int) (Summary, error) {
	var tally tally
	tally.budget = budget
	at := from
	for {
		page, to, held, err := log.Next(ctx, audience, filter, at, changesPageSize)
		if err != nil {
			return Summary{}, err
		}
		for _, e := range page {
			if !tally.add(e) {
				return Summary{Groups: tally.groups, Position: at, Cut: true}, nil
			}
			at = e.Position
		}
		if len(page) < changesPageSize {
			return Summary{Groups: tally.groups, Position: to, Held: held}, nil
		}
		at = to
	}
}

func onlyRecent(ctx context.Context, log *activity.Store, from activity.Position, now time.Time) (bool, error) {
	if from == (activity.Position{}) {
		return true, nil
	}
	seenAt, found, err := log.CreatedAt(ctx, from)
	if err != nil {
		return false, err
	}
	return !found || seenAt.Before(now.Add(-staleBookmark)), nil
}

func narrowed(reader folders.Audience, scope Scope) folders.Audience {
	if !scope.Scoped {
		return folders.Audience{Folders: reader.Folders}
	}
	readable := slices.Concat(scope.Folders, scope.WriteFolders)
	var kept []pgtype.UUID
	for _, f := range reader.Folders {
		if slices.Contains(readable, f) {
			kept = append(kept, f)
		}
	}
	return folders.Audience{Folders: kept}
}

type tally struct {
	budget int
	size   int
	groups []Group
}

func (t *tally) add(e activity.Event) bool {
	at := slices.IndexFunc(t.groups, func(g Group) bool { return g.Kind == e.TargetKind })
	g := Group{Kind: e.TargetKind}
	was := 0
	if at >= 0 {
		g = t.groups[at].clone()
		was = t.groups[at].size()
	}
	g.record(e)
	size := t.size - was + g.size()
	if size > t.budget && len(t.groups) > 0 {
		return false
	}
	t.size = size
	if at < 0 {
		t.groups = append(t.groups, g)
	} else {
		t.groups[at] = g
	}
	return true
}

func (g Group) clone() Group {
	g.Objects = slices.Clone(g.Objects)
	return g
}

func (g *Group) record(e activity.Event) {
	i := slices.IndexFunc(g.Objects, func(o Object) bool { return o.ID == e.TargetID })
	if i < 0 {
		g.Objects = append(g.Objects, Object{ID: e.TargetID})
		i = len(g.Objects) - 1
	}
	g.Objects[i].Events++
	if title := changedTitle(e); title != "" {
		g.Objects[i].Title = title
	}
}

func (g Group) size() int { return len(g.line()) + 1 }

func (g Group) line() string {
	parts := make([]string, len(g.Objects))
	for i, o := range g.Objects {
		parts[i] = fmt.Sprintf("%s: %s", o.label(), count(o.Events, "change"))
	}
	return fmt.Sprintf("%s changed (%s)", count(len(g.Objects), strings.ReplaceAll(g.Kind, "_", " ")), strings.Join(parts, ", "))
}

func (o Object) label() string {
	switch {
	case o.Title != "":
		return o.Title
	case o.ID != "":
		return o.ID
	}
	return "unnamed"
}

func count(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	if strings.HasSuffix(noun, "s") || strings.HasSuffix(noun, "ch") || strings.HasSuffix(noun, "sh") || strings.HasSuffix(noun, "x") {
		return fmt.Sprintf("%d %ses", n, noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func changedTitle(e activity.Event) string {
	var d struct {
		Title string `json:"title"`
	}
	_ = json.Unmarshal(e.Data, &d)
	return objects.Cut(d.Title, maxChangedTitle)
}
