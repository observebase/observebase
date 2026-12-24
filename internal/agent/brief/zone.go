package brief

import (
	"time"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/pkg/spec"
)

func zoneAt(name string, at time.Time) *tools.BriefZone {
	loc, err := spec.LoadZone(name)
	if name == "" || err != nil {
		return nil
	}
	_, offset := at.In(loc).Zone()
	return &tools.BriefZone{Label: tools.ZoneLabel(loc, at), OffsetSeconds: offset}
}
