package answers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/pkg/spec"
)

type AnswerAuthorJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AnswerAskOnJSON struct {
	DashboardID string `json:"dashboard_id"`
	Title       string `json:"title"`
}

type RootCauseJSON struct {
	Component string `json:"component"`
	Kind      string `json:"kind"`
	Summary   string `json:"summary"`
}

type ComponentJSON struct {
	Kind      string  `json:"kind"`
	Name      string  `json:"name"`
	Namespace *string `json:"namespace"`
}

type TriggerJSON struct {
	Kind  string  `json:"kind"`
	Key   string  `json:"key"`
	Value *string `json:"value"`
}

type CauseEvidenceJSON struct {
	Panels   []string `json:"panels"`
	Facts    []string `json:"facts"`
	TraceIDs []string `json:"trace_ids"`
	Queries  []string `json:"queries"`
}

type CauseJSON struct {
	Component  ComponentJSON     `json:"component"`
	Kind       string            `json:"kind"`
	Mechanism  string            `json:"mechanism"`
	Trigger    *TriggerJSON      `json:"trigger"`
	Onset      *string           `json:"onset"`
	Affected   []ComponentJSON   `json:"affected"`
	Relation   string            `json:"relation"`
	KnockOnOf  *int              `json:"knock_on_of"`
	Evidence   CauseEvidenceJSON `json:"evidence"`
	Estimate   *string           `json:"estimate"`
	Confidence *float64          `json:"confidence"`
	Band       *string           `json:"band"`
	Stated     bool              `json:"stated"`
	Reads      *int              `json:"reads"`
}

func componentJSON(c Component) ComponentJSON {
	return ComponentJSON{Kind: c.Kind, Name: c.Name, Namespace: httpapi.OptionalString(c.Namespace)}
}

func CausesJSON(causes []Cause) []CauseJSON {
	out := make([]CauseJSON, len(causes))
	for i, c := range causes {
		j := CauseJSON{
			Component: componentJSON(c.Component), Kind: c.Kind, Mechanism: c.Mechanism,
			Onset: httpapi.FormatOptionalTime(c.Onset), Affected: []ComponentJSON{}, Relation: c.Relation(), KnockOnOf: c.KnockOnOf,
			Evidence: CauseEvidenceJSON{
				Panels:   append([]string{}, c.Evidence.Panels...),
				Facts:    append([]string{}, c.Evidence.Facts...),
				TraceIDs: append([]string{}, c.Evidence.TraceIDs...),
				Queries:  append([]string{}, c.Evidence.Queries...),
			},
			Estimate: httpapi.OptionalString(c.Estimate), Confidence: c.Score, Band: httpapi.OptionalString(c.Band), Stated: c.Stated, Reads: c.Reads,
		}
		if t := c.Trigger; t != nil {
			j.Trigger = &TriggerJSON{Kind: t.Kind, Key: t.Key, Value: httpapi.OptionalString(t.Value)}
		}
		for _, a := range c.Affected {
			j.Affected = append(j.Affected, componentJSON(a))
		}
		out[i] = j
	}
	return out
}

type StructuredJSON struct {
	RootCause  *RootCauseJSON   `json:"root_cause"`
	Causes     []CauseJSON      `json:"causes"`
	Onset      *string          `json:"onset"`
	Impact     *string          `json:"impact"`
	Confidence *string          `json:"confidence"`
	RuledOut   []string         `json:"ruled_out"`
	NextSteps  []string         `json:"next_steps"`
	NoIncident bool             `json:"no_incident"`
	Strength   *int             `json:"strength"`
	Hypotheses []HypothesisJSON `json:"hypotheses"`
}

type HypothesisJSON struct {
	Text     string   `json:"text"`
	Status   string   `json:"status"`
	Evidence []string `json:"evidence"`
	Detail   *string  `json:"detail"`
}

func HypothesesJSON(hypotheses []Hypothesis) []HypothesisJSON {
	out := make([]HypothesisJSON, len(hypotheses))
	for i, h := range hypotheses {
		out[i] = HypothesisJSON{Text: h.Text, Status: h.Status, Evidence: append([]string{}, h.Evidence...), Detail: httpapi.OptionalString(h.Detail)}
	}
	return out
}

func StructuredJSONOf(s Structured) StructuredJSON {
	out := StructuredJSON{
		Onset:      httpapi.FormatOptionalTime(s.Onset),
		Impact:     httpapi.OptionalString(s.Impact),
		Confidence: httpapi.OptionalString(s.Confidence),
		RuledOut:   append([]string{}, s.RuledOut...),
		NextSteps:  append([]string{}, s.NextSteps...),
		NoIncident: s.NoIncident,
		Causes:     CausesJSON(s.Causes),
		Strength:   s.Strength(),
		Hypotheses: HypothesesJSON(s.Hypotheses),
	}
	if s.RootCause != nil {
		out.RootCause = &RootCauseJSON{Component: s.RootCause.Component, Kind: s.RootCause.Kind, Summary: s.RootCause.Summary}
	}
	return out
}

