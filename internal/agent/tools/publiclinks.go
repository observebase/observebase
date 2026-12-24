package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/public"
)

const (
	nameCreatePublicLink = "create_public_link"
	nameListPublicLinks  = "list_public_links"

	descCreatePublicLink = "Create a public link: an address that opens a dashboard, or one published RCA revision of an observation, read only for anyone who has it, with no sign-in. Make one only when your user asks for it. Give exactly one of dashboard_id and observation_id with revision from list_rcas. Needs Manage on the folder, which must be neither My Dashboards nor a folder only Admins can read. A dashboard link always shows the latest version with no query text; frozen variables (the default) always use selections, free ones let the viewer choose among each variable's options. An RCA link shows the frozen revision and takes only expires_at. Returns the link and its url once: the address is never shown again, so hand it to your user. A user revokes a link in the web app, over the HTTP API or with observebase."
	descListPublicLinks  = "List the public links of a dashboard, or of one published RCA revision with observation_id and revision, newest first, without their addresses. Needs Manage on the folder. Each link has its prefix, expiry, creator, last view and state (active or expired); a dashboard link also has its label, variables mode, selections, and usable with unusable_reason when it no longer opens."

	propPublicLinkDashboard   = `"dashboard_id":{"type":"string","format":"uuid","description":"The dashboard, from list_dashboards. Give exactly one of dashboard_id and observation_id."}`
	propPublicLinkObservation = `"observation_id":{"type":"string","format":"uuid","description":"The observation whose published RCA revision the link shows, from list_observations; send revision with it."},` +
		`"revision":{"type":"integer","minimum":1,"description":"The RCA revision, from list_rcas. Only with observation_id."}`

	schemaCreatePublicLink = `{"type":"object","properties":{` + propPublicLinkDashboard + `,` + propPublicLinkObservation + `,` +
		`"label":{"type":"string","maxLength":80,"description":"Dashboard links only: what the link is for, shown in the list of links."},` +
		`"variables":{"type":"string","enum":["frozen","free"],"description":"Dashboard links only. frozen (default) always uses selections; free lets the viewer choose among each variable's options, starting from selections, which must then be options too."},` +
		`"selections":{"type":"object","additionalProperties":{"type":"array","items":{"type":"string"}},"description":"Dashboard links only: values by variable name; a variable left out uses its default."},` +
		`"expires_at":{"type":"string","format":"date-time","description":"RFC 3339 time when the link stops working. Default never."}},"additionalProperties":false}`
	schemaListPublicLinks = `{"type":"object","properties":{` + propPublicLinkDashboard + `,` + propPublicLinkObservation + `},"additionalProperties":false}`

	codeUnknownVariable     = "unknown_variable"
	codeSelectionNotAllowed = "selection_not_allowed"
	codeUserScoped          = "user_scoped"
	codeInvalidExpiry       = "invalid_expiry"
	codeTooManyLinks        = "too_many_links"
	codeOptionsUnavailable  = "variable_options_unavailable"
)

var errPublicLinksNotConfigured = errors.New("public links are not configured")

func init() { registerEntries((*Registry).publicLinkEntries) }

func (r *Registry) publicLinkEntries() []entry {
	return []entry{
		{Tool{Name: nameCreatePublicLink, Description: descCreatePublicLink, InputSchema: json.RawMessage(schemaCreatePublicLink), MinRole: auth.RoleViewer}, r.createPublicLink},
		{Tool{Name: nameListPublicLinks, Description: descListPublicLinks, InputSchema: json.RawMessage(schemaListPublicLinks), ReadOnly: true, MinRole: auth.RoleViewer}, r.listPublicLinks},
	}
}

type publicLinkTarget struct {
	DashboardID   string `json:"dashboard_id"`
	ObservationID string `json:"observation_id"`
	Revision      *int   `json:"revision"`
}

type linkTarget struct {
	dashboard   pgtype.UUID
	observation pgtype.UUID
	revision    int
}

func (t linkTarget) rca() bool { return t.observation.Valid }

func (in publicLinkTarget) parse() (linkTarget, Result, bool) {
	switch {
	case (in.DashboardID == "") == (in.ObservationID == ""):
		return linkTarget{}, invalid("give exactly one of dashboard_id and observation_id"), false
	case in.DashboardID != "" && in.Revision != nil:
		return linkTarget{}, invalid("revision goes only with observation_id; a dashboard link always shows the latest version"), false
	case in.DashboardID != "":
		id, res, ok := parseDashboardID(in.DashboardID)
		return linkTarget{dashboard: id}, res, ok
	case in.Revision == nil || *in.Revision < 1:
		return linkTarget{}, invalid("revision is required with observation_id: a published RCA revision from %s", nameListRCAs), false
	}
	id, res, ok := parseObservationID(in.ObservationID)
	return linkTarget{observation: id, revision: *in.Revision}, res, ok
}

type createdPublicLinkOut struct {
	Link any    `json:"link"`
	URL  string `json:"url"`
	Note string `json:"note"`
}

type publicLinksOut struct {
	PublicLinks any  `json:"public_links"`
	Truncated   bool `json:"truncated,omitempty"`
}

const shownOnce = "the url is shown only now; the server keeps only a hash of its token"

