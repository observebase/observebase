package scim

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/pkg/extension/extensiontest"
)

func TestTheStoreKeepsTheUsersOfOneIssuer(t *testing.T) {
	t.Parallel()
	d := extensiontest.NewDatabaseWith(t, Migrations())
	s := store{db: d.DB, issuer: "https://idp.example.com"}
	other := store{db: d.DB, issuer: "https://other"}
	ids := map[string]uuid.UUID{}
	add := func(s store, name, externalID string) error {
		id := uuid.New()
		ids[name] = id
		d.Exec(t, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1::uuid, 'sso', $1::uuid::text, 'a@example.com', 'A')`, id)
		return s.save(t.Context(), id, User{UserName: name, ExternalID: externalID, DisplayName: "A"})
	}
	if err := errors.Join(add(s, "kim", "x"), add(s, "lee", "x"), add(other, "Kim", "x")); err != nil {
		t.Fatal(err)
	}
	if err := add(s, "KIM", ""); !errors.Is(err, errNameTaken) {
		t.Errorf("the same name in capitals = %v", err)
	}
	if err := s.save(t.Context(), ids["lee"], User{UserName: "leo", ExternalID: "x"}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.byName(t.Context(), "LEO"); err != nil || len(got) != 1 || got[0].ID != ids["lee"] || got[0].User.DisplayName != "" {
		t.Errorf("the changed user = %+v, %v", got, err)
	}
	if got, err := s.byID(t.Context(), ids["Kim"]); err != nil || len(got) != 0 {
		t.Errorf("a user of another issuer = %+v, %v", got, err)
	}
	if got, err := s.byExternalID(t.Context(), "x"); err != nil || len(got) != 2 {
		t.Errorf("the users of an external ID = %+v, %v", got, err)
	}
	if got, total, err := s.page(t.Context(), 1, 1); err != nil || total != 2 || len(got) != 1 {
		t.Errorf("the second page = %+v of %d, %v", got, total, err)
	}
	if err := errors.Join(other.forget(t.Context(), ids["kim"]), s.forget(t.Context(), ids["lee"])); err != nil {
		t.Fatal(err)
	}
	if _, total, err := s.page(t.Context(), 0, 0); err != nil || total != 1 {
		t.Errorf("%d users are left, %v, want 1", total, err)
	}
	if problems := extensiontest.IsolationProblems(t, d, extensiontest.Tables{Shared: map[string]string{"eescim_users": "The users whom an identity provider manages belong to the server, as those of the table users do.", "eescim_groups": "Which user groups an identity provider made; the groups themselves are in the table teams."}}); len(problems) > 0 {
		t.Error(problems)
	}
}
