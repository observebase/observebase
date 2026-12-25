package scim

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
)

const (
	token = "0123456789abcdef0123456789abcdef"
	idp   = "https://idp.example.com"
)

type client struct {
	t *testing.T
	extensiontest.Server
}

type answered struct {
	status int
	body   string
	fields struct {
		ID           string
		UserName     string
		ExternalID   string
		DisplayName  string
		Active       bool
		ScimType     string
		TotalResults int
		ItemsPerPage int
		Resources    []struct{ ID, UserName string }
	}
}

func run(t *testing.T, subject string) client {
	t.Helper()
	settings, err := ReadSettings(func(name string) (string, bool) {
		return map[string]string{TokenSetting: token, SubjectSetting: subject}[name], true
	})
	if err != nil {
		t.Fatal(err)
	}
	return client{t, extensiontest.Run(t, extension.Set{
		Name: "test-edition", Migrations: []extension.MigrationSet{Migrations()},
		Start: func(_ context.Context, env extension.Env) (extension.Parts, error) {
			return extension.Parts{Mounts: []extension.Mount{NewHandler(settings, idp, env.DB, env.Provisioning, env.UserGroups, env.PublicURL, env.Logger).Mount()}}, nil
		},
	})}
}

func (c client) sendWith(authorization, method, path, body string) answered {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.URL+Path+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Authorization", authorization)
	req.Header.Set("Content-Type", "application/scim+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	out := answered{status: resp.StatusCode, body: string(raw)}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out.fields); err != nil || resp.Header.Get("Content-Type") != "application/scim+json" {
			c.t.Fatalf("%s %s = %d %s %s", method, path, out.status, resp.Header.Get("Content-Type"), raw)
		}
	}
	return out
}

func (c client) send(method, path, body string) answered {
	c.t.Helper()
	return c.sendWith("Bearer "+token, method, path, body)
}

func (c client) want(status int, method, path, body string) answered {
	c.t.Helper()
	got := c.send(method, path, body)
	if got.status != status {
		c.t.Fatalf("%s %s %s = %d %s, want %d", method, path, body, got.status, got.body, status)
	}
	return got
}

func (c client) one(query string, args ...any) string {
	c.t.Helper()
	var got string
	if err := c.DB.SQLDB(c.t).QueryRowContext(c.t.Context(), query, args...).Scan(&got); err != nil {
		c.t.Fatal(err)
	}
	return got
}

func (c client) signedIn(subject, set string) string {
	c.t.Helper()
	id := uuid.NewString()
	c.DB.Exec(c.t, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1, 'sso:' || $2, $3, $3 || '@example.com', $3)`, id, idp, subject)
	c.DB.Exec(c.t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'editor')`, id)
	if set != "" {
		c.DB.Exec(c.t, `UPDATE users SET `+set+` WHERE id = $1`, id)
	}
	return id
}

const kim = `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"kim","externalId":"x-1","displayName":"Kim","emails":[{"value":"kim@example.com","type":"work","primary":true}],"active":true}`

