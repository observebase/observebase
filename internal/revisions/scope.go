package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/runresults"
	"github.com/observebase/observebase/internal/usertext"
)

const (
	MaxScopeDatasources = 20
	MaxScopeServices    = 20
	maxScopeNameRunes   = 200
)

type Scope struct {
	From           string      `json:"from,omitempty"`
	To             string      `json:"to,omitempty"`
	TimeZone       string      `json:"time_zone,omitempty"`
	AsOf           *time.Time  `json:"as_of,omitempty"`
	DatasourceUIDs []string    `json:"datasource_uids,omitempty"`
	Services       []string    `json:"services,omitempty"`
	Signal         string      `json:"signal,omitempty"`
	Agent          *AgentScope `json:"agent,omitempty"`
}

var signals = []string{"logs", "traces", "metrics"}

func checkSignal(raw string) (string, error) {
	signal := strings.TrimSpace(raw)
	if !slices.Contains(signals, signal) {
		return "", refused("signal must be logs, traces or metrics")
	}
	return signal, nil
}

type AgentScope struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Tools          []string `json:"tools"`
	DatasourceUIDs []string `json:"datasource_uids,omitempty"`
	FolderIDs      []string `json:"folder_ids,omitempty"`
	CostCapUSD     float64  `json:"cost_cap_usd"`
	TriggerID      string   `json:"trigger_id,omitempty"`
	Hop            int      `json:"hop,omitempty"`
	AlertID        string   `json:"alert_id,omitempty"`
	A2A            bool     `json:"a2a,omitempty"`
	Asked          bool     `json:"asked,omitempty"`
	Started        bool     `json:"-"`
	Model          *string  `json:"-"`
	Effort         *string  `json:"-"`
}

const CodeOutsideAgentScope = "outside_agent_scope"

func (a *AgentScope) narrow(chosen []string) []string {
	if a == nil || !a.Asked || len(a.DatasourceUIDs) == 0 {
		return chosen
	}
	if shared := sharedNames(a.DatasourceUIDs, chosen); len(shared) > 0 {
		return shared
	}
	return a.DatasourceUIDs
}

func (a *AgentScope) choice(model, effort *string) (*string, *string) {
	switch {
	case a == nil || !a.Asked:
		return model, effort
	case a.Model != nil:
		return a.Model, a.Effort
	case a.Effort != nil:
		return model, a.Effort
	}
	return model, effort
}

func (s Scope) forAgent(ctx context.Context, agent AgentScope) (Scope, error) {
	s.Agent = &agent
	chosen := unionNames(s.DatasourceUIDs, contextDatasources(contextFrom(ctx)))
	if agent.Asked && len(agent.DatasourceUIDs) > 0 && len(chosen) > 0 && len(sharedNames(agent.DatasourceUIDs, chosen)) == 0 {
		return Scope{}, &AgentRefusal{Code: CodeOutsideAgentScope, Message: agent.Name + " uses none of the datasources chosen for this question; choose one it uses, or choose none"}
	}
	return s, nil
}

func sharedNames(all, some []string) []string {
	var shared []string
	for _, name := range all {
		if slices.Contains(some, name) {
			shared = append(shared, name)
		}
	}
	return shared
}

func askedAgentOf(ctx context.Context) *AgentScope {
	if agent, ok := AgentScopeOf(ctx); ok && agent.Asked {
		return &agent
	}
	return nil
}

func (s *Service) WithAskedAgent(ctx context.Context, agent AgentScope) (context.Context, error) {
	ctx = WithAgent(ctx, agent)
	if agent.Model != nil || agent.Effort != nil {
		sent := choiceOf(ctx)
		model, effort := agent.choice(httpapi.OptionalString(sent.Model), httpapi.OptionalString(sent.Effort))
		var err error
		if ctx, err = s.WithRequestedChoice(ctx, model, effort); err != nil {
			return ctx, err
		}
	}
	scope, err := scopeFrom(ctx).forAgent(ctx, agent)
	if err != nil {
		return ctx, err
	}
	return WithScope(ctx, scope), nil
}

