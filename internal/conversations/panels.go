package conversations

import (
	"container/list"
	"context"
	"sync"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/pkg/spec"
)

const panelCacheSize = 256

type panelKey struct {
	dashboard pgtype.UUID
	version   int
}

type panelEntry struct {
	key    panelKey
	panels map[string]struct{}
}

type panelCache struct {
	mu      sync.Mutex
	order   *list.List
	entries map[panelKey]*list.Element
}

func newPanelCache() *panelCache {
	return &panelCache{order: list.New(), entries: make(map[panelKey]*list.Element, panelCacheSize)}
}

func (pc *panelCache) get(key panelKey) (map[string]struct{}, bool) {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	el, ok := pc.entries[key]
	if !ok {
		return nil, false
	}
	pc.order.MoveToFront(el)
	return el.Value.(*panelEntry).panels, true
}

func (pc *panelCache) put(key panelKey, panels map[string]struct{}) {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	if el, ok := pc.entries[key]; ok {
		pc.order.MoveToFront(el)
		return
	}
	pc.entries[key] = pc.order.PushFront(&panelEntry{key: key, panels: panels})
	if pc.order.Len() > panelCacheSize {
		oldest := pc.order.Back()
		pc.order.Remove(oldest)
		delete(pc.entries, oldest.Value.(*panelEntry).key)
	}
}

func (s *Service) latestPanels(ctx context.Context, sc scope) (map[string]struct{}, error) {
	if sc.target.Kind != KindDashboard {
		return nil, nil
	}
	latest, err := s.dashboards.LatestVersion(ctx, sc.target.ID)
	if err != nil {
		return nil, err
	}
	return s.panels(ctx, sc.target.ID, latest)
}

func (s *Service) panels(ctx context.Context, dashboardID pgtype.UUID, version int) (map[string]struct{}, error) {
	key := panelKey{dashboard: dashboardID, version: version}
	if set, ok := s.panelSets.get(key); ok {
		return set, nil
	}
	d, err := s.dashboards.VersionSpec(ctx, dashboardID, version)
	if err != nil {
		return nil, err
	}
	set := panelSet(d)
	s.panelSets.put(key, set)
	return set, nil
}

func panelSet(d *spec.Dashboard) map[string]struct{} {
	entries := d.AllPanels()
	set := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		set[e.Panel.ID] = struct{}{}
	}
	return set
}