func TestTheIdentityProviderManagesItsUsers(t *testing.T) {
	c := run(t, "")

	made := c.want(http.StatusCreated, http.MethodPost, "/Users", kim)
	id := made.fields.ID
	if !made.fields.Active || made.fields.ExternalID != "x-1" || !strings.Contains(made.body, `"location":"`+c.URL+`/scim/v2/Users/`+id+`"`) {
		t.Errorf("the new user = %s", made.body)
	}
	if got := c.one(`SELECT oidc_issuer || ' ' || oidc_subject || ' ' || email || ' ' || name FROM users WHERE id = $1`, id); got != "sso:"+idp+" kim kim@example.com Kim" {
		t.Errorf("the account = %s", got)
	}
	if got := c.want(http.StatusConflict, http.MethodPost, "/Users", strings.Replace(kim, `"kim"`, `"KIM"`, 1)); got.fields.ScimType != "uniqueness" {
		t.Errorf("the same user again = %s", got.body)
	}

	c.want(http.StatusOK, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"replace","path":"userName","value":"kimberly"},{"op":"replace","value":{"displayName":"Kimberly"}}]}`)
	if got := c.one(`SELECT oidc_subject || ' ' || name FROM users WHERE id = $1`, id); got != "kimberly Kimberly" {
		t.Errorf("the account after a change = %s", got)
	}
	if got := c.want(http.StatusOK, http.MethodPut, "/Users/"+id, kim); got.fields.UserName != "kim" || !got.fields.Active {
		t.Errorf("the replaced user = %s", got.body)
	}

	c.DB.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (sha256('x'), $1, now() + interval '1 hour')`, id)
	if got := c.want(http.StatusOK, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"Replace","path":"active","value":"False"}]}`); got.fields.Active {
		t.Errorf("the deactivated user = %s", got.body)
	}
	if got := c.one(`SELECT (deactivated_at IS NOT NULL)::text || (SELECT count(*) FROM sessions WHERE user_id = u.id) FROM users u WHERE id = $1`, id); got != "true0" {
		t.Errorf("deactivated and sessions = %s", got)
	}
	if got := c.want(http.StatusOK, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"replace","path":"displayName","value":"K"}]}`); got.fields.Active {
		t.Errorf("a new name brought the user back: %s", got.body)
	}
	if got := c.want(http.StatusOK, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"replace","path":"active","value":true}]}`); !got.fields.Active {
		t.Errorf("the reactivated user = %s", got.body)
	}

	c.want(http.StatusNoContent, http.MethodDelete, "/Users/"+id, "")
	c.want(http.StatusNotFound, http.MethodGet, "/Users/"+id, "")
	c.want(http.StatusNotFound, http.MethodDelete, "/Users/"+id, "")
	if got := c.one(`SELECT (deactivated_at IS NOT NULL)::text FROM users WHERE id = $1`, id); got != "true" {
		t.Errorf("a deleted user is deactivated: %s", got)
	}
	if again := c.want(http.StatusCreated, http.MethodPost, "/Users", kim); again.fields.ID != id || !again.fields.Active {
		t.Errorf("the user added again = %s, want %s", again.body, id)
	}
	if got := c.one(`SELECT string_agg(DISTINCT actor_name, ' ') FROM audit_events WHERE target_id = $1`, id); got != "SCIM" {
		t.Errorf("the audit log names %s", got)
	}
}

func TestUsersAreFoundAndListed(t *testing.T) {
	c := run(t, "")
	first := c.want(http.StatusCreated, http.MethodPost, "/Users", kim).fields.ID
	c.want(http.StatusCreated, http.MethodPost, "/Users", `{"userName":"lee@example.com","active":false}`)
	pat := c.signedIn("pat", "")
	c.signedIn("gone", "deactivated_at = now()")
	c.signedIn("elsewhere", "oidc_issuer = 'sso:https://other'")

	for filter, want := range map[string]string{
		`userName eq "Kim"`:                first,
		`externalId eq "x-1"`:              first,
		`id eq "` + first + `"`:            first,
		`userName eq "pat"`:                pat,
		`id eq "` + pat + `"`:              pat,
		`userName eq "gone"`:               "",
		`userName eq "elsewhere"`:          "",
		`userName eq "nobody"`:             "",
		`externalId eq "x-2"`:              "",
		`id eq "1"`:                        "",
		`id eq "` + uuid.NewString() + `"`: "",
	} {
		got := c.want(http.StatusOK, http.MethodGet, "/Users?filter="+strings.NewReplacer(" ", "%20", `"`, "%22").Replace(filter), "").fields
		if want == "" && got.TotalResults != 0 || want != "" && (got.TotalResults != 1 || got.Resources[0].ID != want) {
			t.Errorf("%s = %+v, want %q", filter, got, want)
		}
	}
	for _, filter := range []string{"userName%20co%20%22k%22", "userName", "displayName%20eq%20%22k%22", "userName%20eq%20k"} {
		if got := c.want(http.StatusBadRequest, http.MethodGet, "/Users?filter="+filter, ""); got.fields.ScimType != "invalidFilter" {
			t.Errorf("%s = %s", filter, got.body)
		}
	}
	for query, want := range map[string]int{"": 2, "?count=1": 1, "?startIndex=2": 1, "?startIndex=3": 0, "?count=0": 0, "?count=x&startIndex=-1": 2} {
		if got := c.want(http.StatusOK, http.MethodGet, "/Users"+query, "").fields; got.TotalResults != 2 || got.ItemsPerPage != want || len(got.Resources) != want {
			t.Errorf("%s = %+v, want %d of 2", query, got, want)
		}
	}
	if got := c.want(http.StatusOK, http.MethodGet, "/Users/"+pat, "").fields; got.UserName != "pat" || !got.Active {
		t.Errorf("a user who only signed in = %+v", got)
	}
	if got := c.want(http.StatusCreated, http.MethodPost, "/Users", strings.ReplaceAll(kim, "kim", "pat")).fields; got.ID != pat {
		t.Errorf("a user who signed in before was added as %s, want %s", got.ID, pat)
	}
}

func TestTheTokenOpensOnlySCIM(t *testing.T) {
	c := run(t, "")
	for name, authorization := range map[string]string{"none": "", "wrong": "Bearer " + strings.Repeat("x", 32), "another scheme": "Basic " + token, "cut": "Bearer " + token[:31]} {
		for _, path := range []string{"/Users", "/ServiceProviderConfig", "/nothing"} {
			if got := c.sendWith(authorization, http.MethodGet, path, ""); got.status != http.StatusUnauthorized {
				t.Errorf("%s token for %s = %d", name, path, got.status)
			}
		}
	}
	if got := c.sendWith("bearer "+token, http.MethodGet, "/Users", "").status; got != http.StatusOK {
		t.Errorf("the scheme in small letters = %d", got)
	}
	if got := c.SendFromCLI(t, token, http.MethodGet, "/api/v1/me", "").Status; got != http.StatusUnauthorized {
		t.Errorf("the API with the SCIM token = %d", got)
	}
	if got := c.want(http.StatusOK, http.MethodGet, "/ServiceProviderConfig", "").body; !strings.Contains(got, `"patch":{"supported":true}`) {
		t.Errorf("config = %s", got)
	}
	if got := c.want(http.StatusOK, http.MethodGet, "/ResourceTypes", ""); got.fields.TotalResults != 2 {
		t.Errorf("types = %s", got.body)
	}
	c.want(http.StatusNotFound, http.MethodGet, "/nothing", "")
}

