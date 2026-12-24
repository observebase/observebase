package signals

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

type Handler struct {
	service *Service
	logger  *slog.Logger
}

func NewHandler(s *Service, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{service: s, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	api.GET("/signals/services", auth.RoleViewer, auth.Read, h.services)
	api.GET("/signals/changed", auth.RoleViewer, auth.Read, h.changed)
	api.GET("/signals/suggestions", auth.RoleViewer, auth.Read, h.suggestions)
	api.POST("/signals/recent", auth.RoleViewer, auth.Write, requireSession, h.recordRecent)
	api.GET("/signals/recent", auth.RoleViewer, auth.Read, requireSession, h.recent)
	api.DELETE("/signals/recent", auth.RoleViewer, auth.Write, requireSession, h.clearRecent)
	api.DELETE("/signals/recent/:id", auth.RoleViewer, auth.Write, requireSession, h.deleteRecent)
}

const sessionRequiredMessage = "recent searches belong to signed-in users; service-account keys cannot keep them"

func requireSession(c *gin.Context) {
	if httpapi.Caller(c).Kind != auth.KindUser {
		httpapi.AbortError(c, http.StatusForbidden, "user_session_required", sessionRequiredMessage)
		return
	}
	c.Next()
}

type sourceReadJSON struct {
	Datasource string `json:"datasource"`
	Type       string `json:"type"`
	Signal     string `json:"signal"`
	Field      string `json:"field"`
	Truncated  bool   `json:"truncated"`
}

type unavailableJSON struct {
	Datasource string `json:"datasource"`
	Signal     string `json:"signal,omitempty"`
	Code       string `json:"code"`
	Message    string `json:"message"`
}

type serviceSourceJSON struct {
	Datasource string `json:"datasource"`
	Signal     string `json:"signal"`
}

type serviceJSON struct {
	Name    string              `json:"name"`
	Signals []string            `json:"signals"`
	Sources []serviceSourceJSON `json:"sources"`
}

type servicesJSON struct {
	WindowSeconds int               `json:"window_seconds"`
	Services      []serviceJSON     `json:"services"`
	Truncated     bool              `json:"truncated"`
	Read          []sourceReadJSON  `json:"read"`
	Unavailable   []unavailableJSON `json:"unavailable"`
}

func (h *Handler) services(c *gin.Context) {
	query, ok := readQuery(c, map[string]bool{"window": false, "signal": false, "as_of": false})
	if !ok {
		return
	}
	ctx, ok := h.replay(c, query)
	if !ok {
		return
	}
	release, ok := h.admit(c)
	if !ok {
		return
	}
	defer release()
	out, err := h.service.Services(ctx, ServicesRequest{Window: query.Get("window"), Signal: query.Get("signal")})
	if err != nil {
		h.fail(c, "list services across datasources", err)
		return
	}
	body := servicesJSON{
		WindowSeconds: seconds(out.Window),
		Services:      make([]serviceJSON, len(out.Services)),
		Truncated:     out.Truncated,
		Read:          make([]sourceReadJSON, len(out.Read)),
		Unavailable:   unavailableOut(out.Unavailable),
	}
	for i, s := range out.Services {
		sources := make([]serviceSourceJSON, len(s.Sources))
		for j, src := range s.Sources {
			sources[j] = serviceSourceJSON(src)
		}
		body.Services[i] = serviceJSON{Name: s.Name, Signals: s.Signals, Sources: sources}
	}
	for i, r := range out.Read {
		body.Read[i] = sourceReadJSON(r)
	}
	c.JSON(http.StatusOK, body)
}

func unavailableOut(list []Unavailable) []unavailableJSON {
	out := make([]unavailableJSON, len(list))
	for i, u := range list {
		out[i] = unavailableJSON(u)
	}
	return out
}

const maxScopeNames = 50

func seconds(d time.Duration) int { return int(d / time.Second) }

func (h *Handler) admit(c *gin.Context) (release func(), ok bool) {
	principal, _ := auth.FromContext(c.Request.Context())
	release, ok = h.service.admit(string(principal.Kind) + ":" + principal.ID)
	if !ok {
		c.Header("Retry-After", "1")
		httpapi.AbortError(c, http.StatusTooManyRequests, "too_many_requests", "too many signal reads in flight for this caller; try again shortly")
	}
	return release, ok
}

func (h *Handler) replay(c *gin.Context, query url.Values) (context.Context, bool) {
	raw := query.Get("as_of")
	if raw == "" {
		return c.Request.Context(), true
	}
	at, err := AsOf(raw, httpapi.Caller(c), h.service.deps.Now().UTC())
	switch {
	case errors.Is(err, errAsOfRole):
		c.AbortWithStatusJSON(http.StatusForbidden, forbidden.NeedsRole(string(auth.RoleAdmin)))
		return nil, false
	case err != nil:
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return nil, false
	}
	return datasource.WithNow(c.Request.Context(), at), true
}

func (h *Handler) fail(c *gin.Context, what string, err error) {
	if clientgone.Handle(c, h.logger, what, err) {
		return
	}
	if errors.Is(err, ErrInvalid) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	h.logger.ErrorContext(c.Request.Context(), what+" failed", logattrs.Failure("internal", err)...)
	httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
}

func readQuery(c *gin.Context, allowed map[string]bool) (url.Values, bool) {
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "the query string is malformed")
		return nil, false
	}
	for _, name := range slices.Sorted(maps.Keys(query)) {
		repeats, known := allowed[name]
		switch {
		case !known:
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "unknown query parameter "+strconv.Quote(name))
			return nil, false
		case !repeats && len(query[name]) != 1:
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", name+" must be given once")
			return nil, false
		}
	}
	return query, true
}

