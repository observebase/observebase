package scim

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"github.com/observebase/observebase/pkg/extension"
)

type account struct {
	record
	User
	active bool
}

func (h *Handler) subject(u User) string {
	if h.settings.byExternal {
		return u.ExternalID
	}
	return u.UserName
}

func (h *Handler) provisioned(u User) extension.ProvisionedUser {
	return extension.ProvisionedUser{Issuer: h.issuer, Subject: h.subject(u), Email: u.email(), Name: u.display()}
}

func (h *Handler) accounts(ctx context.Context, records []record) ([]account, error) {
	ids := make([]uuid.UUID, len(records))
	for i, r := range records {
		ids[i] = r.ID
	}
	found, err := h.core.Accounts(ctx, h.issuer, ids)
	if err != nil {
		return nil, err
	}
	active := map[uuid.UUID]bool{}
	for _, a := range found {
		active[a.ID] = a.Active
	}
	out := []account{}
	for _, r := range records {
		if on, known := active[r.ID]; known {
			out = append(out, account{record: r, User: r.User, active: on})
		}
	}
	return out, nil
}

func (h *Handler) signedIn(ctx context.Context, id uuid.UUID) ([]account, error) {
	found, err := h.core.Accounts(ctx, h.issuer, []uuid.UUID{id})
	if err != nil || len(found) == 0 || !found[0].Active {
		return []account{}, err
	}
	a := found[0]
	user := User{UserName: a.Subject, DisplayName: a.Name, Emails: []Email{{Value: a.Email, Type: "work", Primary: true}}}
	if h.settings.byExternal {
		user.UserName, user.ExternalID = a.Email, a.Subject
	}
	return []account{{record: record{ID: id}, User: user, active: true}}, nil
}

func (h *Handler) known(ctx context.Context, records []record, err error) ([]account, error) {
	if err != nil {
		return nil, err
	}
	return h.accounts(ctx, records)
}

func (h *Handler) load(ctx context.Context, id uuid.UUID) (account, error) {
	records, err := h.store.byID(ctx, id)
	found, err := h.known(ctx, records, err)
	if err == nil && len(found) == 0 {
		found, err = h.signedIn(ctx, id)
	}
	if err != nil {
		return account{}, err
	}
	if len(found) == 0 {
		return account{}, errNotFound
	}
	return found[0], nil
}

func (h *Handler) matching(ctx context.Context, filter string) ([]account, error) {
	attribute, value, ok := equals(filter)
	if !ok {
		return nil, errInvalidFilter
	}
	var records []record
	var err error
	switch attribute {
	case "username":
		records, err = h.store.byName(ctx, value)
	case "externalid":
		records, err = h.store.byExternalID(ctx, value)
	case "id":
		id, err := uuid.Parse(value)
		if err != nil {
			return []account{}, nil
		}
		found, err := h.load(ctx, id)
		if errors.Is(err, errNotFound) {
			return []account{}, nil
		}
		return []account{found}, err
	default:
		return nil, errInvalidFilter
	}
	found, err := h.known(ctx, records, err)
	if err != nil || len(found) > 0 || (attribute == "externalid") != h.settings.byExternal {
		return found, err
	}
	id, err := h.core.Find(ctx, h.issuer, value)
	if errors.Is(err, extension.ErrNoUser) {
		return found, nil
	}
	if err != nil {
		return nil, err
	}
	return h.signedIn(ctx, id)
}

func (h *Handler) list(r *http.Request) (int, any, error) {
	start, count := number(r, "startIndex", 1), number(r, "count", defaultPage)
	start, count = max(start, 1), min(max(count, 0), maxPage)
	var found []account
	var total int
	var err error
	if filter := r.URL.Query().Get("filter"); filter != "" {
		found, err = h.matching(r.Context(), filter)
		total = len(found)
		found = found[min(start-1, total):min(start-1+count, total)]
	} else {
		var records []record
		records, total, err = h.store.page(r.Context(), count, start-1)
		found, err = h.known(r.Context(), records, err)
	}
	if err != nil {
		return 0, nil, err
	}
	resources := make([]any, len(found))
	for i, a := range found {
		resources[i] = h.userJSON(a)
	}
	return http.StatusOK, listOf(total, start, resources), nil
}

func number(r *http.Request, name string, otherwise int) int {
	n, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 32)
	if err != nil {
		return otherwise
	}
	return int(n)
}

func (h *Handler) get(r *http.Request) (int, any, error) {
	id, err := idOf(r)
	if err != nil {
		return 0, nil, err
	}
	found, err := h.load(r.Context(), id)
	return http.StatusOK, h.userJSON(found), err
}