func TestWhatTheIdentityProviderMayNotDo(t *testing.T) {
	c := run(t, "external_id")
	id := c.want(http.StatusCreated, http.MethodPost, "/Users", kim).fields.ID
	if got := c.one(`SELECT oidc_subject FROM users WHERE id = $1`, id); got != "x-1" {
		t.Errorf("the user signs in as %s", got)
	}
	root := c.signedIn("root", "install_admin_source = 'manual'")
	gone := c.signedIn("gone", "install_admin_source = 'manual', deactivated_at = now()")
	other := c.signedIn("other", "oidc_issuer = 'sso:https://other'")
	owner := c.signedIn("owner", "oidc_issuer = 'observebase:sign-in-link', install_admin_source = 'manual'")

	move := func(to string) string {
		return `{"Operations":[{"op":"replace","path":"externalId","value":"` + to + `"}]}`
	}
	named := func(name, externalID string) string {
		return `{"userName":"` + name + `","externalId":"` + externalID + `","emails":[{"value":"` + name + `@example.com"}]}`
	}
	for name, r := range map[string]struct {
		status             int
		method, path, body string
	}{
		"move a Superuser":                 {http.StatusForbidden, http.MethodPatch, "/Users/" + root, move("x-9")},
		"take a Superuser's ID":            {http.StatusConflict, http.MethodPatch, "/Users/" + id, move("root")},
		"bring a Superuser back":           {http.StatusForbidden, http.MethodPost, "/Users", named("gone", "gone")},
		"take the account of a link":       {http.StatusForbidden, http.MethodPost, "/Users", named("owner", "owner")},
		"change a user of another issuer":  {http.StatusNotFound, http.MethodPatch, "/Users/" + other, move("x-9")},
		"delete a user of another issuer":  {http.StatusNotFound, http.MethodDelete, "/Users/" + other, ""},
		"add a user without a sign-in ID":  {http.StatusBadRequest, http.MethodPost, "/Users", `{"userName":"mo@example.com"}`},
		"add a user without an address":    {http.StatusBadRequest, http.MethodPost, "/Users", `{"userName":"mo","externalId":"x-5"}`},
		"send no JSON":                     {http.StatusBadRequest, http.MethodPost, "/Users", `{`},
		"send too much":                    {http.StatusBadRequest, http.MethodPost, "/Users", `"` + strings.Repeat("x", maxBodyBytes) + `"`},
		"change nothing":                   {http.StatusBadRequest, http.MethodPatch, "/Users/" + id, `{"Operations":[]}`},
		"take the ID away":                 {http.StatusBadRequest, http.MethodPatch, "/Users/" + id, `{"Operations":[{"op":"remove","path":"externalId"}]}`},
		"replace with a wrong kind":        {http.StatusBadRequest, http.MethodPut, "/Users/" + id, `{"userName":5}`},
		"change a user who does not exist": {http.StatusNotFound, http.MethodPut, "/Users/" + uuid.NewString(), kim},
		"change a user by a wrong ID":      {http.StatusNotFound, http.MethodPatch, "/Users/1", move("x-9")},
	} {
		if got := c.send(r.method, r.path, r.body); got.status != r.status {
			t.Errorf("%s = %d %s, want %d", name, got.status, got.body, r.status)
		}
	}
	if got := c.one(`SELECT string_agg(oidc_subject || (deactivated_at IS NOT NULL)::text, ' ' ORDER BY oidc_subject) FROM users WHERE id = ANY($1::uuid[])`, []string{root, gone, other, owner}); got != "gonetrue otherfalse ownerfalse rootfalse" {
		t.Errorf("the accounts after the refusals = %s", got)
	}
	if got := c.one(`SELECT count(*)::text FROM eescim_users`); got != "1" {
		t.Errorf("%s users have SCIM attributes after the refusals, want 1", got)
	}
	c.want(http.StatusCreated, http.MethodPost, "/Users", named("lee", "x-2"))
	if got := c.want(http.StatusConflict, http.MethodPut, "/Users/"+id, named("lee", "x-3")); got.fields.ScimType != "uniqueness" {
		t.Errorf("a taken user name = %s", got.body)
	}
	if got := c.one(`SELECT oidc_subject || ' ' || email FROM users WHERE id = $1`, id); got != "x-1 kim@example.com" {
		t.Errorf("the account after a taken user name = %s", got)
	}
	if got := c.want(http.StatusOK, http.MethodGet, "/Users/"+root, "").fields; got.ExternalID != "root" || got.UserName != "root@example.com" {
		t.Errorf("a user who only signed in = %+v", got)
	}
}
