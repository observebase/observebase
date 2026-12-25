package datasource

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/objects"
)

var member = auth.Principal{Kind: auth.KindUser, ID: "7a1f3f3e-6d0c-4f0e-9a5e-0d4e3d7f1b11", Role: auth.RoleViewer}

func as(t *testing.T, a Access) context.Context {
	t.Helper()
	return WithAccess(t.Context(), a)
}

func grantedRegistry(t *testing.T) (*Registry, *int, *error) {
	t.Helper()
	r, _, _ := newTestRegistry(t, Instance{UID: "file", Datasource: fake("loki"), Audience: AudienceAdmins})
	if err := r.AddBuiltIn(Instance{UID: "audit", Datasource: fake("clickhouse")}); err != nil {
		t.Fatal(err)
	}
	for _, in := range []Instance{
		{UID: "open", Datasource: fake("prometheus")},
		{UID: "orders", Datasource: fake("prometheus"), Audience: AudienceAdmins},
		{UID: "payroll", Datasource: fake("loki"), Audience: AudienceAdmins},
	} {
		if err := r.Put(t.Context(), in); err != nil {
			t.Fatal(err)
		}
	}
	asked, failure := new(int), new(error)
	r.GrantWith(func(_ context.Context, id uuid.UUID) ([]string, error) {
		*asked++
		if id.String() != member.ID {
			return nil, nil
		}
		return []string{"orders", "open", "audit", "file", "gone"}, *failure
	})
	return r, asked, failure
}

func uidsOf(list []Instance) string {
	uids := make([]string, len(list))
	for i, in := range list {
		uids[i] = in.UID
	}
	return strings.Join(uids, " ")
}

func TestAGrantOpensOnlyItsOwnAppDatasourceToItsUser(t *testing.T) {
	t.Parallel()
	r, _, _ := grantedRegistry(t)
	stranger, account, former, admin := member, member, member, member
	stranger.ID = uuid.NewString()
	account.Kind = auth.KindServiceAccount
	former.Role = ""
	admin.Role = auth.RoleAdmin
	for _, tc := range []struct {
		name    string
		access  Access
		visible string
	}{
		{"the user", Access{By: member}, "open orders"},
		{"the user's run for Admins", Access{By: member, Audience: AudienceAdmins}, "open orders"},
		{"the user's run for everyone", Access{By: member, Audience: AudienceEveryone}, "open"},
		{"another user", Access{By: stranger}, "open"},
		{"a service account with the same ID", Access{By: account}, "open"},
		{"a user without a role", Access{By: former}, "open"},
		{"nobody", Access{}, "open"},
		{"an Admin", Access{By: admin}, "audit file open orders payroll"},
	} {
		ctx := as(t, tc.access)
		if got := uidsOf(r.Visible(ctx)); got != tc.visible {
			t.Errorf("%s sees %q, want %q", tc.name, got, tc.visible)
		}
		for _, uid := range []string{"audit", "file", "open", "orders", "payroll"} {
			_, err := r.Describe(ctx, uid)
			if want := strings.Contains(tc.visible, uid); (err == nil) != want {
				t.Errorf("%s describes %s: %v", tc.name, uid, err)
			}
		}
	}
	if got := uidsOf(r.VisibleToEveryone(as(t, Access{By: member}))); got != "open" {
		t.Errorf("a granted datasource counts as open to everyone: %q", got)
	}
}

func TestAGrantedReadIsWithheldFromEveryoneAndNotedAsRestricted(t *testing.T) {
	t.Parallel()
	r, _, _ := grantedRegistry(t)
	everyone := as(t, Access{By: member, Audience: AudienceEveryone})
	if _, err := r.For(everyone, "orders"); !errors.Is(err, ErrWithheld) {
		t.Errorf("a run that everyone reads: %v", err)
	}
	if _, err := r.For(everyone, "payroll"); errors.Is(err, ErrWithheld) || !errors.Is(err, ErrNotVisible) {
		t.Errorf("a datasource without a grant is told apart from an unknown one: %v", err)
	}
	ctx, read := NotingRestrictedReads(as(t, Access{By: member}))
	if _, err := r.For(ctx, "open"); err != nil || read() {
		t.Fatalf("an open read: %v, noted %v", err, read())
	}
	if _, err := r.For(ctx, "orders"); err != nil || !read() {
		t.Errorf("a granted read: %v, noted %v", err, read())
	}
}

