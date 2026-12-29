package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/paging"
)

type TriggerDefinition struct {
	ID              string          `json:"id"`
	Kind            string          `json:"kind"`
	Filter          json.RawMessage `json:"filter"`
	CooldownSeconds int             `json:"cooldown_seconds"`
}

type Definition struct {
	Name           string              `json:"name"`
	Instructions   string              `json:"instructions"`
	DatasourceUIDs []string            `json:"datasource_uids"`
	FolderIDs      []string            `json:"folder_ids"`
	Tools          []string            `json:"tools"`
	TellUserIDs    []string            `json:"tell_user_ids"`
	TellTeamIDs    []string            `json:"tell_team_ids"`
	Model          *string             `json:"model"`
	Effort         *string             `json:"effort"`
	CostCapUSD     *float64            `json:"cost_cap_usd"`
	MonthlyCapUSD  *float64            `json:"monthly_cap_usd"`
	Triggers       []TriggerDefinition `json:"triggers"`
	A2A            *a2aJSON            `json:"a2a"`
}

type snapshot struct {
	agent    dbsqlc.Agent
	triggers []dbsqlc.AgentTrigger
}

func snapshotOf(ctx context.Context, q *dbsqlc.Queries, agent dbsqlc.Agent) (snapshot, error) {
	triggers, err := q.ListAgentTriggers(ctx, agent.ID)
	if err != nil {
		return snapshot{}, fmt.Errorf("list the triggers of a custom agent: %w", err)
	}
	return snapshot{agent: agent, triggers: triggers}, nil
}

func (s snapshot) definition() Definition {
	a := s.agent
	out := Definition{
		Name:           a.Name,
		Instructions:   a.Instructions.String,
		DatasourceUIDs: nonNil(a.DatasourceUids),
		FolderIDs:      nonNil(uuidStrings(a.FolderIds)),
		Tools:          nonNil(a.Tools),
		TellUserIDs:    nonNil(uuidStrings(a.TellUserIds)),
		TellTeamIDs:    nonNil(uuidStrings(a.TellTeamIds)),
		Model:          textPtr(a.Model),
		Effort:         textPtr(a.Effort),
		CostCapUSD:     floatPtr(a.CostCapUsd),
		MonthlyCapUSD:  floatPtr(a.MonthlyCapUsd),
		Triggers:       make([]TriggerDefinition, len(s.triggers)),
		A2A:            a2aJSONOf(a2aOf(a)),
	}
	for i, t := range s.triggers {
		out.Triggers[i] = TriggerDefinition{ID: t.ID.String(), Kind: t.Kind, Filter: json.RawMessage(t.Filter), CooldownSeconds: int(t.CooldownSeconds)}
	}
	return out
}

const (
	howEdited        = "edited"
	howAskedObserver = "asked_observer"
)

type origin struct {
	how          string
	runID        string
	restoredFrom int32
}

var (
	editedByHand = origin{how: howEdited}
	created      origin
)

func recordVersion(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, before, after snapshot, changed []string, from origin) error {
	onlyAudited := map[string]any{
		"from_name": before.agent.Name,
		"before":    before.definition(),
		"after":     after.definition(),
		"how":       from.how,
	}
	if from.runID != "" {
		onlyAudited["run_id"] = from.runID
	}
	if err := show(ctx, q, by, activity.TypeCustomAgentUpdated, after.agent, shownChange{Changed: changed, Version: after.agent.Version}, onlyAudited); err != nil {
		return err
	}
	return writeVersion(ctx, q, by, after, changed, from)
}

func writeVersion(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, snap snapshot, changed []string, from origin) error {
	definition, err := json.Marshal(snap.definition())
	if err != nil {
		return fmt.Errorf("encode the definition of a custom agent: %w", err)
	}
	params := dbsqlc.InsertCustomAgentVersionParams{
		AgentID:    snap.agent.ID,
		Version:    snap.agent.Version,
		Definition: definition,
		Changed:    nonNil(changed),
		How:        pgtype.Text{String: from.how, Valid: from.how != ""},
		AuthorKind: string(by.Kind),
		AuthorName: by.Name,
	}
	if err := params.AuthorID.Scan(by.ID); err != nil {
		return fmt.Errorf("author id %q: %w", by.ID, err)
	}
	if from.restoredFrom > 0 {
		params.RestoredFrom = pgtype.Int4{Int32: from.restoredFrom, Valid: true}
	}
	if from.runID != "" {
		if err := params.RunID.Scan(from.runID); err != nil {
			return fmt.Errorf("run id %q: %w", from.runID, err)
		}
	}
	if err := q.InsertCustomAgentVersion(ctx, params); err != nil {
		return fmt.Errorf("write a version of a custom agent: %w", err)
	}
	return nil
}

func (s *store) bumpingTriggers(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, current dbsqlc.Agent, change func() error) error {
	before, err := snapshotOf(ctx, q, current)
	if err != nil {
		return err
	}
	if err := change(); err != nil {
		return err
	}
	bumped, err := q.BumpCustomAgentVersion(ctx, current.ID)
	if err != nil {
		return fmt.Errorf("bump the version of a custom agent: %w", err)
	}
	after, err := snapshotOf(ctx, q, bumped)
	if err != nil {
		return err
	}
	return recordVersion(ctx, q, by, before, after, []string{"triggers"}, editedByHand)
}

