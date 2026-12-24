package prompts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/audit/audittest"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type env struct {
	t     *testing.T
	d     *dbtest.Database
	h     http.Handler
	flush func()
}

func newEnv(t *testing.T) *env {
	t.Helper()
	gin.SetMode(gin.TestMode)
	d := dbtest.New(t)
	mw, flush := audittest.Middleware(t, d)
	r := gin.New()
	g := r.Group("/api/v1", mw, func(c *gin.Context) {
		var p auth.Principal
		if err := json.Unmarshal([]byte(c.GetHeader("X-Test-Principal")), &p); err == nil {
			ctx := auth.WithPrincipal(c.Request.Context(), p)
			if id, err := uuid.Parse(p.ID); err == nil {
				audit.Update(ctx, func(s *audit.Scope) {
					s.Actor = audit.Actor{Kind: audit.ActorUser, ID: uuid.NullUUID{UUID: id, Valid: true}, Name: p.Name}
				})
			}
			c.Request = c.Request.WithContext(ctx)
		}
	})
	NewHandler(d.DB, slog.New(slog.DiscardHandler)).Register(auth.NewRoutes(g))
	return &env{t: t, d: d, h: r, flush: flush}
}

func (e *env) user(name string, role auth.Role) auth.Principal {
	e.t.Helper()
	row, err := e.d.Queries().UpsertUser(e.t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp", OidcSubject: name, Email: strings.ToLower(name) + "@example.com", Name: name})
	if err != nil {
		e.t.Fatal(err)
	}
	e.d.Exec(e.t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2) ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, row.ID, string(role))
	return auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Name: name, Role: role}
}

func (e *env) do(p auth.Principal, method, path string, body any) (int, map[string]any) {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if s, ok := body.(string); ok {
			buf.WriteString(s)
		} else if err := json.NewEncoder(&buf).Encode(body); err != nil {
			e.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "/api/v1"+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	principal, _ := json.Marshal(p)
	req.Header.Set("X-Test-Principal", string(principal))
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	out := map[string]any{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			e.t.Fatalf("%s %s body %q: %v", method, path, rec.Body, err)
		}
	}
	return rec.Code, out
}

func (e *env) create(p auth.Principal, name string, shared bool) string {
	e.t.Helper()
	code, body := e.do(p, http.MethodPost, "/prompts", map[string]any{"name": name, "body": "Why is " + name + " slow?", "shared": shared})
	if code != http.StatusCreated {
		e.t.Fatalf("create %s = %d %v", name, code, body)
	}
	return body["id"].(string)
}

func names(body map[string]any) []string {
	var out []string
	for _, p := range body["prompts"].([]any) {
		out = append(out, p.(map[string]any)["name"].(string))
	}
	return out
}

func TestAnEditorSavesAPromptAndSeesItWithTheSharedOnesOfOthers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, grace := e.user("Ada", auth.RoleEditor), e.user("Grace", auth.RoleViewer)
	code, body := e.do(ada, http.MethodPost, "/prompts", map[string]any{"name": "  latency   check ", "body": "Is p99 up?", "shared": true})
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, body)
	}
	delete(body, "created_at")
	delete(body, "updated_at")
	id := body["id"].(string)
	want := map[string]any{"id": id, "name": "latency check", "body": "Is p99 up?", "shared": true, "can_edit": true, "owner": map[string]any{"id": ada.ID, "name": "Ada"}}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("created = %v\nwant %v", body, want)
	}
	e.create(ada, "mine", false)
	e.create(e.user("Linus", auth.RoleEditor), "his own", false)

	if _, body := e.do(ada, http.MethodGet, "/prompts", nil); !reflect.DeepEqual(names(body), []string{"latency check", "mine"}) {
		t.Errorf("owner list = %v", names(body))
	}
	_, body = e.do(grace, http.MethodGet, "/prompts", nil)
	if !reflect.DeepEqual(names(body), []string{"latency check"}) || body["prompts"].([]any)[0].(map[string]any)["can_edit"] != false {
		t.Errorf("viewer list = %v", body)
	}
	for query, want := range map[string][]string{"LATENCY%20check": {"latency check"}, "mine": nil, "!!": nil} {
		if _, body := e.do(grace, http.MethodGet, "/prompts?name="+query, nil); !reflect.DeepEqual(names(body), want) {
			t.Errorf("by name %q = %v, want %v", query, names(body), want)
		}
	}
	if code, body := e.do(grace, http.MethodGet, "/prompts?name="+strings.Repeat("a", MaxNameRunes+1), nil); code != http.StatusBadRequest || body["code"] != "invalid_request" {
		t.Errorf("long name = %d %v", code, body)
	}
	e.flush()
	events := e.d.AuditEvents(t, string(actionCreate))
	if len(events) != 1 || events[0].Outcome != "success" || events[0].TargetID != id || events[0].Data["owner_id"] != ada.ID {
		t.Errorf("create events = %+v, want one for the shared prompt", events)
	}
}

