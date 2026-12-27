package brief

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/observebase/observebase/internal/agent/prompts"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/revisions"
)

func Structured(statuses []datasource.Status, everyone func(uid string) bool, t Task, v View, draft json.RawMessage) tools.RunBrief {
	statuses = inScope(statuses, t.Datasources)
	out := tools.RunBrief{
		Request:     structuredRequest(t),
		Datasources: make([]tools.BriefDatasource, len(statuses)),
		Knowledge:   append([]tools.BriefKnowledge{}, t.Knowledge...),
		Withheld:    t.Withheld,
		Guide:       tools.BriefGuide{Text: prompts.GuideFor(guideTypes(statuses)), Schema: prompts.Schema()},
	}
	for i, s := range statuses {
		out.Datasources[i] = tools.BriefDatasource{Status: s, Everyone: everyone != nil && everyone(s.UID)}
	}
	if c := v.Current; c != nil {
		out.Current = &tools.BriefRevision{DashboardID: c.DashboardID, Number: c.Number, Spec: c.Spec, Unverified: c.Unverified, Conversion: slices.Clone(c.Conversion)}
	}
	if b := v.Build; b != nil {
		p := b.Progress()
		out.Build = &tools.BriefBuild{
			BaseVersion: b.BaseVersion, Spec: b.Spec, Unverified: b.Unverified,
			Progress: tools.BuildProgress{Saves: b.Saves, Panels: p.Panels, PlannedPanels: p.PlannedPanels},
		}
	}
	if t.Mode == tools.ModeSuggest && len(draft) > 0 {
		out.Draft = slices.Clone(draft)
	}
	return out
}

func structuredRequest(t Task) tools.BriefRequest {
	return tools.BriefRequest{
		Mode: t.Mode, Source: string(t.Source), Prompt: t.Prompt, PanelID: nonEmpty(t.PanelID),
		From: inUTC(t.From), To: inUTC(t.To), TimeZone: nonEmpty(t.TimeZone), Zone: zoneAt(t.TimeZone, t.now()), AsOf: inUTC(t.AsOf),
		ContinueNote: nonEmpty(t.ContinueNote), Continues: t.Continues, ExtraCalls: t.ExtraCalls, Attempt: t.Attempt,
		Investigation: t.Investigation, Observations: slices.Clone(t.Observations),
		Pointer: tools.BriefPointer{
			Anchor: t.Pointer.Anchor, BlockID: nonEmpty(t.Pointer.BlockID), ObservationID: nonEmpty(t.Pointer.ObservationID), ThreadAsk: t.Pointer.ThreadAsk,
		},
		DatasourceUIDs: names(t.Datasources), Services: names(t.Services),
		Context:  contextOf(t.Context),
		BuildNew: t.BuildNew, KindChanges: names(t.KindChanges), StartsThreads: t.StartsThreads,
		MayAsk: t.MayAsk, Questions: append([]tools.BriefQuestion{}, t.Questions...),
	}
}

func contextOf(refs []revisions.ContextRef) []revisions.ContextRef {
	if refs == nil {
		return []revisions.ContextRef{}
	}
	return slices.Clone(refs)
}

func inScope(statuses []datasource.Status, uids []string) []datasource.Status {
	if len(uids) == 0 {
		return statuses
	}
	return slices.DeleteFunc(slices.Clone(statuses), func(s datasource.Status) bool { return !slices.Contains(uids, s.UID) })
}

func names(in []string) []string {
	if in == nil {
		return []string{}
	}
	return slices.Clone(in)
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func inUTC(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	at := t.UTC()
	return &at
}
