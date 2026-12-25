package scim

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestOperationsChangeAGroup(t *testing.T) {
	t.Parallel()
	const start = `{"displayName":"Payments","externalId":"g-1","members":[{"value":"a"},{"value":"b"}]}`
	for name, c := range map[string]struct {
		op   string
		want string
		err  error
	}{
		"add a member":               {`{"op":"add","path":"members","value":[{"value":"c","display":"C"}]}`, "Payments g-1 a b c", nil},
		"add without a path":         {`{"op":"Add","value":{"members":[{"value":"c"}]}}`, "Payments g-1 a b c", nil},
		"replace the members":        {`{"op":"replace","path":"members","value":[{"value":"c"}]}`, "Payments g-1 c", nil},
		"remove one by its filter":   {`{"op":"remove","path":"members[value eq \"A\"]"}`, "Payments g-1 b", nil},
		"remove one by its value":    {`{"op":"Remove","path":"members","value":[{"value":"b"}]}`, "Payments g-1 a", nil},
		"remove all members":         {`{"op":"remove","path":"members"}`, "Payments g-1", nil},
		"remove all with a null":     {`{"op":"remove","path":"members","value":null}`, "Payments g-1", nil},
		"rename":                     {`{"op":"replace","value":{"id":"x","displayName":"Pay"}}`, "Pay g-1 a b", nil},
		"rename by a full path":      {`{"op":"replace","path":"` + groupSchema + `:displayName","value":"Pay"}`, "Pay g-1 a b", nil},
		"take the external ID away":  {`{"op":"remove","path":"externalId"}`, "Payments  a b", nil},
		"another filter":             {`{"op":"remove","path":"members[display eq \"A\"]"}`, "", errInvalidPath},
		"members that are no list":   {`{"op":"add","path":"members","value":"a"}`, "", errInvalidValue},
		"a removal without a target": {`{"op":"remove"}`, "", errNoTarget},
	} {
		var got groupChange
		var op operation
		if err := errors.Join(json.Unmarshal([]byte(start), &got), json.Unmarshal([]byte(c.op), &op)); err != nil {
			t.Fatal(err)
		}
		err := op.applyTo(&got)
		words := []string{got.DisplayName, got.ExternalID}
		for _, m := range got.Members {
			words = append(words, m.Value)
		}
		if !errors.Is(err, c.err) || err == nil && strings.Join(words, " ") != c.want {
			t.Errorf("%s = %q, %v, want %q, %v", name, strings.Join(words, " "), err, c.want, c.err)
		}
	}
}

func (c client) membersOf(id string) string {
	c.t.Helper()
	return c.one(`SELECT coalesce(string_agg(u.name, ' ' ORDER BY u.name), '') FROM team_members m JOIN users u ON u.id = m.user_id WHERE m.team_id = $1`, id)
}

func members(ids ...string) string {
	named := make([]string, len(ids))
	for i, id := range ids {
		named[i] = `{"value":"` + id + `"}`
	}
	return `[` + strings.Join(named, ",") + `]`
}

func TestTheIdentityProviderManagesItsUserGroups(t *testing.T) {
	c := run(t, "")
	kim, pat := c.want(http.StatusCreated, http.MethodPost, "/Users", kim).fields.ID, c.signedIn("pat", "")
	hand := c.signedIn("hand", "oidc_issuer = 'sso:https://other'")

	made := c.want(http.StatusCreated, http.MethodPost, "/Groups", `{"displayName":" Payments ","externalId":"g-1","members":`+members(kim, kim)+`}`)
	id := made.fields.ID
	if made.fields.DisplayName != "Payments" || made.fields.ExternalID != "g-1" || !strings.Contains(made.body, `"$ref":"`+c.URL+`/scim/v2/Users/`+kim+`"`) {
		t.Errorf("the new group = %s", made.body)
	}
	c.DB.Exec(t, `INSERT INTO team_members (workspace_id, team_id, user_id) SELECT workspace_id, id, $2 FROM teams WHERE id = $1`, id, hand)
	if got := c.want(http.StatusOK, http.MethodGet, "/Groups/"+id, "").body; strings.Contains(got, hand) {
		t.Errorf("the group names a user of another provider: %s", got)
	}
	c.want(http.StatusOK, http.MethodPatch, "/Groups/"+id, `{"Operations":[{"op":"add","path":"members","value":`+members(pat)+`},{"op":"remove","path":"members[value eq \"`+kim+`\"]"}]}`)
	if got := c.membersOf(id); got != "hand pat" {
		t.Errorf("members after a change = %s", got)
	}
	c.want(http.StatusOK, http.MethodPut, "/Groups/"+id, `{"displayName":"Pay","members":`+members(kim)+`}`)
	if got := c.membersOf(id) + " " + c.one(`SELECT name FROM teams WHERE id = $1`, id); got != "Kim hand Pay" {
		t.Errorf("the replaced group = %s", got)
	}
	c.want(http.StatusCreated, http.MethodPost, "/Groups", `{"displayName":"Search"}`)

	for query, want := range map[string]int{
		"": 2, "?count=1": 1, "?startIndex=3": 0, "?filter=displayName%20eq%20%22PAY%22": 1, "?filter=externalId%20eq%20%22g-1%22": 0, "?filter=id%20eq%20%22" + id + "%22": 1,
	} {
		if got := c.want(http.StatusOK, http.MethodGet, "/Groups"+query, "").fields; len(got.Resources) != want {
			t.Errorf("%s = %+v, want %d", query, got, want)
		}
	}
	if got := c.want(http.StatusBadRequest, http.MethodGet, "/Groups?filter=members%20eq%20%22x%22", ""); got.fields.ScimType != "invalidFilter" {
		t.Errorf("a filter on members = %s", got.body)
	}
	if got := c.want(http.StatusOK, http.MethodGet, "/Groups/"+id+"?excludedAttributes=members", "").body; strings.Contains(got, "members") {
		t.Errorf("without members = %s", got)
	}

	c.want(http.StatusNoContent, http.MethodDelete, "/Groups/"+id, "")
	c.want(http.StatusNotFound, http.MethodGet, "/Groups/"+id, "")
	if again := c.want(http.StatusCreated, http.MethodPost, "/Groups", `{"displayName":"Pay"}`).fields.ID; again == id {
		t.Error("a deleted group came back with its old ID")
	}
	if got := c.one(`SELECT string_agg(DISTINCT actor_name, ' ') FROM audit_events WHERE target_id = $1`, id); got != "SCIM" {
		t.Errorf("the audit log names %s", got)
	}
}

