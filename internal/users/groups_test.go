package users

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
)

var directory = auth.Principal{Kind: auth.KindServiceAccount, ID: "3f0b8f0e-0d5a-4b43-9d6e-7363696d0001", Name: "SCIM", Role: auth.RoleAdmin}

func TestAnExtensionManagesUserGroupsOfTheFirstWorkspace(t *testing.T) {
	t.Parallel()
	for _, multi := range []bool{false, true} {
		e := newEnv(t, multi)
		groups := NewProvisionedGroups(e.d.DB)
		kim, pat := uuid.MustParse(e.user("kim", auth.RoleEditor).ID), uuid.MustParse(e.user("pat", auth.RoleEditor).ID)
		payments, err := groups.Create(t.Context(), directory, "Payments")
		if err != nil {
			t.Fatal(err)
		}
		if err := groups.SetMembers(t.Context(), directory, payments, []uuid.UUID{kim, pat}, nil); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(
			groups.SetMembers(t.Context(), directory, payments, []uuid.UUID{kim}, []uuid.UUID{pat}),
			groups.Rename(t.Context(), directory, payments, "Pay"),
		); err != nil {
			t.Fatal(err)
		}
		got, err := groups.List(t.Context(), []uuid.UUID{payments, uuid.New()})
		if err != nil || len(got) != 1 || got[0].Name != "Pay" || !slices.Equal(got[0].Members, []uuid.UUID{kim}) {
			t.Errorf("groups = %+v, %v", got, err)
		}

		search, err := groups.Create(t.Context(), directory, "Search")
		if err != nil {
			t.Fatal(err)
		}
		gone := uuid.New()
		for name, c := range map[string]struct{ got, want error }{
			"a taken name":         {groups.Rename(t.Context(), directory, search, "PAY"), ErrGroupExists},
			"an empty name":        {groups.Rename(t.Context(), directory, search, ""), ErrGroupName},
			"a group that is gone": {groups.Rename(t.Context(), directory, gone, "x"), ErrNoGroup},
			"members of no group":  {groups.SetMembers(t.Context(), directory, gone, []uuid.UUID{kim}, nil), ErrNoGroup},
			"one unknown member":   {groups.SetMembers(t.Context(), directory, search, []uuid.UUID{pat, gone}, nil), auth.ErrNoUser},
			"deleting a group":     {groups.Delete(t.Context(), directory, payments), nil},
			"deleting no group":    {groups.Delete(t.Context(), directory, gone), ErrNoGroup},
		} {
			if !errors.Is(c.got, c.want) {
				t.Errorf("%s = %v, want %v", name, c.got, c.want)
			}
		}
		for name, want := range map[string]error{"search": ErrGroupExists, strings.Repeat("x", 101): ErrGroupName} {
			if _, err := groups.Create(t.Context(), directory, name); !errors.Is(err, want) {
				t.Errorf("creating %s = %v, want %v", name, err, want)
			}
		}
		if got, err := groups.List(t.Context(), []uuid.UUID{payments, search}); err != nil || len(got) != 1 || len(got[0].Members) != 0 {
			t.Errorf("groups left = %+v, %v, want one without the member that came with an unknown one", got, err)
		}
		if got := e.one(`SELECT string_agg(action || ':' || actor_name, ' ' ORDER BY occurred_at, id) FROM audit_events WHERE target_id = $1`, payments.String()); got != "team.create:SCIM team.member_add:SCIM team.member_add:SCIM team.member_remove:SCIM team.rename:SCIM team.delete:SCIM" {
			t.Errorf("audit = %s", got)
		}
	}
}