func (s Scope) empty() bool {
	return s.From == "" && s.To == "" && s.TimeZone == "" && s.AsOf == nil && len(s.DatasourceUIDs) == 0 && len(s.Services) == 0 && s.Signal == "" && s.Agent == nil
}

type ScopeInput struct {
	From           *string   `json:"from"`
	To             *string   `json:"to"`
	TimeZone       *string   `json:"time_zone"`
	AsOf           *string   `json:"as_of"`
	DatasourceUIDs *[]string `json:"datasource_uids"`
	Services       *[]string `json:"services"`
	Signal         *string   `json:"signal"`
}

type DatasourceReadable func(ctx context.Context, by auth.Principal, uid string) bool

func WithDatasourceCheck(readable DatasourceReadable) Option {
	return func(s *Service) { s.datasourceReadable = readable }
}

type DatasourceTyper func(ctx context.Context, by auth.Principal, uid string) (string, bool)

func WithDatasourceTypes(typer DatasourceTyper) Option {
	return func(s *Service) { s.datasourceType = typer }
}

type SourceTypes func(ctx context.Context, by auth.Principal) map[string]string

func WithSourceTypes(types SourceTypes) Option {
	return func(s *Service) { s.sourceTypes = types }
}

func (s *Service) sourceTypesInScope(ctx context.Context, by auth.Principal) []string {
	if s.sourceTypes == nil {
		return nil
	}
	chosen := unionNames(scopeFrom(ctx).DatasourceUIDs, contextDatasources(contextFrom(ctx)))
	var types []string
	for uid, kind := range s.sourceTypes(ctx, by) {
		inScope := len(chosen) == 0 || slices.Contains(chosen, uid)
		if inScope && len(runresults.LanguagesOfType(kind)) > 0 {
			types = append(types, kind)
		}
	}
	return types
}

type scopeKey struct{}

func WithScope(ctx context.Context, scope Scope) context.Context {
	return context.WithValue(ctx, scopeKey{}, scope)
}

type agentKey struct{}

func AgentScopeOf(ctx context.Context) (AgentScope, bool) {
	agent, ok := ctx.Value(agentKey{}).(AgentScope)
	return agent, ok
}

func WithAgent(ctx context.Context, agent AgentScope) context.Context {
	return context.WithValue(ctx, agentKey{}, agent)
}

func scopeFrom(ctx context.Context) Scope {
	scope, _ := ctx.Value(scopeKey{}).(Scope)
	return scope
}

func scopeColumn(ctx context.Context) []byte {
	return encodeScope(scopeFrom(ctx))
}

func chatScopeColumn(ctx context.Context) []byte {
	scope := scopeFrom(ctx)
	if askedAgentOf(ctx) != nil {
		scope.Agent = nil
	}
	return encodeScope(scope)
}

func encodeScope(scope Scope) []byte {
	if scope.empty() {
		return nil
	}
	raw, err := json.Marshal(scope)
	if err != nil {
		return nil
	}
	return raw
}

func decodeScope(raw []byte) Scope {
	var scope Scope
	if len(raw) == 0 || json.Unmarshal(raw, &scope) != nil {
		return Scope{}
	}
	return scope
}

func RunScopeOf(row Run) Scope {
	scope := decodeScope(row.Input.Scope)
	scope.TimeZone = row.Input.TimeZone.String
	scope.AsOf = optionalTime(row.Input.AsOf)
	return scope
}

func checkNames(field string, raw []string, most int) ([]string, error) {
	if len(raw) > most {
		return nil, refused("%s takes at most %d names", field, most)
	}
	names := make([]string, 0, len(raw))
	for _, name := range raw {
		cleaned, err := usertext.Clean(field, strings.TrimSpace(name), usertext.Line(maxScopeNameRunes))
		if err != nil {
			return nil, &StartError{Message: err.Error(), Cause: err}
		}
		if cleaned == "" {
			return nil, refused("%s must not hold an empty name", field)
		}
		if !slices.Contains(names, cleaned) {
			names = append(names, cleaned)
		}
	}
	return names, nil
}

