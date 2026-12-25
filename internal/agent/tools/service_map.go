package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/services"
)

const (
	nameGetServiceMap = "get_service_map"
	nameSaveService   = "save_service"

	descGetServiceMap = "Read the saved service map: which service calls which, and when each call was last seen in traces or service graph metrics. With service, read that one service: its owner, its links such as a runbook or a repository, what it calls and what calls it. Read it before you query, to find who owns a service and which services to check next. The map is updated about once an hour, so a new call can be missing and an old one can have stopped: check last_seen_at."
	descSaveService   = "Set the owner or the links of a service, by its name in telemetry, and add the service when it is not in the directory yet. owner_email makes a user the owner and owner_user_group a user group; give one of them. links replaces every link, and an empty list removes them. What you leave out does not change. It cannot rename or delete a service."

	schemaGetServiceMap = `{"type":"object","properties":{` +
		`"service":{"type":"string","minLength":1,"maxLength":200,"description":"One service by name, as list_services gives it. Omit it for the whole map."}},"additionalProperties":false}`
	schemaSaveService = `{"type":"object","properties":{` +
		`"service":{"type":"string","minLength":1,"maxLength":200,"description":"The service's name, as list_services gives it."},` +
		`"owner_email":{"type":"string","minLength":1,"maxLength":320,"description":"The email address of the user who owns it."},` +
		`"owner_user_group":{"type":"string","minLength":1,"maxLength":100,"description":"The name of the user group that owns it."},` +
		`"links":{"type":"array","maxItems":20,"items":{"type":"object","properties":{"title":{"type":"string","minLength":1,"maxLength":80},"url":{"type":"string","maxLength":2000,"description":"An http or https address."}},"required":["title","url"],"additionalProperties":false},"description":"Every link the service should have."}},` +
		`"required":["service"],"additionalProperties":false}`
)

type ServiceDirectory = services.Directory

var errServicesNotConfigured = fmt.Errorf("the service directory is not configured: %w", ErrInvariant)

func init() { registerEntries((*Registry).serviceMapEntries) }

func (r *Registry) serviceMapEntries() []entry {
	return []entry{
		{Tool{Name: nameGetServiceMap, Description: descGetServiceMap, InputSchema: json.RawMessage(schemaGetServiceMap), ReadOnly: true, MinRole: auth.RoleViewer}, r.getServiceMap},
		{Tool{Name: nameSaveService, Description: descSaveService, InputSchema: json.RawMessage(schemaSaveService), MinRole: auth.RoleEditor}, r.saveService},
	}
}

type serviceCallOut struct {
	Caller     string `json:"caller"`
	Callee     string `json:"callee"`
	LastSeenAt string `json:"last_seen_at"`
}

type serviceMapOut struct {
	Calls     []serviceCallOut `json:"calls"`
	Truncated bool             `json:"truncated"`
}

type neighbourOut struct {
	Service    string `json:"service"`
	Owner      string `json:"owner,omitempty"`
	LastSeenAt string `json:"last_seen_at"`
}

type directoryServiceOut struct {
	ID         string          `json:"id"`
	Service    string          `json:"service"`
	Owner      *services.Owner `json:"owner"`
	Links      []services.Link `json:"links"`
	LastSeenAt string          `json:"last_seen_at,omitempty"`
	Calls      []neighbourOut  `json:"calls"`
	CalledBy   []neighbourOut  `json:"called_by"`
	Truncated  bool            `json:"truncated"`
}