type moveJSON struct {
	Service    string      `json:"service"`
	Measure    Measure     `json:"measure"`
	Label      string      `json:"label"`
	Datasource string      `json:"datasource"`
	Previous   float64     `json:"previous"`
	Current    float64     `json:"current"`
	Factor     *float64    `json:"factor"`
	Direction  string      `json:"direction"`
	Change     string      `json:"change"`
	Since      *string     `json:"since,omitempty"`
	Points     []pointJSON `json:"points,omitempty"`
	Query      string      `json:"query,omitempty"`
}

type pointJSON struct {
	At    string  `json:"at"`
	Value float64 `json:"value"`
}

type readJSON struct {
	Datasource string `json:"datasource"`
	Type       string `json:"type"`
	Source     string `json:"source"`
	From       string `json:"from"`
	To         string `json:"to"`
	ReadAt     string `json:"read_at"`
	Services   int    `json:"services"`
	Truncated  bool   `json:"truncated"`
}

type changedJSON struct {
	WindowSeconds  int               `json:"window_seconds"`
	RefreshSeconds int               `json:"refresh_seconds"`
	Moves          []moveJSON        `json:"moves"`
	Read           []readJSON        `json:"read"`
	Unavailable    []unavailableJSON `json:"unavailable"`
}

var scopeParams = map[string]bool{"signal": false, "window": false, "limit": false, "service": true, "datasource": true, "as_of": false}

func (h *Handler) changed(c *gin.Context) {
	query, ok := readQuery(c, scopeParams)
	if !ok {
		return
	}
	ctx, ok := h.replay(c, query)
	if !ok {
		return
	}
	req, err := changedRequest(query, MaxMoves)
	if err != nil {
		h.fail(c, "read changed signals", err)
		return
	}
	release, ok := h.admit(c)
	if !ok {
		return
	}
	defer release()
	out, err := h.service.Changed(ctx, req)
	if err != nil {
		h.fail(c, "read changed signals", err)
		return
	}
	c.JSON(http.StatusOK, changedOut(out))
}