func (s *Service) checkDatasources(ctx context.Context, by auth.Principal, raw []string) ([]string, error) {
	uids, err := checkNames("datasource_uids", raw, MaxScopeDatasources)
	if err != nil {
		return nil, err
	}
	for _, uid := range uids {
		if s.datasourceReadable != nil && !s.datasourceReadable(ctx, by, uid) {
			return nil, refused("datasource_uids: %q is not a datasource you can read", uid)
		}
	}
	return uids, nil
}

func (s *Service) CheckScope(ctx context.Context, by auth.Principal, in ScopeInput, now time.Time) (Scope, error) {
	var scope Scope
	clock, pinned := now, false
	if in.AsOf != nil {
		at, err := CheckAsOf(*in.AsOf, by, now)
		if errors.Is(err, ErrForbidden) {
			return Scope{}, err
		}
		if err != nil {
			return Scope{}, &StartError{Message: err.Error(), Cause: err}
		}
		scope.AsOf, clock, pinned = &at, at, true
	}
	if _, _, err := investigateWindow(in.From, in.To, clock, pinned); err != nil {
		return Scope{}, refused("%s", err.Error())
	}
	if in.From != nil && in.To != nil {
		scope.From, scope.To = strings.TrimSpace(*in.From), strings.TrimSpace(*in.To)
	}
	if in.TimeZone != nil {
		zone, err := CheckTimeZone(*in.TimeZone)
		if err != nil {
			return Scope{}, &StartError{Message: err.Error(), Cause: err}
		}
		scope.TimeZone = zone
	}
	if in.DatasourceUIDs != nil {
		uids, err := s.checkDatasources(ctx, by, *in.DatasourceUIDs)
		if err != nil {
			return Scope{}, err
		}
		scope.DatasourceUIDs = uids
	}
	if in.Services != nil {
		services, err := checkNames("services", *in.Services, MaxScopeServices)
		if err != nil {
			return Scope{}, err
		}
		scope.Services = services
	}
	if in.Signal != nil {
		signal, err := checkSignal(*in.Signal)
		if err != nil {
			return Scope{}, err
		}
		scope.Signal = signal
	}
	return scope, nil
}

func (s *Service) SetChatScope(ctx context.Context, by auth.Principal, id pgtype.UUID, in ScopeInput) error {
	scope, err := s.CheckScope(ctx, by, in, time.Now())
	if err != nil {
		return err
	}
	ownerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return fmt.Errorf("chat owner id: %w", err)
	}
	columns, err := actor.In(ctx, by, "").Columns()
	if err != nil {
		return fmt.Errorf("chat owner: %w", err)
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		row, err := q.SetChatScope(ctx, dbsqlc.SetChatScopeParams{ID: id, OwnerKind: string(by.Kind), OwnerID: ownerID, Scope: encodeScope(scope)})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return chatRefusal(ctx, q, by, id)
		case err != nil:
			return fmt.Errorf("set chat scope: %w", err)
		}
		target := audit.Target{Kind: "chat", ID: row.ID.String(), DashboardID: nullUUID(row.DashboardID), ObservationID: nullUUID(row.ObservationID)}
		return audit.Record(ctx, q, audit.Event{Action: actionChatScope, Target: target, Chat: uuid.NullUUID{UUID: row.ID.Bytes, Valid: true}, By: columns.AuditBy()})
	})
}

func (s *Service) inheritChat(ctx context.Context, by auth.Principal, req *StartRequest) (context.Context, error) {
	if req.ChatID == nil || req.newChat() {
		return ctx, nil
	}
	chatID, err := db.ParseUUID(*req.ChatID)
	if err != nil {
		return ctx, nil
	}
	ownerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return ctx, fmt.Errorf("chat owner id: %w", err)
	}
	chat, err := s.db.Queries().GetOwnChatScope(ctx, dbsqlc.GetOwnChatScopeParams{ID: chatID, OwnerKind: string(by.Kind), OwnerID: ownerID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ctx, nil
	case err != nil:
		return ctx, fmt.Errorf("read the chat scope: %w", err)
	}
	req.inherit(decodeScope(chat.Scope))
	if !chat.AgentID.Valid {
		return ctx, nil
	}
	return s.askTheChatsAgent(ctx, by, req, AgentPick{Kind: chat.AgentKind.String, ID: chat.AgentID.String()})
}

