package answers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/search"
)

const MaxExisting = 5

type ExistingResolver interface {
	Resolve(ctx context.Context, by auth.Principal, refs []search.Ref) ([]search.Match, error)
}

type ExistingItem struct {
	Kind  search.Kind  `json:"kind"`
	ID    string       `json:"id"`
	Grade search.Grade `json:"grade"`
	Why   []search.Why `json:"why,omitempty"`

	Live *search.Match `json:"-"`
}

func (s *Service) ResolveExistingWith(r ExistingResolver) {
	s.existing = r
}

func encodeExisting(items []ExistingItem) ([]byte, error) {
	if len(items) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return nil, fmt.Errorf("encode existing matches: %w", err)
	}
	return raw, nil
}

func existingOf(raw []byte) []ExistingItem {
	var items []ExistingItem
	if len(raw) == 0 || json.Unmarshal(raw, &items) != nil {
		return nil
	}
	return items
}

func (s *Service) existingViewable(ctx context.Context, by auth.Principal, found []Answer) {
	var refs []search.Ref
	for _, f := range found {
		for _, item := range f.Existing {
			refs = append(refs, search.Ref{Kind: item.Kind, ID: item.ID})
		}
	}
	live := map[search.Ref]*search.Match{}
	if len(refs) > 0 && s.existing != nil {
		matches, err := s.existing.Resolve(ctx, by, refs)
		if err != nil {
			s.logger.WarnContext(ctx, "existing matches left out of answers", logattrs.Failure("existing_resolve_failed", err, slog.Int("answers", len(found)))...)
		}
		for i, m := range matches {
			live[search.Ref{Kind: m.Kind, ID: m.ID}] = &matches[i]
		}
	}
	for i := range found {
		found[i].Existing = keptExisting(found[i].Existing, live)
	}
}

func keptExisting(items []ExistingItem, live map[search.Ref]*search.Match) []ExistingItem {
	var kept []ExistingItem
	for _, item := range items {
		if item.Live = live[search.Ref{Kind: item.Kind, ID: item.ID}]; item.Live != nil {
			kept = append(kept, item)
		}
	}
	return kept
}

type ExistingFolderJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type ExistingJSON struct {
	Kind      search.Kind        `json:"kind"`
	ID        string             `json:"id"`
	Title     string             `json:"title"`
	URL       string             `json:"url"`
	Folder    ExistingFolderJSON `json:"folder"`
	Owner     string             `json:"owner"`
	ChangedAt string             `json:"changed_at"`
	ChangedBy string             `json:"changed_by"`
	Grade     search.Grade       `json:"grade"`
	Why       []search.Why       `json:"why"`
}

func ExistingJSONOf(items []ExistingItem) []ExistingJSON {
	out := make([]ExistingJSON, 0, len(items))
	for _, item := range items {
		if item.Live == nil {
			continue
		}
		why := item.Why
		if why == nil {
			why = []search.Why{}
		}
		out = append(out, ExistingJSON{
			Kind: item.Kind, ID: item.ID, Title: item.Live.Title, URL: item.Live.URL,
			Folder: ExistingFolderJSON{ID: item.Live.Folder.ID, Title: item.Live.Folder.Title},
			Owner:  item.Live.Owner, ChangedAt: httpapi.FormatTime(item.Live.ChangedAt), ChangedBy: item.Live.ChangedBy,
			Grade: item.Grade, Why: why,
		})
	}
	return out
}
