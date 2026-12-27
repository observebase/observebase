package brief

import (
	"slices"
	"time"

	"github.com/observebase/observebase/internal/agent/prompts"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/pkg/spec"
)

var clock = time.Now

type Task struct {
	Mode          tools.Mode
	Source        revisions.Source
	Prompt        string
	PanelID       string
	From, To      *time.Time
	ContinueNote  string
	Continues     bool
	ExtraCalls    int
	Attempt       int
	Investigation bool
	Observations  []string
	TimeZone      string
	AsOf          *time.Time
	Withheld      bool
	Knowledge     []tools.BriefKnowledge
	Pointer       Pointer

	Datasources []string
	Services    []string
	Context     []revisions.ContextRef

	BuildNew bool

	KindChanges []string

	StartsThreads bool

	MayAsk    bool
	Questions []tools.BriefQuestion
}

type Pointer struct {
	Anchor        *anchor.Anchor
	BlockID       string
	ObservationID string
	ThreadAsk     bool
}

type View struct {
	Current *Revision
	Build   *dashboards.Build
}

type Revision struct {
	DashboardID string
	Number      int
	Spec        *spec.Dashboard
	Unverified  dashboards.Unverified
	Conversion  []tools.Attention
}

func (t Task) now() time.Time {
	if t.AsOf != nil {
		return *t.AsOf
	}
	return clock()
}

func guideTypes(statuses []datasource.Status) []spec.DatasourceType {
	var types []spec.DatasourceType
	for _, s := range statuses {
		for _, t := range prompts.GuideTypes(s.Type, s.Source == datasource.SourceBuiltin) {
			if !slices.Contains(types, t) {
				types = append(types, t)
			}
		}
	}
	return types
}
