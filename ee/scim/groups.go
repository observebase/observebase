package scim

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/observebase/observebase/pkg/extension"
)

type group struct {
	groupRecord
	name    string
	members []uuid.UUID
}

type memberJSON struct {
	Value string `json:"value"`
	Ref   string `json:"$ref"`
	Type  string `json:"type"`
}

type groupJSON struct {
	Schemas     []string     `json:"schemas"`
	ID          string       `json:"id"`
	ExternalID  string       `json:"externalId,omitempty"`
	DisplayName string       `json:"displayName"`
	Members     []memberJSON `json:"members,omitempty"`
	Meta        metaJSON     `json:"meta"`
}

func (h *Handler) groupJSON(r *http.Request, g group) groupJSON {
	id := g.ID.String()
	out := groupJSON{
		Schemas: []string{groupSchema}, ID: id, ExternalID: g.ExternalID, DisplayName: g.name,
		Meta: metaJSON{ResourceType: "Group", Location: h.base + "/Groups/" + id, Created: &g.CreatedAt, LastModified: &g.UpdatedAt},
	}
	if strings.EqualFold(r.URL.Query().Get("excludedAttributes"), "members") {
		return out
	}
	for _, m := range g.members {
		out.Members = append(out.Members, memberJSON{Value: m.String(), Ref: h.base + "/Users/" + m.String(), Type: "User"})
	}
	return out
}

func (h *Handler) ownUsers(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	found, err := h.core.Accounts(ctx, h.issuer, ids)
	own := make(map[uuid.UUID]bool, len(found))
	for _, a := range found {
		own[a.ID] = true
	}
	return own, err
}