type FigureJSON struct {
	Text     string  `json:"text"`
	Value    float64 `json:"value"`
	Unit     *string `json:"unit"`
	Quantity *string `json:"quantity"`
}

type ClaimJSON struct {
	Text     string       `json:"text"`
	Figures  []FigureJSON `json:"figures"`
	Evidence []string     `json:"evidence"`
	Inferred bool         `json:"inferred"`
}

func ClaimsJSON(claims []Claim) []ClaimJSON {
	out := make([]ClaimJSON, len(claims))
	for i, c := range claims {
		j := ClaimJSON{Text: c.Text, Figures: make([]FigureJSON, len(c.Figures)), Evidence: append([]string{}, c.Evidence...), Inferred: c.Inferred()}
		for k, f := range c.Figures {
			j.Figures[k] = FigureJSON{Text: f.Text, Value: f.Value, Unit: httpapi.OptionalString(f.Unit), Quantity: httpapi.OptionalString(f.Quantity)}
		}
		out[i] = j
	}
	return out
}

type EvidenceWindowJSON struct {
	PanelID string `json:"panel_id"`
	From    string `json:"from"`
	To      string `json:"to"`
	Own     bool   `json:"own"`
}

func EvidenceWindowsJSON(f Answer) []EvidenceWindowJSON {
	out := make([]EvidenceWindowJSON, len(f.Evidence))
	for i, panel := range f.Evidence {
		_, own := f.Windows[panel.ID]
		w := f.WindowOf(panel.ID)
		out[i] = EvidenceWindowJSON{PanelID: panel.ID, From: httpapi.FormatTime(w.From), To: httpapi.FormatTime(w.To), Own: own}
	}
	return out
}

type NotCheckedJSON struct {
	Name           string  `json:"name"`
	Datasource     *string `json:"datasource"`
	DatasourceName *string `json:"datasource_name"`
	Reason         string  `json:"reason"`
	Note           *string `json:"note"`
}

type CheckedDatasourceJSON struct {
	UID  string  `json:"uid"`
	Name *string `json:"name"`
}

type CoverageJSON struct {
	Checked            []string                `json:"checked"`
	CheckedDatasources []CheckedDatasourceJSON `json:"checked_datasources"`
	NotChecked         []NotCheckedJSON        `json:"not_checked"`
	ReadsRefused       int                     `json:"reads_refused"`
}

func CoverageJSONOf(c Coverage) CoverageJSON {
	out := CoverageJSON{Checked: append([]string{}, c.Checked...), CheckedDatasources: []CheckedDatasourceJSON{}, NotChecked: []NotCheckedJSON{}, ReadsRefused: c.ReadsRefused}
	for _, uid := range c.Checked {
		out.CheckedDatasources = append(out.CheckedDatasources, CheckedDatasourceJSON{UID: uid, Name: httpapi.OptionalString(c.Names[uid])})
	}
	for _, n := range c.NotChecked {
		var name *string
		if n.Datasource != "" {
			name = httpapi.OptionalString(c.Names[n.Datasource])
		}
		out.NotChecked = append(out.NotChecked, NotCheckedJSON{Name: n.Name, Datasource: httpapi.OptionalString(n.Datasource), DatasourceName: name, Reason: n.Reason, Note: httpapi.OptionalString(n.Note)})
	}
	return out
}

type AnswerJSON struct {
	ID             string               `json:"id"`
	ObservationID  *string              `json:"observation_id"`
	AgentRequestID *string              `json:"agent_request_id"`
	DashboardID    *string              `json:"dashboard_id"`
	FolderID       *string              `json:"folder_id"`
	AskOn          *AnswerAskOnJSON     `json:"ask_on"`
	Existing       []ExistingJSON       `json:"existing"`
	Threads        []string             `json:"threads"`
	Title          string               `json:"title"`
	Markdown       string               `json:"markdown"`
	Evidence       []spec.Panel         `json:"evidence"`
	EvidenceWindow []EvidenceWindowJSON `json:"evidence_windows"`
	Claims         []ClaimJSON          `json:"claims"`
	CoverageJSON

	SuggestedChange *string `json:"suggested_change"`
	ObserveWorthy   bool    `json:"observe_worthy"`
	Restricted      bool    `json:"restricted"`

	StructuredJSON
	Unverified []Unverified `json:"unverified"`

	From      string           `json:"from"`
	To        string           `json:"to"`
	AsOf      *string          `json:"as_of"`
	CreatedBy AnswerAuthorJSON `json:"created_by"`
	Actor     actor.JSON       `json:"actor"`
	CreatedAt string           `json:"created_at"`
	URL       *string          `json:"url"`
}

type answerFolderJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	General  bool   `json:"general"`
	Personal bool   `json:"personal"`
}

type answerEnvelopeJSON struct {
	Finding     AnswerJSON          `json:"finding"`
	Folder      *answerFolderJSON   `json:"folder"`
	Permissions folders.Permissions `json:"permissions"`
}