func TestCreateRefusesBadInputDuplicatesAndTheHundredAndFirstPrompt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleEditor)
	e.create(ada, "dup", true)
	cases := []struct {
		body       any
		code       int
		errCode    string
		errMessage string
	}{
		{map[string]any{"body": "x"}, 422, "invalid_name", messageInvalidName},
		{map[string]any{"name": "ok"}, 422, "invalid_body", "body is required"},
		{map[string]any{"name": "-bad", "body": "x"}, 422, "invalid_name", messageInvalidName},
		{map[string]any{"name": "ok", "body": " "}, 422, "invalid_body", ""},
		{`{"name":`, 400, "invalid_request", ""},
		{map[string]any{"name": "DUP", "body": "x"}, 409, "name_taken", messageOwnNameTaken},
		{map[string]any{"name": "dup", "body": "x", "shared": true}, 409, "name_taken", messageOwnNameTaken},
	}
	for _, tc := range cases {
		code, body := e.do(ada, http.MethodPost, "/prompts", tc.body)
		if code != tc.code || body["code"] != tc.errCode || (tc.errMessage != "" && body["error"] != tc.errMessage) {
			t.Errorf("%v = %d %v", tc.body, code, body)
		}
	}
	grace := e.user("Grace", auth.RoleEditor)
	if code, body := e.do(grace, http.MethodPost, "/prompts", map[string]any{"name": "Dup", "body": "x", "shared": true}); code != 409 || body["error"] != messageSharedNameTaken {
		t.Errorf("shared duplicate = %d %v", code, body)
	}
	e.create(grace, "dup", false)
	for i := 1; i < MaxPerOwner; i++ {
		e.create(ada, fmt.Sprint("p", i), false)
	}
	if code, body := e.do(ada, http.MethodPost, "/prompts", map[string]any{"name": "one more", "body": "x"}); code != 422 || body["code"] != "too_many_prompts" || body["error"] != messageTooMany {
		t.Errorf("101st = %d %v", code, body)
	}
	if code, _ := e.do(e.user("Vera", auth.RoleViewer), http.MethodPost, "/prompts", map[string]any{"name": "v", "body": "x"}); code != http.StatusForbidden {
		t.Errorf("viewer create = %d", code)
	}
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: uuid.NewString(), Name: "ci", Role: auth.RoleAdmin}
	if code, _ := e.do(key, http.MethodPost, "/prompts", map[string]any{"name": "k", "body": "x"}); code != http.StatusForbidden {
		t.Errorf("key create = %d", code)
	}
}

func TestOnlyTheOwnerOrAnAdminOfASharedPromptChangesIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, grace, admin := e.user("Ada", auth.RoleEditor), e.user("Grace", auth.RoleEditor), e.user("Root", auth.RoleAdmin)
	shared, private := e.create(ada, "shared one", true), e.create(ada, "private one", false)

	if code, body := e.do(grace, http.MethodPatch, "/prompts/"+shared, map[string]any{"body": "x"}); code != http.StatusForbidden || body["code"] != "not_owner" || body["error"] != messageNotOwner {
		t.Errorf("other editor = %d %v", code, body)
	}
	for _, p := range []auth.Principal{grace, admin} {
		if code, body := e.do(p, http.MethodPatch, "/prompts/"+private, map[string]any{"body": "x"}); code != http.StatusNotFound || body["code"] != "not_found" {
			t.Errorf("%s on a private prompt = %d %v", p.Name, code, body)
		}
	}
	code, body := e.do(admin, http.MethodPatch, "/prompts/"+shared, map[string]any{"name": "renamed", "body": "new body"})
	if code != http.StatusOK || body["name"] != "renamed" || body["body"] != "new body" || body["shared"] != true || body["owner"].(map[string]any)["name"] != "Ada" {
		t.Errorf("admin patch = %d %v", code, body)
	}
	steps := []struct {
		patch  map[string]any
		action audit.Action
	}{
		{map[string]any{"shared": false}, actionUnshare},
		{map[string]any{"body": "private edit"}, ""},
		{map[string]any{"shared": true}, actionShare},
		{map[string]any{"shared": true}, actionUpdate},
	}
	for _, s := range steps {
		if code, body := e.do(ada, http.MethodPatch, "/prompts/"+shared, s.patch); code != http.StatusOK {
			t.Errorf("patch %v = %d %v", s.patch, code, body)
		}
	}
	for _, bad := range []struct {
		path string
		body any
		code int
	}{
		{"/prompts/" + shared, map[string]any{}, 400},
		{"/prompts/" + shared, map[string]any{"name": " "}, 422},
		{"/prompts/" + shared, map[string]any{"body": strings.Repeat("x", maxBodyBytes)}, http.StatusRequestEntityTooLarge},
		{"/prompts/nope", map[string]any{"body": "x"}, 400},
		{"/prompts/" + uuid.NewString(), map[string]any{"body": "x"}, 404},
		{"/prompts/" + shared, "[", 400},
	} {
		if code, body := e.do(ada, http.MethodPatch, bad.path, bad.body); code != bad.code {
			t.Errorf("patch %s %v = %d %v", bad.path, bad.body, code, body)
		}
	}
	e.create(grace, "taken", false)
	if code, body := e.do(grace, http.MethodPatch, "/prompts/"+e.create(grace, "other", false), map[string]any{"name": "taken"}); code != 409 || body["code"] != "name_taken" {
		t.Errorf("rename onto own name = %d %v", code, body)
	}

	e.flush()
	var got []string
	for _, a := range []audit.Action{actionUpdate, actionShare, actionUnshare} {
		for _, ev := range e.d.AuditEvents(t, string(a)) {
			if ev.Outcome != "success" {
				continue
			}
			got = append(got, fmt.Sprintf("%s %s %v %v", ev.Action, ev.Reason, ev.Data["changed"], ev.Data["from_name"]))
		}
	}
	want := []string{
		"saved_prompt.update  [name body] shared one",
		"saved_prompt.update no_change [] renamed",
		"saved_prompt.share  [shared] <nil>",
		"saved_prompt.unshare  [shared] <nil>",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events = %q\nwant %q", got, want)
	}
}