func TestGrantsAreReadAgainAtEveryLookupAndFailClosed(t *testing.T) {
	t.Parallel()
	r, asked, failure := grantedRegistry(t)
	ctx := as(t, Access{By: member})
	granted := func(ctx context.Context) []string {
		_, uids := r.HoldGrants(ctx)
		return uids
	}
	if got := granted(ctx); !reflect.DeepEqual(got, []string{"orders"}) {
		t.Errorf("granted = %v", got)
	}
	if got := granted(as(t, Access{By: member, Audience: AudienceEveryone})); got != nil {
		t.Errorf("granted in a run that everyone reads = %v", got)
	}
	if granted(t.Context()) != nil {
		t.Error("granted without access")
	}
	before := *asked
	_, _ = r.Describe(ctx, "open")
	_, _ = r.Describe(ctx, "audit")
	if *asked != before {
		t.Error("a datasource that no grant can open asked for grants")
	}
	*failure = errors.New("db")
	if _, err := r.Describe(ctx, "orders"); !errors.Is(err, ErrNotVisible) || len(r.Visible(ctx)) != 1 {
		t.Errorf("a failed read of the grants opened the datasource: %v", err)
	}
	*failure = nil
	if err := r.Put(t.Context(), Instance{UID: "orders", Datasource: fake("prometheus")}); err != nil {
		t.Fatal(err)
	}
	if got := granted(ctx); got != nil {
		t.Errorf("a datasource open to everyone is still listed as granted: %v", got)
	}
}

func TestHeldGrantsAnswerForOneUserOnly(t *testing.T) {
	t.Parallel()
	r, asked, failure := grantedRegistry(t)
	ctx := as(t, Access{By: member})
	held, _ := r.HoldGrants(ctx)
	*failure = errors.New("db")
	before := *asked
	if _, err := r.Describe(held, "orders"); err != nil || *asked != before {
		t.Errorf("a held grant = %v, asked again %v", err, *asked != before)
	}
	other := member
	other.ID = "0d5c2a52-4d0b-4b43-8c37-5e4a7f0a9d11"
	if _, err := r.Describe(WithAccess(held, Access{By: other}), "orders"); !errors.Is(err, ErrNotVisible) {
		t.Errorf("another user read with a held grant: %v", err)
	}
	held, _ = r.HoldGrants(ctx)
	*failure = nil
	if _, err := r.Describe(held, "orders"); !errors.Is(err, ErrNotVisible) {
		t.Errorf("grants that were not read opened the datasource later: %v", err)
	}
}

func TestWithoutGrantsARestrictedDatasourceStaysWithAdmins(t *testing.T) {
	t.Parallel()
	r, _, _ := newTestRegistry(t)
	if err := r.Put(t.Context(), Instance{UID: "orders", Datasource: fake("loki"), Audience: AudienceAdmins}); err != nil {
		t.Fatal(err)
	}
	r.GrantWith(nil)
	if _, err := r.Describe(as(t, Access{By: member}), "orders"); !errors.Is(err, ErrNotVisible) {
		t.Errorf("got %v", err)
	}
}

func TestAGrantedDatasourceSaysWhoCanQueryIt(t *testing.T) {
	t.Parallel()
	r, _, _ := grantedRegistry(t)
	card, err := objects.New(r.Objects()...).Card(t.Context(), member, objects.Ref{Kind: "datasource", ID: "orders"}, 0)
	if err != nil || !card.AdminsOnly || !strings.HasSuffix(card.Text, "Only Admins and chosen user groups can query it.") {
		t.Errorf("card = %+v, %v", card, err)
	}
}