func changedRequest(query url.Values, maxLimit int) (ChangedRequest, error) {
	req := ChangedRequest{Signal: query.Get("signal"), Window: query.Get("window"), Services: query["service"], Datasources: query["datasource"]}
	if text := query.Get("limit"); text != "" {
		limit, err := strconv.Atoi(text)
		if err != nil || limit < 1 {
			return req, invalidf("limit must be between 1 and " + strconv.Itoa(maxLimit))
		}
		req.Limit = limit
	}
	if len(req.Services) > maxScopeNames || len(req.Datasources) > maxScopeNames {
		return req, invalidf("service and datasource may each be given at most " + strconv.Itoa(maxScopeNames) + " times")
	}
	return req, nil
}

func changedOut(out ChangedAnswer) changedJSON {
	body := changedJSON{
		WindowSeconds:  seconds(out.Window),
		RefreshSeconds: seconds(ChangedTTL),
		Moves:          make([]moveJSON, len(out.Moves)),
		Read:           make([]readJSON, len(out.Read)),
		Unavailable:    unavailableOut(out.Unavailable),
	}
	for i, m := range out.Moves {
		body.Moves[i] = moveOut(m)
	}
	for i, r := range out.Read {
		body.Read[i] = readJSON{
			Datasource: r.Datasource, Type: r.Type, Source: r.Source,
			From: httpapi.FormatTime(r.Mid), To: httpapi.FormatTime(r.To), ReadAt: httpapi.FormatTime(r.ReadAt),
			Services: len(r.Services), Truncated: r.Truncated,
		}
	}
	return body
}

func moveOut(m Move) moveJSON {
	out := moveJSON{
		Service: m.Service, Measure: m.Measure, Label: m.Label(), Datasource: m.Datasource,
		Previous: rounded(m.Previous), Current: rounded(m.Current), Direction: m.Direction, Change: m.Change(), Query: m.Query,
	}
	if !m.New {
		factor := rounded(m.Factor)
		out.Factor = &factor
	}
	if m.Since != nil {
		since := httpapi.FormatTime(*m.Since)
		out.Since = &since
	}
	for _, p := range m.Points {
		out.Points = append(out.Points, pointJSON{At: httpapi.FormatTime(p.At), Value: rounded(p.PerMinute)})
	}
	return out
}

func rounded(v float64) float64 { return math.Round(v*1000) / 1000 }

type dashboardJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type suggestionJSON struct {
	Kind      Kind           `json:"kind"`
	Text      string         `json:"text"`
	Basis     Basis          `json:"basis"`
	Service   *string        `json:"service,omitempty"`
	Dashboard *dashboardJSON `json:"dashboard,omitempty"`
	At        *string        `json:"at,omitempty"`
}

type suggestionsJSON struct {
	WindowSeconds int              `json:"window_seconds"`
	Suggestions   []suggestionJSON `json:"suggestions"`
}

var suggestParams = map[string]bool{"window": false, "limit": false, "service": true, "datasource": true, "tz": false, "as_of": false}

func (h *Handler) suggestions(c *gin.Context) {
	query, ok := readQuery(c, suggestParams)
	if !ok {
		return
	}
	ctx, ok := h.replay(c, query)
	if !ok {
		return
	}
	scope, err := changedRequest(query, MaxSuggestions)
	if err != nil {
		h.fail(c, "suggest questions", err)
		return
	}
	release, ok := h.admit(c)
	if !ok {
		return
	}
	defer release()
	req := SuggestRequest{Window: scope.Window, Services: scope.Services, Datasources: scope.Datasources, Limit: scope.Limit, TimeZone: query.Get("tz")}
	out, err := h.service.Suggestions(ctx, httpapi.Caller(c), req)
	if err != nil {
		h.fail(c, "suggest questions", err)
		return
	}
	body := suggestionsJSON{WindowSeconds: seconds(out.Window), Suggestions: make([]suggestionJSON, len(out.Suggestions))}
	for i, s := range out.Suggestions {
		item := suggestionJSON{Kind: s.Kind, Text: s.Text, Basis: s.Basis}
		if s.Service != "" {
			item.Service = &s.Service
		}
		if s.Dashboard != nil {
			item.Dashboard = &dashboardJSON{ID: s.Dashboard.ID, Title: s.Dashboard.Title}
		}
		if s.At != nil {
			at := httpapi.FormatTime(*s.At)
			item.At = &at
		}
		body.Suggestions[i] = item
	}
	c.JSON(http.StatusOK, body)
}