func (r *Registry) getServiceMap(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Services == nil {
		return Result{}, errServicesNotConfigured
	}
	var in struct {
		Service string `json:"service"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	if name := strings.TrimSpace(in.Service); name != "" {
		return r.readService(ctx, name, "Read service ")
	}
	whole, err := r.deps.Services.Map(ctx)
	if err != nil {
		return Result{}, err
	}
	names := make(map[string]string, len(whole.Services))
	for _, s := range whole.Services {
		names[s.ID] = s.Name
	}
	calls := make([]serviceCallOut, len(whole.Dependencies))
	for i, d := range whole.Dependencies {
		calls[i] = serviceCallOut{Caller: names[d.CallerID], Callee: names[d.CalleeID], LastSeenAt: seconds(d.LastSeenAt)}
	}
	kept, cut := fit(calls, listBudget-jsonSize(serviceMapOut{}))
	return success("Read the service map: "+plural(len(kept), "call", "calls"), serviceMapOut{Calls: kept, Truncated: cut || whole.Truncated}), nil
}

func seconds(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func (r *Registry) readService(ctx context.Context, name, step string) (Result, error) {
	found, around, err := r.deps.Services.Named(ctx, name)
	if err != nil {
		return serviceFailure(ctx, err)
	}
	calls, calledBy := around.Around(found.ID)
	out := directoryServiceOut{ID: found.ID, Service: found.Name, Owner: found.Owner, Links: found.Links, Calls: []neighbourOut{}, CalledBy: []neighbourOut{}}
	if seen := found.LastSeenAt(); seen != nil {
		out.LastSeenAt = seconds(*seen)
	}
	left := listBudget - jsonSize(out)
	var cutCalls, cutCallers bool
	out.Calls, cutCalls = fit(neighboursOf(calls), left/2)
	out.CalledBy, cutCallers = fit(neighboursOf(calledBy), left/2)
	out.Truncated = cutCalls || cutCallers || around.Truncated
	return success(step+found.Name, out), nil
}

func neighboursOf(found []services.Neighbour) []neighbourOut {
	out := make([]neighbourOut, len(found))
	for i, n := range found {
		out[i] = neighbourOut{Service: n.Service.Name, LastSeenAt: seconds(n.LastSeenAt)}
		if n.Service.Owner != nil {
			out[i].Owner = n.Service.Owner.Name
		}
	}
	return out
}

func (r *Registry) saveService(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Services == nil {
		return Result{}, errServicesNotConfigured
	}
	var in struct {
		Service        string           `json:"service"`
		OwnerEmail     string           `json:"owner_email"`
		OwnerUserGroup string           `json:"owner_user_group"`
		Links          *[]services.Link `json:"links"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	principal, _ := auth.FromContext(ctx)
	change := services.Change{Links: in.Links}
	var err error
	switch {
	case in.OwnerEmail != "" && in.OwnerUserGroup != "":
		return invalid("give owner_email or owner_user_group, not both"), nil
	case in.OwnerEmail != "":
		change.Owner, err = r.deps.Services.OwnerNamed(ctx, principal, services.OwnerUser, in.OwnerEmail)
	case in.OwnerUserGroup != "":
		change.Owner, err = r.deps.Services.OwnerNamed(ctx, principal, services.OwnerUserGroup, in.OwnerUserGroup)
	}
	if err != nil {
		return serviceFailure(ctx, err)
	}
	change.SetOwner = change.Owner != nil
	created, err := r.deps.Services.Save(ctx, principal, in.Service, change)
	if err != nil {
		return serviceFailure(ctx, err)
	}
	res, err := r.readService(ctx, strings.TrimSpace(in.Service), "Saved service ")
	if created.Valid && err == nil {
		res.Created = []string{created.String()}
	}
	return res, err
}

func serviceFailure(ctx context.Context, err error) (Result, error) {
	if res, ok := restrictedRefusal(ctx, err); ok {
		return res, nil
	}
	var bad *services.InvalidError
	switch {
	case errors.As(err, &bad):
		return invalid("%s", bad.Message), nil
	case errors.Is(err, services.ErrEmptyChange):
		return invalid("give owner_email, owner_user_group or links to change"), nil
	case errors.Is(err, services.ErrNotFound):
		return toolError(codeNotFound, "no such service in the directory; list_services lists what telemetry holds now"), nil
	case errors.Is(err, services.ErrExists):
		return toolError("service_exists", services.ErrExists.Error()), nil
	case errors.Is(err, services.ErrFull):
		return toolError("too_many_services", services.ErrFull.Error()), nil
	case errors.Is(err, services.ErrRoleTooLow):
		return forbiddenBy(err, roleDeniedText(err)), nil
	}
	return Result{}, err
}
