package tools

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/transcript"
)

const (
	nameWhatsChanged = "whats_changed"

	whatsChangedWindow = 7 * 24 * time.Hour
	whatsChangedBudget = 4000

	descWhatsChanged = "Summarize what changed in the folders you may read since a time: one line per kind of object, naming each changed object and how many changes it had, oldest first. It is the same summary as the changes in a run's brief, so call it when that summary says more were left out. Without since it reads the last 7 days. Page with next_cursor, passing the same since."
)

var schemaWhatsChanged = `{"type":"object","properties":{` +
	`"since":{"type":"string","format":"date-time","description":"Only changes at or after this RFC 3339 time. Default: 7 days ago."},` +
	`"cursor":{"type":"string","description":"next_cursor from the previous page."}},"additionalProperties":false}`

var errChangesNotConfigured = errors.New("the change summary is not configured")

type ChangeReader interface {
	Since(ctx context.Context, r transcript.Reading, from activity.Position, since time.Time, budget int) (transcript.Summary, error)
}

func init() { registerEntries((*Registry).whatsChangedEntries) }

func (r *Registry) whatsChangedEntries() []entry {
	return []entry{
		{Tool{Name: nameWhatsChanged, Description: descWhatsChanged, InputSchema: json.RawMessage(schemaWhatsChanged), ReadOnly: true, MinRole: auth.RoleViewer}, r.whatsChanged},
	}
}

type whatsChangedInput struct {
	Since  string `json:"since"`
	Cursor string `json:"cursor"`
}

type whatsChangedOut struct {
	Changes    []string `json:"changes"`
	NextCursor *string  `json:"next_cursor"`
}

func (r *Registry) whatsChanged(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Changes == nil {
		return Result{}, errChangesNotConfigured
	}
	var in whatsChangedInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	since := Now(ctx).Add(-whatsChangedWindow)
	if in.Since != "" {
		t, err := time.Parse(time.RFC3339, in.Since)
		if err != nil {
			return invalid("since must be an RFC 3339 time"), nil
		}
		since = t
	}
	var from activity.Position
	if in.Cursor != "" {
		at, err := activity.ParseCursor(in.Cursor)
		if err != nil {
			return invalid("cursor is not a next_cursor from whats_changed"), nil
		}
		from = at
	}
	run, inRun := RunFrom(ctx)
	principal, _ := auth.FromContext(ctx)
	reading := transcript.Reading{Requester: principal, Reader: readerOf(run, inRun), AgentFolders: run.Folders, WriteFolders: run.WriteFolders}
	summary, err := r.deps.Changes.Since(ctx, reading, from, since, whatsChangedBudget)
	if err != nil {
		return Result{}, err
	}
	out := whatsChangedOut{Changes: summary.Lines()}
	if summary.Cut {
		next := summary.Position.Cursor()
		out.NextCursor = &next
	}
	return success("Summarized "+plural(len(out.Changes), "kind of change", "kinds of change"), out), nil
}