const maxRecentBodyBytes = 32 << 10

type recentBody struct {
	Signal         string     `json:"signal"`
	DatasourceUID  string     `json:"datasource_uid"`
	Language       string     `json:"language"`
	Query          string     `json:"query"`
	From           *time.Time `json:"from"`
	To             *time.Time `json:"to"`
	ConversationID string     `json:"conversation_id"`
}

func (h *Handler) recordRecent(c *gin.Context) {
	var body recentBody
	if !httpapi.DecodeBody(c, &body, maxRecentBodyBytes) {
		return
	}
	search := RecentSearch{Signal: body.Signal, DatasourceUID: body.DatasourceUID, Language: body.Language, Query: body.Query, From: body.From, To: body.To, ConversationID: body.ConversationID}
	if err := search.validate(); err != nil {
		h.fail(c, "record a recent search", err)
		return
	}
	err := h.service.RecordSearch(c.Request.Context(), httpapi.Caller(c), search)
	if errors.Is(err, ErrNoSource) {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "no datasource of that signal with that uid")
		return
	}
	if err != nil {
		h.fail(c, "record a recent search", err)
		return
	}
	c.Status(http.StatusNoContent)
}

type recentJSON struct {
	ID             string  `json:"id"`
	Signal         string  `json:"signal"`
	DatasourceUID  string  `json:"datasource_uid"`
	Language       string  `json:"language"`
	Query          string  `json:"query"`
	Question       *string `json:"question,omitempty"`
	From           *string `json:"from,omitempty"`
	To             *string `json:"to,omitempty"`
	ConversationID *string `json:"conversation_id,omitempty"`
	At             string  `json:"at"`
}

func (h *Handler) recent(c *gin.Context) {
	query, ok := readQuery(c, map[string]bool{"signal": false, "limit": false})
	if !ok {
		return
	}
	limit := DefaultRecentLimit
	if text := query.Get("limit"); text != "" {
		n, err := strconv.Atoi(text)
		if err != nil {
			h.fail(c, "list recent searches", invalidf("limit must be between 1 and "+strconv.Itoa(MaxRecentLimit)))
			return
		}
		limit = n
	}
	found, err := h.service.RecentSearches(c.Request.Context(), httpapi.Caller(c), query.Get("signal"), limit)
	if err != nil {
		h.fail(c, "list recent searches", err)
		return
	}
	items := make([]recentJSON, len(found))
	for i, r := range found {
		items[i] = recentJSON{ID: r.ID, Signal: r.Signal, DatasourceUID: r.DatasourceUID, Language: r.Language, Query: r.Query, At: httpapi.FormatTime(r.At)}
		if r.Question != "" {
			items[i].Question = &r.Question
		}
		if r.From != nil {
			from := httpapi.FormatTime(*r.From)
			items[i].From = &from
		}
		if r.To != nil {
			to := httpapi.FormatTime(*r.To)
			items[i].To = &to
		}
		if r.ConversationID != "" {
			items[i].ConversationID = &r.ConversationID
		}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *Handler) deleteRecent(c *gin.Context) {
	err := h.service.DeleteRecentSearch(c.Request.Context(), httpapi.Caller(c), c.Param("id"))
	if errors.Is(err, ErrNoRecent) {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "no recent search with that id")
		return
	}
	if err != nil {
		h.fail(c, "delete a recent search", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) clearRecent(c *gin.Context) {
	if err := h.service.ClearRecentSearches(c.Request.Context(), httpapi.Caller(c)); err != nil {
		h.fail(c, "clear recent searches", err)
		return
	}
	c.Status(http.StatusNoContent)
}