func envelopeOf(f AnswerJSON, folder *folders.Folder, abilities folders.Abilities) answerEnvelopeJSON {
	body := answerEnvelopeJSON{Finding: f, Permissions: folders.PermissionsJSON(abilities)}
	if folder != nil {
		body.Folder = &answerFolderJSON{ID: folder.ID.String(), Title: folder.Title, General: folder.General, Personal: folder.Personal}
	}
	return body
}

func JSONOf(f Answer, url string) AnswerJSON {
	evidence := f.Evidence
	if evidence == nil {
		evidence = []spec.Panel{}
	}
	var askOn *AnswerAskOnJSON
	if f.AskOnID != "" {
		askOn = &AnswerAskOnJSON{DashboardID: f.AskOnID, Title: f.AskOnTitle}
	}
	return AnswerJSON{
		ID:             f.ID,
		ObservationID:  httpapi.OptionalString(f.ObservationID),
		AgentRequestID: httpapi.OptionalString(f.AgentRequestID),
		DashboardID:    httpapi.OptionalString(f.DashboardID),
		FolderID:       httpapi.OptionalString(f.FolderID),
		AskOn:          askOn,
		Existing:       ExistingJSONOf(f.Existing),
		Threads:        append([]string{}, f.Threads...),
		Title:          f.Title,
		Markdown:       f.Markdown,
		Evidence:       evidence,
		EvidenceWindow: EvidenceWindowsJSON(f),
		Claims:         ClaimsJSON(f.Claims),
		CoverageJSON:   CoverageJSONOf(f.Coverage),

		SuggestedChange: httpapi.OptionalString(f.SuggestedChange),
		ObserveWorthy:   f.ObserveWorthy,
		Restricted:      f.Restricted,
		StructuredJSON:  StructuredJSONOf(f.Structured),
		Unverified:      append([]Unverified{}, f.Unverified...),
		From:            httpapi.FormatTime(f.From),
		To:              httpapi.FormatTime(f.To),
		AsOf:            httpapi.FormatOptionalTime(f.AsOf),
		CreatedBy:       AnswerAuthorJSON{Kind: f.CreatedBy.Kind, ID: f.CreatedBy.ID, Name: f.CreatedBy.Name},
		Actor:           f.Actor.JSON(),
		CreatedAt:       httpapi.FormatTime(f.CreatedAt),
		URL:             httpapi.OptionalString(url),
	}
}

type Handler struct {
	service   *Service
	answerURL func(ctx context.Context, f Answer) string
	logger    *slog.Logger
}

func NewHandler(service *Service, answerURL func(ctx context.Context, f Answer) string, logger *slog.Logger) *Handler {
	return &Handler{service: service, answerURL: answerURL, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	api.GET("/runs/:id/answer", auth.RoleViewer, auth.Read, h.get)
	api.POST("/runs/:id/answer/dashboard", auth.RoleViewer, auth.Write, h.saveDashboard)
}

func (h *Handler) render(ctx context.Context, f Answer) AnswerJSON {
	return JSONOf(f, h.answerURL(ctx, f))
}

func (h *Handler) get(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	f, err := h.service.Read(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.fail(c, "get finding", err)
		return
	}
	if f.Saved() {
		c.Header("Link", "</api/v1/observations/"+f.ObservationID+">; rel=\"successor-version\"")
	}
	c.JSON(http.StatusOK, envelopeOf(h.render(c.Request.Context(), f), f.Folder, f.Abilities))
}

func (h *Handler) saveDashboard(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	dash, ver, err := h.service.SaveAsDashboard(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.fail(c, "save finding as dashboard", err)
		return
	}
	c.Header("Location", "/api/v1/dashboards/"+dash.ID)
	c.JSON(http.StatusCreated, dashboards.NewDashboardVersionJSON(dash, ver))
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	var invalid *dashboards.InvalidSpecError
	switch {
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrNotFound.Error())
	case errors.Is(err, ErrFolderNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrFolderNotFound.Error())
	case errors.Is(err, ErrPlacement):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", ErrPlacement.Error())
	case errors.Is(err, ErrRequesterOnly):
		httpapi.AbortError(c, http.StatusForbidden, forbidden.Code, forbidden.AccessMessage)
	case errors.Is(err, ErrNoEvidence):
		httpapi.AbortError(c, http.StatusConflict, "finding_has_no_evidence", err.Error())
	case errors.Is(err, annotations.ErrForbidden), errors.Is(err, folders.ErrForbidden):
		c.AbortWithStatusJSON(http.StatusForbidden, forbidden.BodyOf(err))
	case errors.Is(err, folders.ErrNoAccess):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "dashboard not found")
	case errors.As(err, &invalid):
		httpapi.AbortInvalidSpec(c, "spec is invalid", invalid.Issues)
	case folders.AbortRestricted(c, err):
	default:
		principal := httpapi.Caller(c)
		attrs := []any{slog.String("principal_kind", string(principal.Kind)), slog.String("principal_id", principal.ID)}
		if id, parseErr := db.ParseUUID(c.Param("id")); parseErr == nil {
			attrs = append(attrs, slog.String("finding_id", id.String()))
		}
		h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, attrs...)...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}
