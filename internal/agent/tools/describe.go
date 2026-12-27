package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
)

const (
	nameDescribe = "describe"

	descDescribe = "Read the card of one object by its kind and id: a dashboard, panel, observation, block, proposal, answer, saved_search, knowledge, datasource, service, custom_agent, alert, chat, thread or run. " +
		"A card has the object's title, a short text, links to related objects you can describe next, and its state with the actions you may take on it. " +
		"A panel needs its dashboard_id and a block its observation_id; a service may name its datasource_uid, and then must be a service that datasource lists. The title and text fit in budget bytes."

	schemaDescribe = `{"type":"object","properties":{` +
		`"kind":{"type":"string","enum":["dashboard","panel","observation","block","proposal","answer","saved_search","knowledge","datasource","service","custom_agent","alert","chat","thread","run"],"description":"What the id names."},` +
		`"id":{"type":"string","minLength":1,"maxLength":200,"description":"The object's id; a datasource's uid; a service's name."},` +
		`"dashboard_id":{"type":"string","format":"uuid","description":"The panel's dashboard. Only for a panel."},` +
		`"observation_id":{"type":"string","format":"uuid","description":"The block's observation. Only for a block."},` +
		`"datasource_uid":{"type":"string","minLength":1,"maxLength":200,"description":"The datasource a service is seen through. Only for a service."},` +
		`"budget":{"type":"integer","minimum":200,"maximum":16000,"description":"Most bytes of title, text and links. Default 2000."}},` +
		`"required":["kind","id"],"additionalProperties":false}`
)

var errObjectsNotConfigured = errors.New("objects are not configured")

func init() { registerEntries((*Registry).describeEntries) }

func (r *Registry) describeEntries() []entry {
	return []entry{
		{Tool{Name: nameDescribe, Description: descDescribe, InputSchema: json.RawMessage(schemaDescribe), ReadOnly: true, MinRole: auth.RoleViewer}, r.describe},
	}
}

type describeInput struct {
	Kind          string `json:"kind"`
	ID            string `json:"id"`
	DashboardID   string `json:"dashboard_id"`
	ObservationID string `json:"observation_id"`
	DatasourceUID string `json:"datasource_uid"`
	Budget        *int   `json:"budget"`
}

func (r *Registry) describe(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Objects == nil {
		return Result{}, errObjectsNotConfigured
	}
	var in describeInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	req, err := r.deps.Objects.Check(in.Kind, in.ID, map[string]string{"dashboard_id": in.DashboardID, "observation_id": in.ObservationID, "datasource_uid": in.DatasourceUID}, in.Budget)
	var bad *objects.InvalidError
	if errors.As(err, &bad) {
		return invalid("%s", bad.Message), nil
	}
	if uid := scopedDatasource(req.Ref); uid != "" {
		if res, refused := datasourceScopeRefusal(ctx, uid); refused {
			return res, nil
		}
	}
	titles, res, ok, err := r.restrictedTitles(ctx, false)
	if err != nil || !ok {
		return res, err
	}
	rule := titles.cards()
	principal, _ := auth.FromContext(ctx)
	card, err := r.deps.Objects.Card(objects.WithTitles(ctx, rule), principal, req.Ref, req.Budget)
	if err == nil && !rule.Shows(card) {
		return success("Described "+req.Ref.Kind+" "+card.Ref.ID+", left out", objects.JSONOf(card, nil)), nil
	}
	var state lifecycle.View
	if err == nil {
		state, err = r.deps.Objects.State(ctx, principal, req.Ref)
	}
	if errors.Is(err, objects.ErrNotFound) {
		return toolError(codeNotFound, strings.ReplaceAll(req.Ref.Kind, "_", " ")+" not found"), nil
	}
	if err != nil {
		return Result{}, err
	}
	if card.AdminsOnly {
		datasource.NoteRead(ctx, datasource.AudienceAdmins)
	}
	return success("Described "+req.Ref.Kind+" "+card.Ref.ID, objects.JSONOf(card, &state)), nil
}

func scopedDatasource(ref objects.Ref) string {
	switch ref.Kind {
	case "datasource":
		return ref.ID
	case "service":
		return ref.Parent
	}
	return ""
}
