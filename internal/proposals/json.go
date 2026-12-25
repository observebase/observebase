package proposals

import (
	"time"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/pkg/spec"
)

type authorJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type SummaryJSON struct {
	ID             string      `json:"id"`
	Kind           string      `json:"kind"`
	DashboardID    string      `json:"dashboard_id"`
	State          string      `json:"state"`
	Title          string      `json:"title"`
	Revision       int         `json:"revision"`
	BaseVersion    int         `json:"base_version"`
	Summary        string      `json:"summary"`
	Author         authorJSON  `json:"author"`
	Actor          actor.JSON  `json:"actor"`
	Origin         *string     `json:"origin"`
	OriginClient   *string     `json:"origin_client"`
	RunID          *string     `json:"run_id"`
	Awaits         string      `json:"awaits"`
	CreatedAt      string      `json:"created_at"`
	UpdatedAt      string      `json:"updated_at"`
	ClosedAt       *string     `json:"closed_at"`
	ClosedBy       *authorJSON `json:"closed_by"`
	CloseReason    *string     `json:"close_reason"`
	MergedVersion  *int        `json:"merged_version"`
	Behind         bool        `json:"behind"`
	LatestVersion  int         `json:"latest_version"`
	AllowedActions []string    `json:"allowed_actions"`
	Warning        string      `json:"warning,omitempty"`
}

type ProposalJSON struct {
	SummaryJSON
	Spec          *spec.Dashboard   `json:"spec"`
	Changes       []spec.UnitChange `json:"changes"`
	Diff          []spec.Change     `json:"diff"`
	Conflicts     []spec.Conflict   `json:"conflicts"`
	Mergeability  *string           `json:"mergeability"`
	TargetVersion *int              `json:"target_version"`
	PanelCounts   PanelCounts       `json:"panel_counts"`
	PanelChanges  []PanelChange     `json:"panel_changes"`
	WaitingFor    *waitingForJSON   `json:"waiting_for"`
	QueryCheck    *queryCheckJSON   `json:"query_check"`
}

type queryCheckJSON struct {
	CheckedPanels  int `json:"checked_panels"`
	PanelsWithData int `json:"panels_with_data"`
}

type waitingForJSON struct {
	Kind string      `json:"kind"`
	User *authorJSON `json:"user"`
}

type listJSON struct {
	Proposals  []SummaryJSON `json:"proposals"`
	NextCursor *string       `json:"next_cursor"`
}

type changedJSON struct {
	Error    string `json:"error"`
	Code     string `json:"code"`
	Revision int    `json:"revision"`
}

func newAuthorJSON(a Author) authorJSON {
	return authorJSON(a)
}

func authorActor(i Item) actor.Actor {
	return actor.Actor{
		Kind:   auth.PrincipalKind(i.Author.Kind),
		ID:     i.Author.ID,
		Name:   i.Author.Name,
		Origin: origin.Origin{Kind: origin.Kind(i.Origin), Client: i.OriginClient},
		RunID:  i.RunID,
		Agent:  i.Agent,
	}
}

func timeText(t *time.Time) *string {
	if t == nil {
		return nil
	}
	return httpapi.OptionalString(httpapi.FormatTime(*t))
}

func NewMergedJSON(p Proposal) SummaryJSON {
	body := NewSummaryJSON(p.Item)
	body.Warning = p.Warning
	return body
}

func NewSummaryJSON(i Item) SummaryJSON {
	actions := make([]string, len(i.AllowedActions))
	for n, a := range i.AllowedActions {
		actions[n] = string(a)
	}
	out := SummaryJSON{
		ID:             i.ID,
		Kind:           SubjectDashboard,
		DashboardID:    i.DashboardID,
		State:          string(i.State),
		Title:          i.Title,
		Revision:       i.Revision,
		BaseVersion:    i.BaseVersion,
		Summary:        i.Summary,
		Author:         newAuthorJSON(i.Author),
		Actor:          authorActor(i).JSON(),
		Origin:         httpapi.OptionalString(i.Origin),
		OriginClient:   httpapi.OptionalString(i.OriginClient),
		RunID:          httpapi.OptionalString(i.RunID),
		Awaits:         string(i.Awaits),
		CreatedAt:      httpapi.FormatTime(i.CreatedAt),
		UpdatedAt:      httpapi.FormatTime(i.UpdatedAt),
		ClosedAt:       timeText(i.ClosedAt),
		CloseReason:    i.CloseReason,
		MergedVersion:  i.MergedVersion,
		Behind:         i.Behind,
		LatestVersion:  i.LatestVersion,
		AllowedActions: actions,
	}
	if i.ClosedBy != nil {
		closer := newAuthorJSON(*i.ClosedBy)
		out.ClosedBy = &closer
	}
	return out
}

func NewProposalJSON(p Proposal) ProposalJSON {
	return ProposalJSON{
		SummaryJSON:   NewSummaryJSON(p.Item),
		Spec:          p.Spec,
		Changes:       p.Changes,
		Diff:          p.Diff,
		Conflicts:     p.Conflicts,
		Mergeability:  httpapi.OptionalString(string(p.Mergeability())),
		TargetVersion: p.Target,
		PanelCounts:   p.Counts,
		PanelChanges:  p.Panels,
		WaitingFor:    newWaitingForJSON(p.Waiting),
		QueryCheck:    newQueryCheckJSON(p.Check),
	}
}

func newQueryCheckJSON(c *dashboards.QueryCheck) *queryCheckJSON {
	if c == nil {
		return nil
	}
	return &queryCheckJSON{CheckedPanels: c.Checked, PanelsWithData: c.WithData}
}

func newWaitingForJSON(w *WaitingFor) *waitingForJSON {
	if w == nil {
		return nil
	}
	out := &waitingForJSON{Kind: string(w.Kind)}
	if w.User != nil {
		user := newAuthorJSON(*w.User)
		out.User = &user
	}
	return out
}