func (r *StartRequest) inherit(scope Scope) {
	if r.Kind == nil || *r.Kind != KindRevise {
		r.inheritWindow(scope)
	}
	if r.TimeZone == nil && scope.TimeZone != "" {
		r.TimeZone = &scope.TimeZone
	}
	r.DatasourceUIDs = inheritNames(r.DatasourceUIDs, scope.DatasourceUIDs)
	r.Services = inheritNames(r.Services, scope.Services)
	r.Signal = nil
	if scope.Signal != "" {
		r.Signal = &scope.Signal
	}
}

func (r *StartRequest) inheritWindow(scope Scope) {
	if r.From == nil && r.To == nil && scope.From != "" && scope.To != "" {
		r.From, r.To = &scope.From, &scope.To
	}
	if r.AsOf == nil && scope.AsOf != nil {
		at := strconv.FormatInt(scope.AsOf.UnixMilli(), 10)
		r.AsOf = &at
	}
}

func inheritNames(sent *[]string, chat []string) *[]string {
	if sent != nil || len(chat) == 0 {
		return sent
	}
	names := slices.Clone(chat)
	return &names
}

func (s *Service) startScope(ctx context.Context, by auth.Principal, req StartRequest) (context.Context, error) {
	scope := Scope{}
	if zone, ok := ctx.Value(timeZoneKey{}).(string); ok {
		scope.TimeZone = zone
	}
	if at, ok := asOfOf(ctx); ok {
		scope.AsOf = &at
	}
	if req.From != nil && req.To != nil {
		scope.From, scope.To = strings.TrimSpace(*req.From), strings.TrimSpace(*req.To)
	}
	if req.DatasourceUIDs != nil {
		uids, err := s.checkDatasources(ctx, by, *req.DatasourceUIDs)
		if err != nil {
			return ctx, err
		}
		scope.DatasourceUIDs = uids
	}
	if req.Services != nil {
		services, err := checkNames("services", *req.Services, MaxScopeServices)
		if err != nil {
			return ctx, err
		}
		scope.Services = services
	}
	if req.Signal != nil {
		signal, err := checkSignal(*req.Signal)
		if err != nil {
			return ctx, err
		}
		scope.Signal = signal
	}
	if agent, ok := AgentScopeOf(ctx); ok {
		var err error
		if scope, err = scope.forAgent(ctx, agent); err != nil {
			return ctx, err
		}
	}
	return WithScope(ctx, scope), nil
}

type scopeJSON struct {
	From           *string          `json:"from"`
	To             *string          `json:"to"`
	TimeZone       *string          `json:"time_zone"`
	AsOf           *string          `json:"as_of"`
	DatasourceUIDs []string         `json:"datasource_uids"`
	Services       []string         `json:"services"`
	CustomAgent    *customAgentJSON `json:"custom_agent,omitempty"`
	Signal         string           `json:"signal,omitempty"`
}

type customAgentJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func newScopeJSON(scope Scope) *scopeJSON {
	out := &scopeJSON{
		From:           httpapi.OptionalString(scope.From),
		To:             httpapi.OptionalString(scope.To),
		TimeZone:       httpapi.OptionalString(scope.TimeZone),
		AsOf:           httpapi.FormatOptionalTime(scope.AsOf),
		DatasourceUIDs: slices.Clone(scope.DatasourceUIDs),
		Services:       slices.Clone(scope.Services),
		Signal:         scope.Signal,
	}
	if scope.Agent != nil {
		out.CustomAgent = &customAgentJSON{ID: scope.Agent.ID, Name: scope.Agent.Name}
	}
	if out.DatasourceUIDs == nil {
		out.DatasourceUIDs = []string{}
	}
	if out.Services == nil {
		out.Services = []string{}
	}
	return out
}

func chatScopeJSON(raw []byte) *scopeJSON {
	if len(raw) == 0 {
		return nil
	}
	return newScopeJSON(decodeScope(raw))
}