func TestTheIdentityProviderNeverReachesAnotherGroup(t *testing.T) {
	c := run(t, "")
	mine, other := c.signedIn("kim", ""), c.signedIn("other", "oidc_issuer = 'sso:https://other'")
	own := c.want(http.StatusCreated, http.MethodPost, "/Groups", `{"displayName":"Own"}`).fields.ID
	byHand, elsewhere := uuid.NewString(), uuid.NewString()
	for id, name := range map[string]string{byHand: "By hand", elsewhere: "Elsewhere"} {
		c.DB.Exec(t, `INSERT INTO teams (workspace_id, id, name) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2)`, id, name)
	}
	c.DB.Exec(t, `INSERT INTO eescim_groups (group_id, issuer) VALUES ($1, 'https://other')`, elsewhere)

	for _, id := range []string{byHand, elsewhere, uuid.NewString(), "1"} {
		for method, body := range map[string]string{
			http.MethodGet: "", http.MethodDelete: "", http.MethodPut: `{"displayName":"Mine"}`,
			http.MethodPatch: `{"Operations":[{"op":"add","path":"members","value":` + members(mine) + `}]}`,
		} {
			c.want(http.StatusNotFound, method, "/Groups/"+id, body)
		}
	}
	if got := c.want(http.StatusOK, http.MethodGet, "/Groups", "").fields; got.TotalResults != 1 {
		t.Errorf("listed groups = %+v", got)
	}
	for name, r := range map[string]struct {
		status       int
		method, path string
		body         string
	}{
		"a name that is taken":          {http.StatusConflict, http.MethodPost, "/Groups", `{"displayName":"by hand"}`},
		"a new name that is taken":      {http.StatusConflict, http.MethodPut, "/Groups/" + own, `{"displayName":"By hand"}`},
		"no name":                       {http.StatusBadRequest, http.MethodPost, "/Groups", `{"displayName":" "}`},
		"a long name":                   {http.StatusBadRequest, http.MethodPost, "/Groups", `{"displayName":"` + strings.Repeat("x", 101) + `"}`},
		"a member of another provider":  {http.StatusBadRequest, http.MethodPost, "/Groups", `{"displayName":"New","members":` + members(mine, other) + `}`},
		"a member that is no ID":        {http.StatusBadRequest, http.MethodPost, "/Groups", `{"displayName":"New","members":` + members("x") + `}`},
		"adding one of another":         {http.StatusBadRequest, http.MethodPatch, "/Groups/" + own, `{"Operations":[{"op":"add","path":"members","value":` + members(other) + `}]}`},
		"an external ID that is a line": {http.StatusBadRequest, http.MethodPut, "/Groups/" + own, `{"displayName":"Own","externalId":"a\nb"}`},
	} {
		if got := c.send(r.method, r.path, r.body); got.status != r.status {
			t.Errorf("%s = %d %s, want %d", name, got.status, got.body, r.status)
		}
	}
	if got := c.one(`SELECT string_agg(name, ', ' ORDER BY name) || (SELECT count(*) FROM team_members) FROM teams`); got != "By hand, Elsewhere, Own0" {
		t.Errorf("groups and members after the refusals = %s", got)
	}

	c.DB.Exec(t, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE EXCEPTION ''refused''; END'`)
	c.DB.Exec(t, `CREATE TRIGGER refuse BEFORE INSERT ON eescim_groups FOR EACH ROW EXECUTE FUNCTION refuse()`)
	c.want(http.StatusInternalServerError, http.MethodPost, "/Groups", `{"displayName":"Half"}`)
	if got := c.one(`SELECT count(*)::text FROM teams WHERE name = 'Half'`); got != "0" {
		t.Error("a group that could not be finished is left")
	}
}