func (h *Handler) ownGroups(ctx context.Context, wanted func(groupRecord) bool) ([]group, error) {
	records, err := h.store.groups(ctx)
	if err != nil {
		return nil, err
	}
	records = slices.DeleteFunc(records, func(r groupRecord) bool { return !wanted(r) })
	ids := make([]uuid.UUID, len(records))
	for i, r := range records {
		ids[i] = r.ID
	}
	listed, err := h.groups.List(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID, users := map[uuid.UUID]extension.UserGroup{}, []uuid.UUID{}
	for _, g := range listed {
		byID[g.ID] = g
		users = append(users, g.Members...)
	}
	own, err := h.ownUsers(ctx, users)
	if err != nil {
		return nil, err
	}
	out := []group{}
	for _, r := range records {
		if g, known := byID[r.ID]; known {
			members := slices.DeleteFunc(g.Members, func(id uuid.UUID) bool { return !own[id] })
			out = append(out, group{groupRecord: r, name: g.Name, members: members})
		}
	}
	return out, nil
}

func (h *Handler) loadGroup(ctx context.Context, id uuid.UUID) (group, error) {
	found, err := h.ownGroups(ctx, func(r groupRecord) bool { return r.ID == id })
	if err != nil {
		return group{}, err
	}
	if len(found) == 0 {
		return group{}, errNotFound
	}
	return found[0], nil
}

func (h *Handler) listGroups(r *http.Request) (int, any, error) {
	found, err := h.ownGroups(r.Context(), func(groupRecord) bool { return true })
	if err != nil {
		return 0, nil, err
	}
	if filter := r.URL.Query().Get("filter"); filter != "" {
		attribute, value, ok := equals(filter)
		matches := map[string]func(group) bool{
			"displayname": func(g group) bool { return strings.EqualFold(g.name, value) },
			"externalid":  func(g group) bool { return g.ExternalID == value },
			"id":          func(g group) bool { return g.ID.String() == strings.ToLower(value) },
		}[attribute]
		if !ok || matches == nil {
			return 0, nil, errInvalidFilter
		}
		found = slices.DeleteFunc(found, func(g group) bool { return !matches(g) })
	}
	start, count := window(r)
	resources := []any{}
	for _, g := range found[min(start-1, len(found)):min(start-1+count, len(found))] {
		resources = append(resources, h.groupJSON(r, g))
	}
	return http.StatusOK, listOf(len(found), start, resources), nil
}

func (h *Handler) getGroup(r *http.Request) (int, any, error) {
	id, err := idOf(r)
	if err != nil {
		return 0, nil, err
	}
	return h.answerGroup(r, http.StatusOK, id)
}

func (h *Handler) answerGroup(r *http.Request, status int, id uuid.UUID) (int, any, error) {
	g, err := h.loadGroup(r.Context(), id)
	if err != nil {
		return 0, nil, err
	}
	return status, h.groupJSON(r, g), nil
}

func (h *Handler) askedMembers(ctx context.Context, asked groupChange) ([]uuid.UUID, error) {
	ids, err := asked.memberIDs()
	if err != nil {
		return nil, err
	}
	own, err := h.ownUsers(ctx, ids)
	if err == nil && len(own) != len(ids) {
		err = errUnknownMember
	}
	return ids, err
}

func (h *Handler) createGroup(r *http.Request) (int, any, error) {
	ctx := r.Context()
	var asked groupChange
	if err := decode(r, &asked); err != nil {
		return 0, nil, err
	}
	if !asked.valid() {
		return 0, nil, errInvalidValue
	}
	members, err := h.askedMembers(ctx, asked)
	if err != nil {
		return 0, nil, err
	}
	id, err := h.groups.Create(ctx, actor, strings.TrimSpace(asked.DisplayName))
	if err != nil {
		return 0, nil, err
	}
	err = h.store.saveGroup(ctx, id, asked.ExternalID)
	if err == nil {
		err = h.groups.SetMembers(ctx, actor, id, members, nil)
	}
	if err != nil {
		if undo := h.groups.Delete(context.WithoutCancel(ctx), actor, id); undo != nil {
			h.logger.ErrorContext(ctx, "a user group that SCIM could not finish is left", slog.String("error_code", "scim_group_left"), slog.String("team_id", id.String()))
		}
		return 0, nil, err
	}
	return h.answerGroup(r, http.StatusCreated, id)
}

func (h *Handler) replaceGroup(r *http.Request) (int, any, error) {
	return h.updateGroup(r, func(g *groupChange) error {
		*g = groupChange{}
		return decode(r, g)
	})
}

func (h *Handler) patchGroup(r *http.Request) (int, any, error) {
	return h.updateGroup(r, func(g *groupChange) error { return applyOperations(r, g) })
}

func (h *Handler) updateGroup(r *http.Request, edit func(*groupChange) error) (int, any, error) {
	ctx := r.Context()
	id, err := idOf(r)
	if err != nil {
		return 0, nil, err
	}
	before, err := h.loadGroup(ctx, id)
	if err != nil {
		return 0, nil, err
	}
	asked := groupChange{DisplayName: before.name, ExternalID: before.ExternalID}
	for _, m := range before.members {
		asked.Members = append(asked.Members, member{Value: m.String()})
	}
	if err := edit(&asked); err != nil {
		return 0, nil, err
	}
	if !asked.valid() {
		return 0, nil, errInvalidValue
	}
	members, err := h.askedMembers(ctx, asked)
	if err != nil {
		return 0, nil, err
	}
	if err := h.keepGroup(ctx, before, asked, members); err != nil {
		return 0, nil, err
	}
	return h.answerGroup(r, http.StatusOK, id)
}

func (h *Handler) keepGroup(ctx context.Context, before group, asked groupChange, members []uuid.UUID) error {
	if name := strings.TrimSpace(asked.DisplayName); name != before.name {
		if err := h.groups.Rename(ctx, actor, before.ID, name); err != nil {
			return err
		}
	}
	if err := h.groups.SetMembers(ctx, actor, before.ID, without(members, before.members), without(before.members, members)); err != nil {
		return err
	}
	return h.store.saveGroup(ctx, before.ID, asked.ExternalID)
}

func without(ids, other []uuid.UUID) []uuid.UUID {
	return slices.DeleteFunc(slices.Clone(ids), func(id uuid.UUID) bool { return slices.Contains(other, id) })
}

func (h *Handler) removeGroup(r *http.Request) (int, any, error) {
	id, err := idOf(r)
	if err != nil {
		return 0, nil, err
	}
	if _, err := h.loadGroup(r.Context(), id); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, h.groups.Delete(r.Context(), actor, id)
}