func (h *Handler) create(r *http.Request) (int, any, error) {
	ctx := r.Context()
	var asked change
	if err := decode(r, &asked); err != nil {
		return 0, nil, err
	}
	if !asked.valid() || h.subject(asked.User) == "" {
		return 0, nil, errInvalidValue
	}
	if err := h.nameFree(ctx, asked.UserName, uuid.Nil); err != nil {
		return 0, nil, err
	}
	id, err := h.core.Create(ctx, actor, h.provisioned(asked.User))
	if errors.Is(err, extension.ErrUserExists) {
		id, err = h.adopt(ctx, asked.User)
	}
	if err != nil {
		return 0, nil, err
	}
	if err := h.setActive(ctx, id, asked.Active == nil || bool(*asked.Active)); err != nil {
		return 0, nil, err
	}
	if err := h.store.save(ctx, id, asked.User); err != nil {
		return 0, nil, err
	}
	saved, err := h.load(ctx, id)
	return http.StatusCreated, h.userJSON(saved), err
}

func (h *Handler) adopt(ctx context.Context, u User) (uuid.UUID, error) {
	id, err := h.core.Find(ctx, h.issuer, h.subject(u))
	if err != nil {
		return uuid.Nil, err
	}
	if held, err := h.store.byID(ctx, id); err != nil {
		return uuid.Nil, err
	} else if len(held) > 0 {
		return uuid.Nil, errNameTaken
	}
	return id, h.core.Update(ctx, actor, id, h.provisioned(u))
}

func (h *Handler) nameFree(ctx context.Context, name string, but uuid.UUID) error {
	held, err := h.store.byName(ctx, name)
	if err == nil && slices.ContainsFunc(held, func(r record) bool { return r.ID != but }) {
		return errNameTaken
	}
	return err
}

func (h *Handler) keep(ctx context.Context, id uuid.UUID, u User) error {
	if err := h.nameFree(ctx, u.UserName, id); err != nil {
		return err
	}
	if err := h.core.Update(ctx, actor, id, h.provisioned(u)); err != nil {
		return err
	}
	return h.store.save(ctx, id, u)
}

func (h *Handler) setActive(ctx context.Context, id uuid.UUID, active bool) error {
	if active {
		return h.core.Reactivate(ctx, actor, id)
	}
	return h.core.Deactivate(ctx, actor, id)
}

func (h *Handler) replace(r *http.Request) (int, any, error) {
	return h.update(r, func(c *change) error {
		*c = change{}
		return decode(r, c)
	})
}

func (h *Handler) patch(r *http.Request) (int, any, error) {
	return h.update(r, func(c *change) error {
		var asked struct {
			Operations []operation `json:"Operations"`
		}
		if err := decode(r, &asked); err != nil {
			return err
		}
		if len(asked.Operations) == 0 || len(asked.Operations) > maxOperations {
			return errInvalidSyntax
		}
		for _, op := range asked.Operations {
			if err := c.apply(op); err != nil {
				return err
			}
		}
		return nil
	})
}

func (h *Handler) update(r *http.Request, edit func(*change) error) (int, any, error) {
	ctx := r.Context()
	id, err := idOf(r)
	if err != nil {
		return 0, nil, err
	}
	before, err := h.load(ctx, id)
	if err != nil {
		return 0, nil, err
	}
	asked := change{User: before.User}
	if err := edit(&asked); err != nil {
		return 0, nil, err
	}
	leaves := asked.Active != nil && !bool(*asked.Active)
	if leaves && before.active {
		if err := h.setActive(ctx, id, false); err != nil {
			return 0, nil, err
		}
	}
	if !asked.valid() || h.subject(asked.User) == "" {
		return 0, nil, errInvalidValue
	}
	if err := h.keep(ctx, id, asked.User); err != nil {
		return 0, nil, err
	}
	if asked.Active != nil && !leaves && !before.active {
		if err := h.setActive(ctx, id, true); err != nil {
			return 0, nil, err
		}
	}
	after, err := h.load(ctx, id)
	return http.StatusOK, h.userJSON(after), err
}

func (h *Handler) remove(r *http.Request) (int, any, error) {
	id, err := idOf(r)
	if err != nil {
		return 0, nil, err
	}
	if _, err := h.load(r.Context(), id); err != nil {
		return 0, nil, err
	}
	if err := h.setActive(r.Context(), id, false); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, h.store.forget(r.Context(), id)
}