func (r *Registry) createPublicLink(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.PublicLinks == nil {
		return Result{}, errPublicLinksNotConfigured
	}
	var in struct {
		publicLinkTarget
		Label      string              `json:"label"`
		Variables  string              `json:"variables"`
		Selections map[string][]string `json:"selections"`
		ExpiresAt  string              `json:"expires_at"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	target, res, ok := in.parse()
	if !ok {
		return res, nil
	}
	expires, res, ok := linkExpiry(in.ExpiresAt)
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	if target.rca() {
		if in.Label != "" || in.Variables != "" || in.Selections != nil {
			return invalid("an RCA link shows a frozen revision and takes only expires_at; label, variables and selections are for dashboard links"), nil
		}
		created, err := r.deps.PublicLinks.CreateRCALink(ctx, principal, target.observation, target.revision, public.CreateRCAInput{ExpiresAt: expires})
		if err != nil {
			return publicLinkFailure(err)
		}
		step := fmt.Sprintf("Created a public link to revision %d of observation %s", target.revision, target.observation.String())
		return success(step, createdPublicLinkOut{Link: created.Link.JSON(), URL: created.URL, Note: shownOnce}), nil
	}
	mode := public.Mode(in.Variables)
	if mode == "" {
		mode = public.ModeFrozen
	}
	created, err := r.deps.PublicLinks.Create(ctx, principal, target.dashboard, public.CreateInput{Label: in.Label, Mode: mode, Selections: in.Selections, ExpiresAt: expires})
	if err != nil {
		return publicLinkFailure(err)
	}
	return success("Created a public link to dashboard "+target.dashboard.String(), createdPublicLinkOut{Link: created.Link.JSON(), URL: created.URL, Note: shownOnce}), nil
}

func linkExpiry(raw string) (*time.Time, Result, bool) {
	if raw == "" {
		return nil, Result{}, true
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, invalid("expires_at must be an RFC 3339 time such as 2026-12-01T00:00:00Z"), false
	}
	return &at, Result{}, true
}

func (r *Registry) listPublicLinks(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.PublicLinks == nil {
		return Result{}, errPublicLinksNotConfigured
	}
	var in publicLinkTarget
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	target, res, ok := in.parse()
	if !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	if target.rca() {
		found, err := r.deps.PublicLinks.ListRCALinks(ctx, principal, target.observation, target.revision)
		if err != nil {
			return publicLinkFailure(err)
		}
		shown := make([]public.RCALinkJSON, len(found))
		for i, link := range found {
			shown[i] = link.JSON()
		}
		return listedLinks(shown), nil
	}
	found, err := r.deps.PublicLinks.List(ctx, principal, target.dashboard)
	if err != nil {
		return publicLinkFailure(err)
	}
	shown := make([]public.LinkJSON, len(found))
	for i, link := range found {
		shown[i] = link.JSON()
	}
	return listedLinks(shown), nil
}

func listedLinks[T any](links []T) Result {
	kept, truncated := fit(links, listBudget)
	return success("Listed "+plural(len(kept), "public link", "public links"), publicLinksOut{PublicLinks: kept, Truncated: truncated})
}

func publicLinkFailure(err error) (Result, error) {
	switch {
	case errors.Is(err, folders.ErrNotFound), errors.Is(err, folders.ErrNoAccess), errors.Is(err, dashboards.ErrNotFound):
		return toolError(codeNotFound, "dashboard not found, or you cannot see it"), nil
	case errors.Is(err, observations.ErrNotFound):
		return toolError(codeNotFound, "observation not found, or you cannot see it"), nil
	case errors.Is(err, observations.ErrRevisionNotFound):
		return toolError(codeNotFound, "the observation has no such RCA revision; "+nameListRCAs+" lists them"), nil
	case errors.Is(err, folders.ErrForbidden):
		return forbiddenBy(err, forbidden.BodyOf(err).Message()), nil
	case errors.Is(err, public.ErrPersonalFolder), errors.Is(err, public.ErrRCAPersonalFolder):
		return toolError(codePersonalFolder, err.Error()+"; move it to a shared folder first"), nil
	case errors.Is(err, public.ErrAdminsOnly), errors.Is(err, public.ErrRCAAdminsOnly):
		return toolError(folders.CodeAdminsOnlyFolder, err.Error()), nil
	case errors.Is(err, public.ErrUserScoped), errors.Is(err, public.ErrRCAUserScoped):
		return toolError(codeUserScoped, err.Error()), nil
	case errors.Is(err, public.ErrInvalidMode), errors.Is(err, public.ErrInvalidLabel):
		return invalid("%s", err.Error()), nil
	case errors.Is(err, public.ErrInvalidExpiry):
		return toolError(codeInvalidExpiry, err.Error()), nil
	case errors.Is(err, public.ErrUnknownVariable):
		return toolError(codeUnknownVariable, err.Error()), nil
	case errors.Is(err, public.ErrSelectionNotAllowed):
		return toolError(codeSelectionNotAllowed, err.Error()+"; send one of the variable's options, or make the link frozen"), nil
	case errors.Is(err, public.ErrOptionsUnavailable):
		return toolError(codeOptionsUnavailable, "the options of a variable could not be read from its datasource, so the selections cannot be checked; try again, or create a frozen link"), nil
	case errors.Is(err, public.ErrTooManyLinks), errors.Is(err, public.ErrTooManyRCALinks):
		return toolError(codeTooManyLinks, err.Error()), nil
	}
	return Result{}, err
}
