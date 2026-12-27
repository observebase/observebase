package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/runresults"
)

const MaxContextRefs = 20

const (
	ContextDashboard   = "dashboard"
	ContextPanel       = "panel"
	ContextObservation = "observation"
	ContextSavedSearch = "saved_search"
	ContextDatasource  = "datasource"
	ContextService     = "service"
	ContextTimeRange   = "time_range"
	ContextUser        = "user"
	ContextAgent       = "agent"
	ContextQuery       = "query"
	ContextRun         = "run"

	MaxContextQueryLength = 1000
)

var contextLanguages = []string{"logql", "lucene", "kql", "sql", "traceql", "tags", "promql"}

type ContextRef struct {
	Kind     string `json:"kind"`
	ID       string `json:"id,omitempty"`
	ParentID string `json:"parent_id,omitempty"`
	Name     string `json:"name,omitempty"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Language string `json:"language,omitempty"`
	Query    string `json:"query,omitempty"`
}

type contextKey struct{}

type subjectKey struct{}

type ContextSubject struct {
	Kind string
	ID   pgtype.UUID
}

type Mentionables interface {
	User(ctx context.Context, by auth.Principal, user pgtype.UUID, on ContextSubject) (name string, ok bool, err error)
	Agent(ctx context.Context, by auth.Principal, id string) (name string, ok bool, err error)
}

func WithMentionables(m Mentionables) Option {
	return func(s *Service) { s.mentionables = m }
}

func WithContextSubject(ctx context.Context, kind string, id pgtype.UUID) context.Context {
	return context.WithValue(ctx, subjectKey{}, ContextSubject{Kind: kind, ID: id})
}

func contextSubject(ctx context.Context) (ContextSubject, bool) {
	on, ok := ctx.Value(subjectKey{}).(ContextSubject)
	return on, ok && on.ID.Valid
}

func WithContext(ctx context.Context, refs []ContextRef) context.Context {
	return context.WithValue(ctx, contextKey{}, refs)
}

func contextFrom(ctx context.Context) []ContextRef {
	refs, _ := ctx.Value(contextKey{}).([]ContextRef)
	return refs
}

func contextColumn(ctx context.Context) []byte {
	return encodeContext(contextFrom(ctx))
}

func encodeContext(refs []ContextRef) []byte {
	if len(refs) == 0 {
		return nil
	}
	raw, err := json.Marshal(refs)
	if err != nil {
		return nil
	}
	return raw
}

func decodeContext(raw []byte) []ContextRef {
	var refs []ContextRef
	if len(raw) == 0 || json.Unmarshal(raw, &refs) != nil {
		return nil
	}
	return refs
}

func ContextBody(raw []byte) json.RawMessage {
	body, err := json.Marshal(newContextJSON(decodeContext(raw)))
	if err != nil {
		return json.RawMessage("[]")
	}
	return body
}

type droppedKey struct{}

func ContextDroppedOf(ctx context.Context) int {
	n, _ := ctx.Value(droppedKey{}).(int)
	return n
}

func (s *Service) WithRequestedContext(ctx context.Context, by auth.Principal, refs []ContextRef) (context.Context, error) {
	checked, dropped, err := s.CheckContext(ctx, by, refs)
	if err != nil {
		return ctx, err
	}
	if dropped > 0 {
		ctx = context.WithValue(ctx, droppedKey{}, dropped)
	}
	if len(checked) == 0 {
		return ctx, nil
	}
	return WithContext(ctx, checked), nil
}

func (s *Service) CheckContext(ctx context.Context, by auth.Principal, refs []ContextRef) ([]ContextRef, int, error) {
	return s.checkContext(ctx, by, refs, false)
}

func (s *Service) checkContext(ctx context.Context, by auth.Principal, refs []ContextRef, lenient bool) ([]ContextRef, int, error) {
	if len(refs) > MaxContextRefs {
		return nil, 0, refused("context takes at most %d references", MaxContextRefs)
	}
	checked := make([]ContextRef, 0, len(refs))
	dropped := 0
	for _, ref := range refs {
		named, err := s.checkRef(ctx, by, ref)
		var malformed *StartError
		if errors.Is(err, errLeftOut) || (lenient && errors.As(err, &malformed)) {
			dropped++
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		if !slices.Contains(checked, named) {
			checked = append(checked, named)
		}
	}
	if n := countKind(checked, ContextTimeRange); n > 1 {
		return nil, 0, refused("context takes one time_range")
	}
	if n := countKind(checked, ContextQuery); n > 1 {
		return nil, 0, refused("context takes one query")
	}
	return checked, dropped, nil
}

func countKind(refs []ContextRef, kind string) int {
	n := 0
	for _, ref := range refs {
		if ref.Kind == kind {
			n++
		}
	}
	return n
}

var (
	errLeftOut   = errors.New("a context reference the requester cannot read or that no longer exists is left out")
	errNoObjects = errors.New("context references need the object registry; call ObjectsWith")
)

func (s *Service) ObjectsWith(r *objects.Registry) {
	s.objects = r
}

func (s *Service) checkRef(ctx context.Context, by auth.Principal, ref ContextRef) (ContextRef, error) {
	switch ref.Kind {
	case ContextTimeRange:
		return checkTimeRangeRef(ctx, ref)
	case ContextUser:
		return s.checkUserRef(ctx, by, ref)
	case ContextAgent:
		return s.checkAgentRef(ctx, by, ref)
	case ContextService:
		return s.checkServiceRef(ctx, by, ref)
	case ContextQuery:
		return s.checkQueryRef(ctx, by, ref)
	}
	object, err := objectRefOf(ref)
	if err != nil {
		return ContextRef{}, err
	}
	if s.objects == nil {
		return ContextRef{}, errNoObjects
	}
	card, err := s.objects.Card(ctx, by, object, objects.MaxBudget)
	switch {
	case errors.Is(err, objects.ErrNotFound):
		return ContextRef{}, errLeftOut
	case err != nil:
		return ContextRef{}, fmt.Errorf("read the %s of a context reference: %w", strings.ReplaceAll(ref.Kind, "_", " "), err)
	}
	return ContextRef{Kind: ref.Kind, ID: card.Ref.ID, ParentID: card.Ref.Parent, Name: contextName(card)}, nil
}

func objectRefOf(ref ContextRef) (objects.Ref, error) {
	switch ref.Kind {
	case ContextDashboard, ContextObservation, ContextSavedSearch, ContextRun:
		id, err := contextUUID(ref, ref.ID)
		return objects.Ref{Kind: ref.Kind, ID: id.String()}, err
	case ContextPanel:
		if ref.ID == "" || len(ref.ID) > 64 || ref.ParentID == "" {
			return objects.Ref{}, refused("context: a panel needs its id and its dashboard as parent_id")
		}
		dashboard, err := contextUUID(ref, ref.ParentID)
		return objects.Ref{Kind: ref.Kind, ID: ref.ID, Parent: dashboard.String()}, err
	case ContextDatasource:
		uid, err := contextDatasource(ref.ID)
		return objects.Ref{Kind: ref.Kind, ID: uid}, err
	}
	return objects.Ref{}, refused("context: kind must be dashboard, panel, observation, saved_search, datasource, service, time_range, user, agent, query or run")
}

func contextDatasource(raw string) (string, error) {
	uids, err := checkNames("datasource_uids", []string{raw}, MaxScopeDatasources)
	if err != nil {
		return "", errLeftOut
	}
	return uids[0], nil
}

func contextName(card objects.Card) string {
	if card.Ref.Kind == ContextDatasource {
		return card.Ref.ID
	}
	return card.Title
}

func contextUUID(ref ContextRef, id string) (pgtype.UUID, error) {
	parsed, err := db.ParseUUID(id)
	if err != nil {
		return pgtype.UUID{}, refused("context: %s id must be a UUID", strings.ReplaceAll(ref.Kind, "_", " "))
	}
	return parsed, nil
}

func (s *Service) checkServiceRef(ctx context.Context, by auth.Principal, ref ContextRef) (ContextRef, error) {
	names, err := checkNames("context service", []string{ref.ID}, 1)
	if err != nil {
		return ContextRef{}, err
	}
	out := ContextRef{Kind: ref.Kind, ID: names[0], Name: names[0]}
	if ref.ParentID != "" {
		parent, err := s.checkDatasources(ctx, by, []string{ref.ParentID})
		if err != nil {
			return ContextRef{}, errLeftOut
		}
		out.ParentID = parent[0]
	}
	return out, nil
}

func (s *Service) checkUserRef(ctx context.Context, by auth.Principal, ref ContextRef) (ContextRef, error) {
	id, err := contextUUID(ref, ref.ID)
	if err != nil {
		return ContextRef{}, err
	}
	on, ok := contextSubject(ctx)
	if !ok || s.mentionables == nil {
		return ContextRef{}, errLeftOut
	}
	name, ok, err := s.mentionables.User(ctx, by, id, on)
	if err != nil {
		return ContextRef{}, fmt.Errorf("read the user of a context reference: %w", err)
	}
	if !ok {
		return ContextRef{}, errLeftOut
	}
	return ContextRef{Kind: ref.Kind, ID: id.String(), Name: name}, nil
}

func (s *Service) checkAgentRef(ctx context.Context, by auth.Principal, ref ContextRef) (ContextRef, error) {
	if ref.ID == "" || len(ref.ID) > 64 {
		return ContextRef{}, refused("context: an agent needs its id")
	}
	if s.mentionables == nil {
		return ContextRef{}, errLeftOut
	}
	name, ok, err := s.mentionables.Agent(ctx, by, ref.ID)
	if err != nil {
		return ContextRef{}, fmt.Errorf("read the agent of a context reference: %w", err)
	}
	if !ok {
		return ContextRef{}, errLeftOut
	}
	return ContextRef{Kind: ref.Kind, ID: ref.ID, Name: name}, nil
}

func (s *Service) checkQueryRef(ctx context.Context, by auth.Principal, ref ContextRef) (ContextRef, error) {
	query := strings.TrimSpace(ref.Query)
	switch {
	case query == "":
		return ContextRef{}, refused("context: a query needs its text")
	case utf8.RuneCountInString(query) > MaxContextQueryLength:
		return ContextRef{}, refused("context: a query takes at most %d characters", MaxContextQueryLength)
	case ref.ParentID == "":
		return ContextRef{}, refused("context: a query needs its datasource as parent_id")
	case ref.Language != "" && !slices.Contains(contextLanguages, ref.Language):
		return ContextRef{}, refused("context: a query language must be %s", strings.Join(contextLanguages, ", "))
	}
	out := ContextRef{Kind: ref.Kind, Query: query, Language: ref.Language}
	if ref.From != "" || ref.To != "" {
		window, err := checkTimeRangeRef(ctx, ref)
		if err != nil {
			return ContextRef{}, err
		}
		out.From, out.To = window.From, window.To
	}
	parent, err := s.checkDatasources(ctx, by, []string{ref.ParentID})
	if err != nil {
		return ContextRef{}, errLeftOut
	}
	out.ParentID, out.Name = parent[0], parent[0]
	if err := s.checkQueryLanguage(ctx, by, out); err != nil {
		return ContextRef{}, err
	}
	return out, nil
}

func (s *Service) checkQueryLanguage(ctx context.Context, by auth.Principal, ref ContextRef) error {
	if ref.Language == "" || s.datasourceType == nil {
		return nil
	}
	kind, ok := s.datasourceType(ctx, by, ref.ParentID)
	if !ok {
		return nil
	}
	allowed := runresults.LanguagesOfType(kind)
	if slices.Contains(allowed, ref.Language) {
		return nil
	}
	return refused("context: a query language %q does not fit %s, a %s datasource; it reads %s", ref.Language, ref.ParentID, kind, strings.Join(allowed, " or "))
}

func checkTimeRangeRef(ctx context.Context, ref ContextRef) (ContextRef, error) {
	from, to := strings.TrimSpace(ref.From), strings.TrimSpace(ref.To)
	_, pinned := asOfOf(ctx)
	if _, _, err := investigateWindow(&from, &to, clockOf(ctx), pinned); err != nil {
		return ContextRef{}, refused("context time_range: %s", err.Error())
	}
	return ContextRef{Kind: ref.Kind, From: from, To: to}, nil
}

func contextDatasources(refs []ContextRef) []string {
	var uids []string
	for _, ref := range refs {
		if ref.Kind == ContextDatasource {
			uids = append(uids, ref.ID)
		}
	}
	return uids
}

func contextServices(refs []ContextRef) []string {
	var names []string
	for _, ref := range refs {
		if ref.Kind == ContextService {
			names = append(names, ref.ID)
		}
	}
	return names
}

func windowOrContext(ctx context.Context, from, to *string) (*string, *string) {
	if from != nil || to != nil {
		return from, to
	}
	for _, ref := range contextFrom(ctx) {
		if ref.Kind == ContextTimeRange {
			return &ref.From, &ref.To
		}
	}
	return from, to
}

func unionNames(scoped, named []string) []string {
	out := slices.Clone(scoped)
	for _, name := range named {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

type contextJSON struct {
	Kind     string  `json:"kind"`
	ID       *string `json:"id"`
	ParentID *string `json:"parent_id"`
	Name     string  `json:"name"`
	From     *string `json:"from"`
	To       *string `json:"to"`
	Language *string `json:"language,omitempty"`
	Query    *string `json:"query,omitempty"`
}

func newContextJSON(refs []ContextRef) []contextJSON {
	out := make([]contextJSON, 0, len(refs))
	for _, ref := range refs {
		out = append(out, contextJSON{
			Kind: ref.Kind, ID: httpapi.OptionalString(ref.ID), ParentID: httpapi.OptionalString(ref.ParentID),
			Name: ref.Name, From: httpapi.OptionalString(ref.From), To: httpapi.OptionalString(ref.To),
			Language: httpapi.OptionalString(ref.Language), Query: httpapi.OptionalString(ref.Query),
		})
	}
	return out
}
