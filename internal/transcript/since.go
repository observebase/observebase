package transcript

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/objects"
)

var errNoLog = errors.New("the activity log is not configured")

type Reading struct {
	Requester    auth.Principal
	Reader       objects.Reader
	AgentFolders []pgtype.UUID
	WriteFolders []pgtype.UUID
}

func (b *Builder) Since(ctx context.Context, r Reading, from activity.Position, since time.Time, budget int) (Summary, error) {
	if b.Log == nil {
		return Summary{}, errNoLog
	}
	levels, err := b.Access.Levels(ctx, r.Requester)
	if err != nil {
		return Summary{}, fmt.Errorf("read the requester's folders: %w", err)
	}
	audience, err := titledAudience(r.Requester, levels, r.Reader, r.WriteFolders)
	if err != nil {
		return Summary{}, err
	}
	scope := Scope{Folders: r.AgentFolders, WriteFolders: r.WriteFolders, Scoped: len(r.AgentFolders) > 0}
	summary, err := summarize(ctx, b.Log, narrowed(audience, scope), activity.Filter{Since: since}, from, budget)
	if err != nil {
		return Summary{}, fmt.Errorf("read what changed: %w", err)
	}
	return summary, nil
}

func (s Summary) Lines() []string {
	lines := make([]string, len(s.Groups))
	for i, g := range s.Groups {
		lines[i] = g.line()
	}
	return lines
}