func TestDeletingAPromptRecordsOnlySharedOnes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, admin := e.user("Ada", auth.RoleEditor), e.user("Root", auth.RoleAdmin)
	shared, private := e.create(ada, "shared one", true), e.create(ada, "private one", false)
	if code, _ := e.do(admin, http.MethodDelete, "/prompts/"+private, nil); code != http.StatusNotFound {
		t.Errorf("admin deletes a private prompt = %d", code)
	}
	for _, id := range []string{shared, private} {
		p := ada
		if id == shared {
			p = admin
		}
		if code, body := e.do(p, http.MethodDelete, "/prompts/"+id, nil); code != http.StatusNoContent {
			t.Errorf("delete = %d %v", code, body)
		}
	}
	if code, _ := e.do(ada, http.MethodDelete, "/prompts/"+shared, nil); code != http.StatusNotFound {
		t.Errorf("second delete = %d", code)
	}
	if code, _ := e.do(ada, http.MethodDelete, "/prompts/bad", nil); code != http.StatusBadRequest {
		t.Errorf("bad id = %d", code)
	}
	e.flush()
	var deleted []string
	for _, ev := range e.d.AuditEvents(t, string(actionDelete)) {
		if ev.Outcome == "success" {
			deleted = append(deleted, ev.TargetKind+" "+ev.TargetID)
		}
	}
	if !reflect.DeepEqual(deleted, []string{targetKind + " " + shared}) {
		t.Errorf("deleted events = %v, want only the shared prompt", deleted)
	}
}

func TestAStoreFailureAnswersInternal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleEditor)
	id := e.create(ada, "kept", false)
	e.d.Exec(t, `ALTER TABLE saved_prompts RENAME TO saved_prompts_away`)
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/prompts"},
		{http.MethodGet, "/prompts?name=kept"},
		{http.MethodPost, "/prompts"},
		{http.MethodPatch, "/prompts/" + id},
		{http.MethodDelete, "/prompts/" + id},
	} {
		if code, body := e.do(ada, r.method, r.path, map[string]any{"name": "n", "body": "b"}); code != http.StatusInternalServerError || body["code"] != "internal" {
			t.Errorf("%s %s = %d %v", r.method, r.path, code, body)
		}
	}
	bad := auth.Principal{Kind: auth.KindUser, ID: "not-a-uuid", Role: auth.RoleEditor}
	for _, r := range []struct{ method, path string }{{http.MethodGet, "/prompts"}, {http.MethodPost, "/prompts"}, {http.MethodPatch, "/prompts/" + id}} {
		if code, _ := e.do(bad, r.method, r.path, map[string]any{"name": "n", "body": "b"}); code != http.StatusInternalServerError {
			t.Errorf("unparseable caller %s = %d", r.method, code)
		}
	}
}

func TestCanEditNeedsAnEditorUserWhoOwnsItOrAnAdminOfASharedOne(t *testing.T) {
	t.Parallel()
	owner := "u1"
	cases := []struct {
		p      auth.Principal
		shared bool
		want   bool
	}{
		{auth.Principal{Kind: auth.KindUser, ID: owner, Role: auth.RoleEditor}, false, true},
		{auth.Principal{Kind: auth.KindUser, ID: owner, Role: auth.RoleViewer}, false, false},
		{auth.Principal{Kind: auth.KindServiceAccount, ID: owner, Role: auth.RoleAdmin}, true, false},
		{auth.Principal{Kind: auth.KindUser, ID: "u2", Role: auth.RoleAdmin}, true, true},
		{auth.Principal{Kind: auth.KindUser, ID: "u2", Role: auth.RoleAdmin}, false, false},
		{auth.Principal{Kind: auth.KindUser, ID: "u2", Role: auth.RoleEditor}, true, false},
	}
	for i, tc := range cases {
		if got := CanEdit(tc.p, owner, tc.shared); got != tc.want {
			t.Errorf("case %d = %v", i, got)
		}
	}
	name, ok := NormalizeName(" a  b ")
	if !ok || name != "a b" {
		t.Errorf("NormalizeName = %q %v", name, ok)
	}
}