type VersionActor struct {
	Kind string
	ID   string
	Name string
}

type Version struct {
	Version      int
	At           time.Time
	Actor        VersionActor
	Changed      []string
	Before       *Definition
	After        Definition
	How          string
	RestoredFrom *int
	RunID        string
}

type VersionListing struct {
	Versions []Version
	Total    int
	Window   httpapi.OffsetPage
}

type versionRow struct {
	Version          int32
	Definition       []byte
	BeforeDefinition []byte
	Changed          []string
	How              pgtype.Text
	RestoredFrom     pgtype.Int4
	RunID            pgtype.UUID
	AuthorKind       string
	AuthorID         pgtype.UUID
	AuthorName       string
	CreatedAt        pgtype.Timestamptz
}

func versionOf(row versionRow) (Version, error) {
	out := Version{
		Version: int(row.Version),
		At:      row.CreatedAt.Time,
		Actor:   VersionActor{Kind: row.AuthorKind, ID: row.AuthorID.String(), Name: row.AuthorName},
		Changed: row.Changed,
		How:     row.How.String,
	}
	if err := json.Unmarshal(row.Definition, &out.After); err != nil {
		return Version{}, fmt.Errorf("read version %d of a custom agent: %w", row.Version, err)
	}
	if row.BeforeDefinition != nil {
		var before Definition
		if err := json.Unmarshal(row.BeforeDefinition, &before); err != nil {
			return Version{}, fmt.Errorf("read the version before %d of a custom agent: %w", row.Version, err)
		}
		out.Before = &before
	}
	if row.RestoredFrom.Valid {
		from := int(row.RestoredFrom.Int32)
		out.RestoredFrom = &from
	}
	if row.RunID.Valid {
		out.RunID = row.RunID.String()
	}
	return out, nil
}

func (s *Service) Versions(ctx context.Context, by auth.Principal, id pgtype.UUID, page httpapi.PageRequest) (VersionListing, error) {
	if _, err := s.openKept(ctx, by, id); err != nil {
		return VersionListing{}, err
	}
	window, err := paging.WindowOf(page)
	if err != nil {
		return VersionListing{}, ErrInvalidCursor
	}
	q := s.store.db.Queries()
	limit, offset := db.LimitOffset(window)
	rows, err := q.ListCustomAgentVersions(ctx, dbsqlc.ListCustomAgentVersionsParams{AgentID: id, Lim: limit, RowOffset: offset})
	if err != nil {
		return VersionListing{}, fmt.Errorf("list the versions of a custom agent: %w", err)
	}
	total, err := q.CountCustomAgentVersions(ctx, id)
	if err != nil {
		return VersionListing{}, fmt.Errorf("count the versions of a custom agent: %w", err)
	}
	out := VersionListing{Versions: make([]Version, len(rows)), Total: int(total), Window: window}
	for i, r := range rows {
		if out.Versions[i], err = s.readableVersion(ctx, by, versionRow(r)); err != nil {
			return VersionListing{}, err
		}
	}
	return out, nil
}

func (s *Service) Version(ctx context.Context, by auth.Principal, id pgtype.UUID, version int32) (Version, error) {
	if _, err := s.openKept(ctx, by, id); err != nil {
		return Version{}, err
	}
	row, err := s.store.db.Queries().GetCustomAgentVersion(ctx, dbsqlc.GetCustomAgentVersionParams{AgentID: id, Version: version})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Version{}, ErrVersionNotFound
	case err != nil:
		return Version{}, fmt.Errorf("get a version of a custom agent: %w", err)
	}
	return s.readableVersion(ctx, by, versionRow(row))
}

func (s *Service) readableVersion(ctx context.Context, by auth.Principal, row versionRow) (Version, error) {
	out, err := versionOf(row)
	if err != nil {
		return Version{}, err
	}
	out.RunID, err = s.openableRun(ctx, by, out.RunID)
	return out, err
}

func (s *Service) openableRun(ctx context.Context, by auth.Principal, runID string) (string, error) {
	if runID == "" {
		return "", nil
	}
	id, err := db.ParseUUID(runID)
	if err != nil {
		return "", nil
	}
	switch _, err := s.ReadDraft(ctx, by, id); {
	case errors.Is(err, ErrDraftNotFound):
		return "", nil
	case err != nil:
		return "", err
	}
	return runID, nil
}

func (s *Service) Revert(ctx context.Context, by auth.Principal, id pgtype.UUID, version int32) (Agent, error) {
	target, err := s.Version(ctx, by, id, version)
	if err != nil {
		return Agent{}, err
	}
	base, err := s.ChangeBase(ctx, by, id)
	if err != nil {
		return Agent{}, err
	}
	in, err := target.After.input()
	if err != nil {
		return Agent{}, err
	}
	proposal := base.Propose(in)
	if proposal.Change.Empty() {
		return Agent{}, ErrVersionIsCurrent
	}
	proposal.Change.RestoredFrom = version
	return s.Apply(ctx, by, id, proposal.Change)
}

