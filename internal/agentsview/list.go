package agentsview

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	KindBuiltin        = "builtin"
	KindCustom         = "custom"
	KindMCP            = "mcp"
	KindServiceAccount = "service_account"
	KindA2A            = "a2a"
)

var (
	Kinds  = []string{KindBuiltin, KindCustom, KindMCP, KindServiceAccount, KindA2A}
	States = []string{"active", "paused", "paused_budget", "paused_admin", "stopped_lost_access", "unreachable"}
)

var ErrInvalidFilter = errors.New("invalid agent filter")

type Filter struct {
	Kind  string
	State string
	Owner pgtype.UUID
	Query string

	Choice *Choice
}

func (f Filter) valid() bool {
	return (f.Kind == "" || slices.Contains(Kinds, f.Kind)) && (f.State == "" || slices.Contains(States, f.State))
}

type OwnerJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type LastRunJSON struct {
	ID            string `json:"id"`
	State         string `json:"state"`
	ResultKind    string `json:"result_kind"`
	Investigation bool   `json:"investigation"`
	CreatedAt     string `json:"created_at"`
}

type TriggerJSON struct {
	Kind     string          `json:"kind"`
	Event    json.RawMessage `json:"event,omitempty"`
	Rule     json.RawMessage `json:"rule,omitempty"`
	Schedule json.RawMessage `json:"schedule"`
}

type AgentJSON struct {
	ID               string        `json:"id"`
	Kind             string        `json:"kind"`
	Name             string        `json:"name"`
	State            string        `json:"state"`
	Owner            *OwnerJSON    `json:"owner"`
	Presence         *string       `json:"presence"`
	LastSeenAt       *string       `json:"last_seen_at"`
	Triggers         []TriggerJSON `json:"triggers"`
	TriggerCount     int           `json:"trigger_count"`
	Role             *string       `json:"role"`
	EndpointHost     *string       `json:"endpoint_host"`
	WriteMode        *string       `json:"write_mode"`
	RunWaitHours     *int32        `json:"run_wait_hours"`
	ConnectedAt      *string       `json:"connected_at"`
	GrantID          *string       `json:"grant_id"`
	ServiceAccountID *string       `json:"service_account_id"`
	UpdatedAt        string        `json:"updated_at"`
	*AgentUseJSON
}

type AgentUseJSON struct {
	LastRun           *LastRunJSON `json:"last_run"`
	MonthCostUSD      *float64     `json:"month_cost_usd"`
	MonthUnpricedRuns int          `json:"month_unpriced_runs"`
	MonthlyCapUSD     *float64     `json:"monthly_cap_usd"`
}

type Listing struct {
	Agents []AgentJSON `json:"agents"`
	httpapi.Page
}

func (h *Handler) List(ctx context.Context, caller auth.Principal, f Filter, window httpapi.OffsetPage) (Listing, error) {
	if !f.valid() {
		return Listing{}, ErrInvalidFilter
	}
	count, err := h.countParams(ctx, caller, f)
	if err != nil {
		return Listing{}, err
	}
	limit, offset := db.LimitOffset(window)
	q := h.db.Queries()
	total, err := q.CountAgents(ctx, count)
	if err != nil {
		return Listing{}, fmt.Errorf("count agents: %w", err)
	}
	rows, err := q.ListAgents(ctx, dbsqlc.ListAgentsParams{
		CallerID: count.CallerID, CallerKind: count.CallerKind, SeesAll: count.SeesAll, ReadsEveryRun: caller.Superuser(), Folders: count.Folders,
		Kind: count.Kind, State: count.State, Owner: count.Owner, Q: count.Q, ModuleOff: count.ModuleOff, Kinds: count.Kinds, AgentID: count.AgentID,
		MonthStart: pgtype.Timestamptz{Time: monthStart(time.Now()), Valid: true},
		RowLimit:   limit.Int32,
		RowOffset:  offset,
	})
	if err != nil {
		return Listing{}, fmt.Errorf("list agents: %w", err)
	}
	out := Listing{Agents: make([]AgentJSON, 0, len(rows)), Page: window.Page(int(total))}
	for _, row := range rows {
		agent, err := newAgentJSON(row, count.SeesAll)
		if err != nil {
			return Listing{}, err
		}
		out.Agents = append(out.Agents, agent)
	}
	return out, nil
}

func (h *Handler) countParams(ctx context.Context, caller auth.Principal, f Filter) (dbsqlc.CountAgentsParams, error) {
	callerID, err := db.ParseUUID(caller.ID)
	if err != nil {
		return dbsqlc.CountAgentsParams{}, fmt.Errorf("caller id: %w", err)
	}
	levels, err := folders.NewAccess(h.db).Levels(ctx, caller)
	if err != nil && !errors.Is(err, folders.ErrForbidden) {
		return dbsqlc.CountAgentsParams{}, fmt.Errorf("folder access: %w", err)
	}
	params := dbsqlc.CountAgentsParams{
		CallerID:   callerID,
		CallerKind: string(caller.Kind),
		SeesAll:    caller.Role.AtLeast(auth.RoleAdmin),
		Folders:    levels.Visible(),
		Kind:       optionalFilter(f.Kind),
		State:      optionalFilter(f.State),
		Owner:      f.Owner,
		Q:          optionalFilter(f.Query),
		ModuleOff:  h.observebase.ModuleOn != nil && !h.observebase.ModuleOn(ctx),
	}
	if f.Choice != nil {
		params.Kinds, params.AgentID = f.Choice.Kinds, f.Choice.Agent
	}
	return params, nil
}