func (d Definition) input() (Input, error) {
	model, effort := valueOr(d.Model, ""), valueOr(d.Effort, "")
	in := Input{
		Name:           d.Name,
		Instructions:   d.Instructions,
		DatasourceUIDs: d.DatasourceUIDs,
		Tools:          d.Tools,
		Model:          &model,
		Effort:         &effort,
		CostCapUSD:     LimitOf(d.CostCapUSD),
		MonthlyCapUSD:  LimitOf(d.MonthlyCapUSD),
		Triggers:       make([]TriggerInput, len(d.Triggers)),
	}
	var err error
	if in.FolderIDs, err = parseUUIDs(d.FolderIDs); err != nil {
		return Input{}, err
	}
	if in.TellUserIDs, err = parseUUIDs(d.TellUserIDs); err != nil {
		return Input{}, err
	}
	if in.TellTeamIDs, err = parseUUIDs(d.TellTeamIDs); err != nil {
		return Input{}, err
	}
	for i, t := range d.Triggers {
		if in.Triggers[i], err = t.input(); err != nil {
			return Input{}, err
		}
	}
	return in, nil
}

func (t TriggerDefinition) input() (TriggerInput, error) {
	cooldown := t.CooldownSeconds
	in := TriggerInput{Kind: t.Kind, CooldownSeconds: &cooldown}
	var err error
	switch t.Kind {
	case KindEvent:
		in.Event = &EventFilter{}
		err = json.Unmarshal(t.Filter, in.Event)
	case KindRule:
		in.Rule = &RuleFilter{}
		err = json.Unmarshal(t.Filter, in.Rule)
	case KindSchedule:
		in.Schedule = &ScheduleFilter{}
		err = json.Unmarshal(t.Filter, in.Schedule)
	}
	if err != nil {
		return TriggerInput{}, fmt.Errorf("read the %s trigger of a custom agent version: %w", t.Kind, err)
	}
	return in, nil
}

func parseUUIDs(raw []string) ([]pgtype.UUID, error) {
	out := make([]pgtype.UUID, len(raw))
	for i, s := range raw {
		id, err := db.ParseUUID(s)
		if err != nil {
			return nil, fmt.Errorf("read id %q of a custom agent version: %w", s, err)
		}
		out[i] = id
	}
	return out, nil
}

type versionActorJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type VersionJSON struct {
	Version      int              `json:"version"`
	At           string           `json:"at"`
	Actor        versionActorJSON `json:"actor"`
	Changed      []string         `json:"changed"`
	Before       *Definition      `json:"before"`
	After        *Definition      `json:"after"`
	How          *string          `json:"how"`
	RestoredFrom *int             `json:"restored_from"`
	RunID        *string          `json:"run_id"`
}

type VersionsJSON struct {
	Versions []VersionJSON `json:"versions"`
	httpapi.Page
}

func VersionJSONOf(v Version) VersionJSON {
	return VersionJSON{
		Version:      v.Version,
		At:           httpapi.FormatTime(v.At),
		Actor:        versionActorJSON(v.Actor),
		Changed:      nonNil(v.Changed),
		Before:       v.Before,
		After:        &v.After,
		How:          httpapi.OptionalString(v.How),
		RestoredFrom: v.RestoredFrom,
		RunID:        httpapi.OptionalString(v.RunID),
	}
}

func VersionsJSONOf(l VersionListing) VersionsJSON {
	out := VersionsJSON{Versions: make([]VersionJSON, len(l.Versions)), Page: l.Window.Page(l.Total)}
	for i, v := range l.Versions {
		out.Versions[i] = VersionJSONOf(v)
	}
	return out
}

func (h *Handler) versions(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	page, ok := httpapi.PageParams(c, defaultLimit)
	if !ok {
		return
	}
	found, err := h.service.Versions(c.Request.Context(), httpapi.Caller(c), id, page)
	if err != nil {
		h.fail(c, "list versions of a custom agent", err)
		return
	}
	c.JSON(http.StatusOK, VersionsJSONOf(found))
}

func versionParam(c *gin.Context) (int32, bool) {
	n, err := strconv.ParseInt(c.Param("version"), 10, 32)
	if err != nil || n < 1 {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "version must be a positive integer")
		return 0, false
	}
	return int32(n), true
}

func (h *Handler) version(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	n, ok := versionParam(c)
	if !ok {
		return
	}
	found, err := h.service.Version(c.Request.Context(), httpapi.Caller(c), id, n)
	if err != nil {
		h.fail(c, "read a version of a custom agent", err)
		return
	}
	c.JSON(http.StatusOK, VersionJSONOf(found))
}

func (h *Handler) revert(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	n, ok := versionParam(c)
	if !ok {
		return
	}
	saved, err := h.service.Revert(c.Request.Context(), httpapi.Caller(c), id, n)
	if err != nil {
		h.fail(c, "revert a custom agent", err)
		return
	}
	c.JSON(http.StatusOK, JSONOf(saved))
}