func describeKind(out *AgentJSON, row dbsqlc.ListAgentsRow, seesAll bool) error {
	if row.Kind == KindCustom || row.Kind == KindA2A {
		triggers, err := triggersOf(row.Triggers, row.Whole)
		if err != nil {
			return fmt.Errorf("triggers of agent %s: %w", out.ID, err)
		}
		out.Triggers = triggers
	}
	if row.Role != "" && (row.Kind == KindA2A || row.Kind == KindServiceAccount && seesAll) {
		out.Role = &row.Role
	}
	if row.Kind == KindA2A {
		if host := hostOf(row.EndpointUrl.String); host != "" {
			out.EndpointHost = &host
		}
		if row.WriteMode.Valid {
			out.WriteMode = &row.WriteMode.String
		}
	}
	if row.Kind == KindMCP && row.ConnectedAt.Valid {
		at := httpapi.FormatTime(row.ConnectedAt.Time)
		out.ConnectedAt = &at
	}
	out.GrantID, out.ServiceAccountID = pageIDs(row)
	return nil
}

func pageIDs(row dbsqlc.ListAgentsRow) (grant, account *string) {
	if row.Kind == KindMCP && row.GrantID.Valid {
		id := row.GrantID.String()
		grant = &id
	}
	if row.Kind == KindServiceAccount && row.ServiceAccountID.Valid {
		id := row.ServiceAccountID.String()
		account = &id
	}
	return grant, account
}

func lastResultKind(row dbsqlc.ListAgentsRow) string {
	marker := revisions.CommitMarker{State: revisions.State(row.LastRunState), Kind: row.LastRunCommittedKind, Version: row.LastRunCommittedVersion, DashboardID: row.LastRunCommittedDashboardID}
	if pending, ok := revisions.PendingResultOf(marker); ok {
		return string(pending.ResultKind(row.LastRunObservationID))
	}
	return cmp.Or(string(revisions.ReportedResultKind(row.LastRunResultKind, row.LastRunObservationID)), "none")
}

func optionalFilter(v string) pgtype.Text {
	return pgtype.Text{String: v, Valid: v != ""}
}

func monthStart(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func newAgentJSON(row dbsqlc.ListAgentsRow, seesAll bool) (AgentJSON, error) {
	out := AgentJSON{
		ID:           row.ID.String(),
		Kind:         row.Kind,
		Name:         row.Name,
		State:        row.State,
		Triggers:     []TriggerJSON{},
		TriggerCount: int(row.TriggerCount),
		UpdatedAt:    httpapi.FormatTime(row.UpdatedAt.Time),
	}
	if err := describeKind(&out, row, seesAll); err != nil {
		return AgentJSON{}, err
	}
	if row.OwnerID.Valid {
		out.Owner = &OwnerJSON{Kind: row.OwnerKind, ID: row.OwnerID.String(), Name: row.OwnerName}
	}
	if row.Whole {
		out.AgentUseJSON = useOf(row)
	}
	if row.Kind != KindBuiltin && row.Kind != KindCustom {
		out.RunWaitHours = &row.RunWaitHours
	}
	if row.Kind == KindMCP || row.Kind == KindServiceAccount {
		state, seen := presenceOf(row.WorkerSeenAt, row.WorkerWorking, row.CheckedAt)
		name := string(state)
		out.Presence, out.LastSeenAt = &name, seen
	}
	return out, nil
}

func useOf(row dbsqlc.ListAgentsRow) *AgentUseJSON {
	out := &AgentUseJSON{MonthUnpricedRuns: int(row.MonthUnpriced)}
	if row.LastRunID.Valid {
		out.LastRun = &LastRunJSON{
			ID: row.LastRunID.String(), State: row.LastRunState, ResultKind: lastResultKind(row),
			Investigation: row.LastRunInvestigation, CreatedAt: httpapi.FormatTime(row.LastRunCreatedAt.Time),
		}
	}
	if row.MonthPriced > 0 || row.MonthUnpriced == 0 {
		out.MonthCostUSD = &row.MonthCostUsd
	}
	if (row.Kind == KindCustom || row.Kind == KindA2A) && row.MonthlyCapUsd.Valid {
		out.MonthlyCapUSD = &row.MonthlyCapUsd.Float64
	}
	return out
}

type storedTrigger struct {
	Kind   string          `json:"kind"`
	Filter json.RawMessage `json:"filter"`
}

func triggersOf(raw []byte, whole bool) ([]TriggerJSON, error) {
	var stored []storedTrigger
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, err
	}
	out := make([]TriggerJSON, 0, len(stored))
	for _, t := range stored {
		item := TriggerJSON{Kind: t.Kind, Event: json.RawMessage("null"), Rule: json.RawMessage("null"), Schedule: json.RawMessage("null")}
		switch t.Kind {
		case "event":
			item.Event = t.Filter
		case "rule":
			item.Rule = t.Filter
		case "schedule":
			item.Schedule = t.Filter
		default:
			continue
		}
		if !whole {
			item.Event, item.Rule = nil, nil
		}
		out = append(out, item)
	}
	return out, nil
}

func hostOf(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
