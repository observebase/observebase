package folders

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders/foldertest"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type env struct {
	t      *testing.T
	d      *dbtest.Database
	access *Access
	h      *Handler
	engine *gin.Engine
	users  map[string]auth.Principal
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.New(t)
	e := &env{t: t, d: d, access: NewAccess(d.DB), users: map[string]auth.Principal{}}
	e.h = NewHandler(d.DB, e.access, e.access.logger)
	e.engine = gin.New()
	group := e.engine.Group("/api/v1", func(c *gin.Context) {
		if p, ok := e.users[c.GetHeader("X-As")]; ok {
			c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
		}
		c.Next()
	})
	e.h.Register(auth.NewRoutes(group))
	return e
}

func (e *env) user(name string, role auth.Role, groups ...string) auth.Principal {
	e.t.Helper()
	if groups == nil {
		groups = []string{}
	}
	id := scalar[string](e.t, e.d, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name, groups) VALUES ('test', $1, $2, $1, $4) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $3 FROM u) SELECT id::text FROM u`,
		name, strings.ToLower(name)+"@example.com", string(role), groups)
	p := auth.Principal{Kind: auth.KindUser, ID: id, Email: strings.ToLower(name) + "@example.com", Name: name, Role: role, Groups: groups}
	e.users[name] = p
	return p
}

func (e *env) key(name string, role auth.Role) auth.Principal {
	p := auth.Principal{Kind: auth.KindServiceAccount, ID: scalar[string](e.t, e.d, `SELECT gen_random_uuid()::text`), Name: name, Role: role}
	e.users[name] = p
	return p
}

func scalar[T any](t testing.TB, d *dbtest.Database, query string, args ...any) T {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), d.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var v T
	if err := conn.QueryRow(context.Background(), query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

func (e *env) general() pgtype.UUID {
	return uuidOf(e.t, scalar[string](e.t, e.d, `SELECT id::text FROM folders WHERE general`))
}

func (e *env) personalOf(p auth.Principal) pgtype.UUID {
	return uuidOf(e.t, scalar[string](e.t, e.d, `SELECT id::text FROM folders WHERE owner_id = $1`, p.ID))
}

func (e *env) dashboard(folder pgtype.UUID, title string) pgtype.UUID {
	e.t.Helper()
	return uuidOf(e.t, scalar[string](e.t, e.d, `INSERT INTO dashboards (workspace_id, title, folder_id, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 1, 'user', gen_random_uuid(), 'Seed', 'direct') RETURNING id::text`, title, folder))
}

func uuidOf(t testing.TB, s string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) do(as, method, target string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var raw []byte
	switch b := body.(type) {
	case nil:
	case string:
		raw = []byte(b)
	default:
		var err error
		if raw, err = json.Marshal(b); err != nil {
			e.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, target, bytes.NewReader(raw))
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t testing.TB, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

func wantBody(t testing.TB, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d: %s", rec.Code, status, rec.Body)
	}
	var got, want any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	if err := json.Unmarshal([]byte(body), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %s\nwant %s", rec.Body, body)
	}
}

func TestLevelForTakesTheHigherOfRoleAndGrant(t *testing.T) {
	t.Parallel()
	restricted := Facts{Restricted: true}
	cases := []struct {
		name  string
		role  auth.Role
		facts Facts
		want  Level
	}{
		{"open folder viewer", auth.RoleViewer, Facts{}, LevelView},
		{"open folder commenter", auth.RoleCommenter, Facts{}, LevelComment},
		{"open folder editor", auth.RoleEditor, Facts{}, LevelEdit},
		{"open folder admin", auth.RoleAdmin, Facts{}, LevelAdmin},
		{"unknown role", auth.Role("guest"), Facts{}, LevelNone},
		{"restricted without a grant", auth.RoleEditor, restricted, LevelNone},
		{"restricted with a view grant lifts nothing above the role", auth.RoleEditor, Facts{Restricted: true, Grants: []Level{LevelView}}, LevelEdit},
		{"a grant lifts a viewer", auth.RoleViewer, Facts{Restricted: true, Grants: []Level{LevelComment, LevelEdit}}, LevelEdit},
		{"a creator editor manages", auth.RoleEditor, Facts{Restricted: true, Creator: true}, LevelAdmin},
		{"a creator viewer still views", auth.RoleViewer, Facts{Restricted: true, Creator: true}, LevelView},
		{"admin sees restricted", auth.RoleAdmin, restricted, LevelAdmin},
		{"admins only hides it from an editor with a grant", auth.RoleEditor, Facts{AdminsOnly: true, Grants: []Level{LevelAdmin}}, LevelNone},
		{"admins only for an admin", auth.RoleAdmin, Facts{AdminsOnly: true}, LevelAdmin},
		{"personal owner viewer edits", auth.RoleViewer, Facts{Personal: true, Owner: true}, LevelEdit},
		{"personal folder of someone else, even for an admin", auth.RoleAdmin, Facts{Personal: true}, LevelNone},
		{"personal folder of someone else, edited by a superuser", auth.RoleSuperuser, Facts{Personal: true}, LevelEdit},
		{"admins-only folder for a superuser", auth.RoleSuperuser, Facts{AdminsOnly: true}, LevelAdmin},
		{"personal owner with no role", auth.Role(""), Facts{Personal: true, Owner: true}, LevelNone},
	}
	for _, c := range cases {
		if got := LevelFor(c.role, c.facts); got != c.want {
			t.Errorf("%s: LevelFor = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestLevelsAbilitiesAndActionsAgree(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"view", "comment", "edit", "admin"} {
		level, ok := ParseLevel(raw)
		if !ok || level.String() != raw || AbilitiesFor(level).Level() != level {
			t.Errorf("%s round-trips to %s", raw, level)
		}
	}
	if _, ok := ParseLevel("owner"); ok || LevelNone.String() != "none" || (Abilities{}).Level() != LevelNone {
		t.Error("an unknown level parses")
	}
	needs := map[Need]string{NeedView: "view", NeedComment: "comment", NeedEdit: "edit", NeedContent: "edit", NeedManage: "manage", NeedCreate: "edit"}
	for n, want := range needs {
		if n.Level() != want {
			t.Errorf("need %d level = %s", n, n.Level())
		}
		if !AbilitiesFor(LevelAdmin).Has(n) || (Abilities{}).Has(n) {
			t.Errorf("need %d is not decided by the abilities", n)
		}
	}
	if (Abilities{View: true}).Has(Need(99)) {
		t.Error("an unknown need is granted")
	}
	cases := []struct {
		folder Folder
		level  Level
		want   []Action
	}{
		{Folder{General: true}, LevelAdmin, []Action{ActionCreateIn, ActionMoveInto}},
		{Folder{}, LevelAdmin, Actions},
		{Folder{}, LevelEdit, []Action{ActionCreateIn, ActionMoveInto}},
		{Folder{}, LevelView, []Action{}},
		{Folder{Personal: true}, LevelEdit, []Action{ActionCreateIn}},
	}
	for _, c := range cases {
		if got := AllowedActions(c.folder, AbilitiesFor(c.level)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("AllowedActions(%+v, %s) = %v, want %v", c.folder, c.level, got, c.want)
		}
	}
	if got := OwnPersonalActions(auth.RoleViewer); !reflect.DeepEqual(got, []Action{ActionCreateIn}) {
		t.Errorf("own personal actions = %v", got)
	}
	if got := AdminsOnlyActions(auth.RoleEditor); len(got) != 0 {
		t.Errorf("an editor may act on an Admins-only folder: %v", got)
	}
	if got := AdminsOnlyActions(auth.RoleAdmin); !reflect.DeepEqual(got, Actions) {
		t.Errorf("admins only actions for an admin = %v", got)
	}
	if allows(Folder{}, AbilitiesFor(LevelAdmin), Action("paint")) {
		t.Error("an unknown action is allowed")
	}
}

func TestKindOfNamesEachFolderOnce(t *testing.T) {
	t.Parallel()
	cases := []struct {
		folder Folder
		audit  bool
		want   Kind
	}{
		{Folder{General: true}, true, KindGeneral},
		{Folder{Personal: true}, false, KindPersonal},
		{Folder{AdminsOnly: true, Restricted: true}, true, KindAudit},
		{Folder{AdminsOnly: true, Restricted: true}, false, KindAdminsOnly},
		{Folder{Restricted: true}, false, KindRestricted},
		{Folder{}, false, KindOpen},
	}
	for _, c := range cases {
		if got := KindOf(c.folder, c.audit); got != c.want {
			t.Errorf("KindOf(%+v, %v) = %s, want %s", c.folder, c.audit, got, c.want)
		}
	}
	if !Restricted(true, false) || !Restricted(false, true) || Restricted(false, false) {
		t.Error("Restricted does not turn listed and admins_only into restricted")
	}
	if len(Kinds.States) != 6 || len(Confinements.States) != 2 || len(ManagedByStates.States) != 4 {
		t.Error("a derived state list lost an entry")
	}
}

func TestManagedByNamesWhatWritesTheDashboard(t *testing.T) {
	t.Parallel()
	cases := []struct {
		access  DashboardAccess
		want    string
		warning string
	}{
		{DashboardAccess{Provisioned: true, FromFile: true}, "starter", ""},
		{DashboardAccess{FromFile: true, Applied: true}, "file", fileEditWarning},
		{DashboardAccess{Applied: true}, "apply", applyEditWarning},
		{DashboardAccess{}, "workspace", ""},
	}
	for _, c := range cases {
		m := c.access.ManagedBy()
		if m.String() != c.want || m.EditWarning() != c.warning {
			t.Errorf("%+v managed by %s, warning %q", c.access, m, m.EditWarning())
		}
	}
	starter := DashboardAccess{Provisioned: true, Abilities: AbilitiesFor(LevelEdit)}
	if starter.Shown().Edit || !starter.Shown().Comment || !starter.Refuses(NeedContent) || starter.Refuses(NeedEdit) {
		t.Errorf("a starter dashboard shows %+v", starter.Shown())
	}
}

func TestLevelsShowEachUserTheFoldersTheyMaySee(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	ed := e.user("Ed", auth.RoleEditor, "sre")
	vic := e.user("Vic", auth.RoleViewer)
	key := e.key("ci", auth.RoleEditor)
	root := e.user("Root", auth.RoleAdmin)
	root.Role = auth.RoleSuperuser
	open := foldertest.Open(t, e.d, "Open")
	sre := foldertest.Restricted(t, e.d, "SRE", "sre")
	vault := foldertest.AdminsOnly(t, e.d, "Vault")
	general := e.general()

	titles := func(p auth.Principal) []string {
		levels, err := e.access.Levels(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range levels.Folders() {
			out = append(out, f.Title+"="+levels.Of(f.ID).Level().String())
		}
		if len(levels.Visible()) != len(out) {
			t.Errorf("Visible and Folders disagree for %s", p.Name)
		}
		return out
	}
	want := map[string][]string{
		"Ada": {"My Dashboards=edit", "Open=admin", "SRE=admin", "Vault=admin", "General=admin"},
		"Ed":  {"My Dashboards=edit", "Open=edit", "SRE=edit", "General=edit"},
		"Vic": {"My Dashboards=edit", "Open=view", "General=view"},
		"ci":  {"Open=edit", "General=edit"},
	}
	seen := titles(root)
	if len(seen) != 8 || seen[0] != "My Dashboards=edit" || !reflect.DeepEqual(seen[4:], []string{"Open=admin", "SRE=admin", "Vault=admin", "General=admin"}) {
		t.Errorf("a Superuser sees %v, want their own My Dashboards, then everyone else's, then the shared folders", seen)
	}
	others := slices.Sorted(slices.Values(seen[1:4]))
	if !reflect.DeepEqual(others, []string{"My Dashboards - Ada=edit", "My Dashboards - Ed=edit", "My Dashboards - Vic=edit"}) {
		t.Errorf("a Superuser sees other people's My Dashboards as %v", others)
	}
	for _, p := range []auth.Principal{ada, ed, vic, key} {
		if got := titles(p); !reflect.DeepEqual(got, want[p.Name]) {
			t.Errorf("%s sees %v, want %v", p.Name, got, want[p.Name])
		}
	}
	levels, err := e.access.Levels(t.Context(), vic)
	if err != nil {
		t.Fatal(err)
	}
	if levels.General() != AbilitiesFor(LevelView) || !levels.CanCreate() || levels.Of(sre) != (Abilities{}) || levels.Of(open) != AbilitiesFor(LevelView) {
		t.Errorf("Vic's levels: general %+v, sre %+v", levels.General(), levels.Of(sre))
	}
	if (Levels{}).General() != (Abilities{}) || (Levels{}).CanCreate() {
		t.Error("no folders still grant something")
	}
	if _, err := e.access.Levels(t.Context(), auth.Principal{ID: "nope", Role: auth.RoleAdmin}); !errors.Is(err, ErrForbidden) {
		t.Errorf("a principal without a UUID: %v", err)
	}

	withheld := datasource.WithAccess(t.Context(), datasource.Access{By: ada, Audience: datasource.AudienceEveryone})
	hidden, err := e.access.Levels(withheld, ada)
	if err != nil {
		t.Fatal(err)
	}
	if hidden.Of(vault) != (Abilities{}) || !hidden.Of(general).Manage {
		t.Errorf("a read for everyone still reaches the Admins-only folder: %+v", hidden.Of(vault))
	}
	other, err := e.access.Levels(withheld, ed)
	if err != nil || len(other.Visible()) != 4 {
		t.Errorf("a read by Ada withholds folders from Ed: %v %v", other.Folders(), err)
	}

	scoped, err := e.access.Levels(WithScope(t.Context(), []pgtype.UUID{open}), ed)
	if err != nil || len(scoped.Visible()) != 1 || scoped.Of(open) == (Abilities{}) {
		t.Errorf("a folder scope of one folder leaves %v for Ed: %v", scoped.Folders(), err)
	}

	audience, err := AudienceOf(vic, levels)
	if err != nil || audience.Admin || audience.ReaderKind != "user" || audience.ReaderID.String() != vic.ID || len(audience.Folders) != 3 {
		t.Errorf("audience = %+v, %v", audience, err)
	}
	if _, err := AudienceOf(auth.Principal{ID: "x"}, levels); !errors.Is(err, ErrForbidden) {
		t.Errorf("an audience without a reader id: %v", err)
	}
}

func TestReadingInAFolderNarrowsTheDatasourceAudience(t *testing.T) {
	t.Parallel()
	ada := auth.Principal{Kind: auth.KindUser, ID: "a", Role: auth.RoleAdmin}
	ctx := datasource.WithAccess(context.Background(), datasource.Access{By: ada, Audience: datasource.AudienceAdmins})
	if got, _ := datasource.AccessFrom(ReadingIn(ctx, Folder{})); got.Audience != datasource.AudienceEveryone || got.By.ID != "a" {
		t.Errorf("reading in a shared folder keeps audience %q", got.Audience)
	}
	if got, _ := datasource.AccessFrom(ReadingIn(ctx, Folder{AdminsOnly: true})); got.Audience != datasource.AudienceAdmins {
		t.Errorf("reading in an Admins-only folder narrows to %q", got.Audience)
	}
	if ReadingIn(context.Background(), Folder{}) != context.Background() {
		t.Error("a context without access changed")
	}
	Read(context.Background(), Folder{AdminsOnly: true})
	Read(ctx, Folder{})
}

func TestTheDashboardMiddlewareHidesWhatTheCallerCannotSee(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.user("Owen", auth.RoleViewer)
	e.user("Ada", auth.RoleAdmin)
	e.user("Vic", auth.RoleViewer)
	e.key("ci", auth.RoleAdmin)
	general := e.dashboard(e.general(), "Shared")
	private := e.dashboard(e.personalOf(owner), "Mine")
	starter := e.dashboard(e.general(), "Starter")
	e.d.Exec(t, `UPDATE dashboards SET created_via = 'starter' WHERE id = $1`, starter)
	unknown := "0190a000-0000-7000-8000-00000000abcd"

	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		if p, ok := e.users[c.GetHeader("X-As")]; ok {
			c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
		}
	})
	for path, need := range map[string]Need{"/view/:id": NeedView, "/edit/:id": NeedEdit, "/content/:id": NeedContent} {
		engine.GET(path, e.access.RequireDashboard(need), func(c *gin.Context) {
			d := DashboardFrom(c)
			c.JSON(http.StatusOK, gin.H{"folder": d.Folder.Title, "level": d.Abilities.Level().String(), "managed_by": d.ManagedBy().String()})
		})
	}
	engine.GET("/create", e.access.RequireCreate(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	get := func(as, target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("X-As", as)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}
	notFound := `{"error":"dashboard not found","code":"not_found"}`
	wantBody(t, get("Ada", "/view/"+private.String()), 404, notFound)
	wantBody(t, get("Vic", "/view/"+unknown), 404, notFound)
	wantBody(t, get("Owen", "/edit/"+private.String()), 200, `{"folder":"My Dashboards","level":"edit","managed_by":"workspace"}`)
	wantBody(t, get("Vic", "/view/"+general.String()), 200, `{"folder":"General","level":"view","managed_by":"workspace"}`)
	wantBody(t, get("Vic", "/edit/"+general.String()), 403, `{"error":"your role does not allow this","code":"forbidden_role","needed_access":"edit","folder_title":"General"}`)
	wantBody(t, get("Ada", "/content/"+starter.String()), 409, `{"error":"`+ErrProvisioned.Error()+`","code":"provisioned"}`)
	wantBody(t, get("Ada", "/edit/"+starter.String()), 200, `{"folder":"General","level":"admin","managed_by":"starter"}`)
	wantBody(t, get("Ada", "/view/nope"), 400, `{"error":"id must be a UUID","code":"invalid_request"}`)
	wantBody(t, get("nobody", "/view/"+general.String()), 403, `{"error":"your role does not allow this","code":"forbidden_role"}`)
	if rec := get("Vic", "/create"); rec.Code != http.StatusNoContent {
		t.Errorf("a viewer with a personal folder cannot create: %d", rec.Code)
	}
	e.key("viewer-key", auth.RoleViewer)
	wantBody(t, get("viewer-key", "/create"), 403, `{"error":"your role does not allow this","code":"forbidden_role"}`)
	wantBody(t, get("nobody", "/create"), 403, `{"error":"your role does not allow this","code":"forbidden_role"}`)

	e.d.Exec(t, `ALTER TABLE dashboards RENAME TO dashboards_gone`)
	e.d.Exec(t, `ALTER VIEW live_dashboards RENAME TO live_dashboards_gone`)
	wantBody(t, get("Vic", "/view/"+general.String()), 500, `{"error":"internal error","code":"internal"}`)
	e.d.Exec(t, `ALTER TABLE folders RENAME TO folders_gone`)
	wantBody(t, get("Vic", "/create"), 500, `{"error":"internal error","code":"internal"}`)
}

func TestTheFolderListDescribesEachVisibleFolder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	e.user("Vic", auth.RoleViewer, "ops")
	grace := e.user("Grace", auth.RoleViewer)
	ops := foldertest.Restricted(t, e.d, "Ops", "ops")
	e.d.Exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, user_id, level) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'edit')`, ops, grace.ID)
	audit := foldertest.AdminsOnlyMadeBy(t, e.d, "Audit", ada)
	e.d.Exec(t, `INSERT INTO workspace_settings (workspace_id, key, value) VALUES ('00000000-0000-0000-0000-000000000001', 'starter_import', $1)`, `{"folder_id": "`+audit.String()+`", "imported_at": "2026-01-01T00:00:00Z"}`)
	e.dashboard(ops, "One")
	e.dashboard(ops, "Two")

	rec := e.do("Ada", http.MethodGet, "/api/v1/folders", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") == "" {
		t.Fatalf("list: %d %v", rec.Code, rec.Header())
	}
	list := decode[struct{ Folders []folderJSON }](t, rec).Folders
	if len(list) != 4 {
		t.Fatalf("Ada sees %d folders: %+v", len(list), list)
	}
	byTitle := map[string]folderJSON{}
	for _, f := range list {
		byTitle[f.Title] = f
	}
	if f := byTitle["Ops"]; f.Kind != KindRestricted || !f.Restricted || f.DashboardCount != 2 || f.GranteeCount != 2 ||
		!reflect.DeepEqual(f.Grantees, []string{"Grace", "ops"}) || f.Level != "admin" || f.CreatedBy != nil || !reflect.DeepEqual(f.AllowedActions, Actions) {
		t.Errorf("Ops = %+v", f)
	}
	if f := byTitle["Audit"]; f.Kind != KindAudit || !f.Audit || !f.AdminsOnly || f.CreatedBy == nil || f.CreatedBy.Name != "Ada" || f.CreatedBy.ID != ada.ID || f.Grantees == nil {
		t.Errorf("Audit = %+v", f)
	}
	if f := byTitle["General"]; f.Kind != KindGeneral || !reflect.DeepEqual(f.AllowedActions, []Action{ActionCreateIn, ActionMoveInto}) || f.Permissions != (Permissions{Comment: true, Edit: true, Manage: true, Create: true}) {
		t.Errorf("General = %+v", f)
	}
	if f := byTitle["My Dashboards"]; f.Kind != KindPersonal || f.Level != "edit" {
		t.Errorf("My Dashboards = %+v", f)
	}
	again := httptest.NewRequest(http.MethodGet, "/api/v1/folders", nil)
	again.Header.Set("X-As", "Ada")
	again.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	notModified := httptest.NewRecorder()
	e.engine.ServeHTTP(notModified, again)
	if notModified.Code != http.StatusNotModified {
		t.Errorf("an unchanged list answers %d", notModified.Code)
	}

	vic := decode[struct{ Folders []folderJSON }](t, e.do("Vic", http.MethodGet, "/api/v1/folders", nil)).Folders
	if len(vic) != 3 || vic[1].Title != "Ops" || vic[1].Level != "view" || len(vic[1].AllowedActions) != 0 {
		t.Errorf("Vic sees %+v", vic)
	}
	wantBody(t, e.do("nobody", http.MethodGet, "/api/v1/folders", nil), 403, `{"error":"your role does not allow this","code":"forbidden_role","needed_role":"viewer"}`)
	e.users["broken"] = auth.Principal{Kind: auth.KindUser, ID: "not-a-uuid", Role: auth.RoleViewer}
	wantBody(t, e.do("broken", http.MethodGet, "/api/v1/folders", nil), 403, `{"error":"your role does not allow this","code":"forbidden_role"}`)
}

func TestAFailedReadOfTheFoldersAnswersWithoutItsCause(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ada", auth.RoleAdmin)
	ops := foldertest.Open(t, e.d, "Ops")
	e.d.Exec(t, `ALTER TABLE folder_permissions RENAME TO moved`)
	for _, path := range []string{"/api/v1/folders", "/api/v1/folders/" + ops.String() + "/permissions"} {
		wantBody(t, e.do("Ada", http.MethodGet, path, nil), http.StatusInternalServerError, `{"error":"internal error","code":"internal"}`)
	}
}

func TestAHiddenFolderAnswersTheSame404AsAnUnknownOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ed", auth.RoleEditor)
	owner := e.user("Owen", auth.RoleEditor)
	hidden := foldertest.Restricted(t, e.d, "Hidden", "nobody")
	notFound := `{"error":"folder not found","code":"not_found"}`
	for _, target := range []string{hidden.String(), e.personalOf(owner).String(), "0190a000-0000-7000-8000-00000000abcd"} {
		wantBody(t, e.do("Ed", http.MethodGet, "/api/v1/folders/"+target, nil), 404, notFound)
		wantBody(t, e.do("Ed", http.MethodGet, "/api/v1/folders/"+target+"/permissions", nil), 404, notFound)
		wantBody(t, e.do("Ed", http.MethodPatch, "/api/v1/folders/"+target, titleBody{Title: "x"}), 404, notFound)
	}
	wantBody(t, e.do("Ed", http.MethodGet, "/api/v1/folders/zzz", nil), 400, `{"error":"id must be a UUID","code":"invalid_request"}`)
	e.users["broken"] = auth.Principal{Kind: auth.KindUser, ID: "x", Role: auth.RoleViewer}
	wantBody(t, e.do("broken", http.MethodGet, "/api/v1/folders/"+hidden.String(), nil), 403, `{"error":"your role does not allow this","code":"forbidden_role"}`)
	e.d.Exec(t, `ALTER TABLE folder_permissions RENAME TO gone`)
	wantBody(t, e.do("Ed", http.MethodGet, "/api/v1/folders/"+hidden.String(), nil), 500, `{"error":"internal error","code":"internal"}`)
}

func TestCreatingAndRenamingAFolderRecordsEachChange(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	e.user("Eve", auth.RoleEditor)
	e.user("Vic", auth.RoleViewer)
	e.user("Ada", auth.RoleAdmin)

	rec := e.do("Ed", http.MethodPost, "/api/v1/folders", titleBody{Title: "  Payments  "})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	created := decode[folderJSON](t, rec)
	if rec.Header().Get("Location") != "/api/v1/folders/"+created.ID || created.Title != "Payments" || created.Kind != KindOpen ||
		created.Level != "admin" || created.CreatedBy == nil || *created.CreatedBy != (creatorJSON{Kind: "user", ID: ed.ID, Name: "Ed"}) {
		t.Errorf("created = %+v, location %q", created, rec.Header().Get("Location"))
	}
	conflict := `{"error":"a folder with that name already exists","code":"folder_exists"}`
	for _, title := range []string{"payments", "General", "my dashboards"} {
		wantBody(t, e.do("Ed", http.MethodPost, "/api/v1/folders", titleBody{Title: title}), 409, conflict)
	}
	wantBody(t, e.do("Ed", http.MethodPost, "/api/v1/folders", titleBody{Title: " "}), 400, `{"error":"title must not be empty; enter 1 to 100 characters","code":"invalid_request","reason":"text_empty"}`)
	wantBody(t, e.do("Vic", http.MethodPost, "/api/v1/folders", titleBody{Title: "Mine"}), 403, `{"error":"your role does not allow this","code":"forbidden_role","needed_role":"editor"}`)

	path := "/api/v1/folders/" + created.ID
	wantBody(t, e.do("Eve", http.MethodPatch, path, titleBody{Title: "Billing"}), 403, `{"error":"your role does not allow this","code":"forbidden_role","needed_access":"manage","folder_title":"Payments"}`)
	rec = e.do("Ed", http.MethodPatch, path, titleBody{Title: "Billing"})
	if rec.Code != http.StatusOK || decode[folderJSON](t, rec).Title != "Billing" {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("Ed", http.MethodPatch, path, titleBody{Title: "Billing"}); rec.Code != http.StatusOK {
		t.Fatalf("an unchanged rename: %d %s", rec.Code, rec.Body)
	}
	e.do("Ed", http.MethodPost, "/api/v1/folders", titleBody{Title: "Taken"})
	wantBody(t, e.do("Ed", http.MethodPatch, path, titleBody{Title: "TAKEN"}), 409, conflict)
	wantBody(t, e.do("Ed", http.MethodPatch, path, titleBody{Title: ""}), 400, `{"error":"title must not be empty; enter 1 to 100 characters","code":"invalid_request","reason":"text_empty"}`)
	wantBody(t, e.do("Ada", http.MethodPatch, "/api/v1/folders/"+e.general().String(), titleBody{Title: "Everyone"}), 409,
		`{"error":"the General folder cannot be renamed","code":"general_folder","allowed_actions":["create_in","move_into"]}`)
	wantBody(t, e.do("Ed", http.MethodPatch, "/api/v1/folders/"+e.personalOf(ed).String(), titleBody{Title: "Mine"}), 403,
		`{"error":"your role does not allow this","code":"forbidden_role","needed_access":"manage","folder_title":"My Dashboards"}`)

	creates := e.d.AuditEvents(t, "folder.create")
	renames := e.d.AuditEvents(t, "folder.rename")
	if len(creates) != 2 || creates[0].TargetID != created.ID || creates[0].TargetKind != "folder" {
		t.Errorf("folder.create events = %+v", creates)
	}
	if len(renames) != 2 || renames[0].Data["from_title"] != "Payments" || renames[0].Data["title"] != "Billing" || renames[0].Reason != "" || renames[1].Reason != "no_change" {
		t.Errorf("folder.rename events = %+v", renames)
	}
}

func TestCreateAndRenameRefuseWhatTheCallerMayNotDo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	vic := e.user("Vic", auth.RoleViewer)
	ed := e.user("Ed", auth.RoleEditor)
	ctx := t.Context()
	if _, _, err := e.access.CreateFolder(ctx, vic, "Mine"); !errors.Is(err, ErrForbidden) {
		t.Errorf("a viewer creates a folder: %v", err)
	}
	if _, _, err := e.access.CreateFolder(ctx, auth.Principal{ID: "x", Role: auth.RoleEditor}, "Mine"); !errors.Is(err, ErrForbidden) {
		t.Errorf("an editor without an id creates a folder: %v", err)
	}
	if _, _, err := e.access.RenameFolder(ctx, ada, e.general(), "Everyone"); !errors.Is(err, ErrGeneralFolder) {
		t.Errorf("General renamed: %v", err)
	}
	vault, err := e.access.CreateAdminsOnlyFolder(ctx, ada, "Vault")
	if err != nil {
		t.Fatal(err)
	}
	folder, _, err := e.access.Folder(ctx, ada, vault)
	if err != nil || !folder.AdminsOnly || !folder.Restricted {
		t.Errorf("Admins-only folder = %+v, %v", folder, err)
	}
	if _, err := e.access.CreateAdminsOnlyFolder(ctx, ada, "vault"); !errors.Is(err, ErrFolderExists) {
		t.Errorf("a duplicate Admins-only folder: %v", err)
	}
	if _, err := e.access.CreateAdminsOnlyFolder(ctx, ed, "Mine"); !errors.Is(err, ErrForbidden) {
		t.Errorf("an editor makes an Admins-only folder: %v", err)
	}
	var invalid *InvalidTitleError
	if _, err := e.access.CreateAdminsOnlyFolder(ctx, ada, "\x00"); !errors.As(err, &invalid) || invalid.Unwrap() == nil {
		t.Errorf("an invalid title: %v", err)
	}
	if _, err := e.access.CreateAdminsOnlyFolder(ctx, auth.Principal{ID: "x", Role: auth.RoleAdmin}, "Other"); !errors.Is(err, ErrForbidden) {
		t.Errorf("an admin without an id: %v", err)
	}
	if _, _, err := e.access.RenameFolder(ctx, ed, vault, "Open"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an editor renames an Admins-only folder: %v", err)
	}
	if _, _, err := e.access.RenameFolder(ctx, ed, e.personalOf(ed), "Mine"); !errors.Is(err, ErrForbidden) {
		t.Errorf("an owner renames their personal folder: %v", err)
	}
	if got, err := CleanTitle("  Ops "); err != nil || got != "Ops" {
		t.Errorf("CleanTitle = %q, %v", got, err)
	}
}

func TestDeletingAFolderNeedsItEmptyAndNeverTakesGeneral(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ada", auth.RoleAdmin)
	e.user("Ed", auth.RoleEditor)
	empty := foldertest.Open(t, e.d, "Empty")
	full := foldertest.Open(t, e.d, "Full")
	e.dashboard(full, "Kept")

	wantBody(t, e.do("Ada", http.MethodDelete, "/api/v1/folders/"+e.general().String(), nil), 409,
		`{"error":"the General folder cannot be deleted","code":"general_folder","allowed_actions":["create_in","move_into"]}`)
	notEmpty := `{"error":"move or delete the dashboards, answers, saved searches and observations in this folder first, and empty them from the trash","code":"folder_not_empty"}`
	wantBody(t, e.do("Ada", http.MethodDelete, "/api/v1/folders/"+full.String(), nil), 409, notEmpty)
	wantBody(t, e.do("Ed", http.MethodDelete, "/api/v1/folders/"+empty.String(), nil), 403,
		`{"error":"your role does not allow this","code":"forbidden_role","needed_access":"manage","folder_title":"Empty"}`)
	if rec := e.do("Ada", http.MethodDelete, "/api/v1/folders/"+empty.String(), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if n := scalar[int](t, e.d, `SELECT count(*)::int FROM folders WHERE id = $1`, empty); n != 0 {
		t.Error("the folder is still there")
	}
	if events := e.d.AuditEvents(t, "folder.delete"); len(events) != 1 || events[0].TargetID != empty.String() {
		t.Errorf("folder.delete events = %+v", events)
	}

	h := &Handler{db: e.d.DB, access: e.access, logger: e.access.logger}
	if n, err := h.deleteEmpty(t.Context(), empty); n != 0 || err != nil {
		t.Errorf("deleting a folder that is gone = %d, %v", n, err)
	}
	gone := func(id pgtype.UUID) int {
		engine := gin.New()
		engine.DELETE("/:id", func(c *gin.Context) { h.refuseUndeleted(c, id) })
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/x", nil))
		return rec.Code
	}
	if gone(full) != http.StatusConflict || gone(empty) != http.StatusNotFound {
		t.Error("an undeleted folder is not explained by what it holds")
	}
}

func TestSettingPermissionsReplacesTheListAndRecordsTheChange(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	grace := e.user("Grace", auth.RoleViewer, "sre")
	e.user("Ed", auth.RoleEditor, "sre")
	e.user("Vic", auth.RoleViewer)
	ops := foldertest.Open(t, e.d, "Ops")
	path := "/api/v1/folders/" + ops.String() + "/permissions"

	var settled []pgtype.UUID
	e.h.SettleSharingWith(func(_ context.Context, _ *dbsqlc.Queries, by auth.Principal, folderID pgtype.UUID) error {
		if by.ID != ada.ID {
			t.Errorf("settled by %s", by.Name)
		}
		settled = append(settled, folderID)
		return nil
	})
	rec := e.do("Ada", http.MethodPut, path, map[string]any{"entries": []map[string]any{
		{"user_id": grace.ID, "level": "edit"},
		{"group": "sre", "level": "view"},
		{"email": "VIC@example.com", "level": "comment"},
	}})
	if rec.Code != http.StatusOK {
		t.Fatalf("set: %d %s", rec.Code, rec.Body)
	}
	got := decode[folderPermissionsJSON](t, rec)
	if !got.Restricted || got.AdminsOnly || len(got.Entries) != 3 {
		t.Fatalf("permissions = %+v", got)
	}
	if u := got.Entries[0]; u.Kind != "user" || u.User.Name != "Grace" || u.User.Role != "viewer" || u.Level != "edit" {
		t.Errorf("first entry = %+v %+v", u, u.User)
	}
	if g := got.Entries[2]; g.Kind != "group" || *g.Group != "sre" || *g.MemberCount != 2 || g.User != nil {
		t.Errorf("group entry = %+v", g)
	}
	if len(settled) != 1 || settled[0] != ops {
		t.Errorf("settled = %v", settled)
	}
	read := decode[folderPermissionsJSON](t, e.do("Grace", http.MethodGet, path, nil))
	if !reflect.DeepEqual(read, got) {
		t.Errorf("read %+v, set %+v", read, got)
	}
	wantBody(t, e.do("Vic", http.MethodPut, path, map[string]any{"entries": []any{}}), 403,
		`{"error":"your role does not allow this","code":"forbidden_role","needed_access":"manage","folder_title":"Ops"}`)

	if rec := e.do("Ada", http.MethodPut, path, map[string]any{"entries": []map[string]any{{"user_id": grace.ID, "level": "view"}}}); rec.Code != http.StatusOK {
		t.Fatalf("narrow: %d %s", rec.Code, rec.Body)
	}
	events := e.d.AuditEvents(t, "folder.permissions_change")
	if len(events) != 2 {
		t.Fatalf("events = %+v", events)
	}
	second := events[1].Data
	if second["count_before"] != 3.0 || second["count_after"] != 1.0 || len(second["removed"].([]any)) != 2 || len(second["changed"].([]any)) != 1 || second["truncated"] != false {
		t.Errorf("second change = %v", second)
	}
	if changed := second["changed"].([]any)[0].(map[string]any); changed["from_level"] != "edit" || changed["level"] != "view" || changed["name"] != "Grace" {
		t.Errorf("changed grant = %v", changed)
	}
	if rec := e.do("Ada", http.MethodPut, path, map[string]any{"entries": []map[string]any{{"user_id": grace.ID, "level": "view"}}}); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	if events := e.d.AuditEvents(t, "folder.permissions_change"); events[2].Reason != "no_change" {
		t.Errorf("an unchanged list is recorded as %q", events[2].Reason)
	}

	open := decode[folderPermissionsJSON](t, e.do("Ada", http.MethodPut, path, map[string]any{"entries": []any{}}))
	if open.Restricted || len(open.Entries) != 0 || open.Entries == nil {
		t.Errorf("cleared permissions = %+v", open)
	}
}

func TestSettingPermissionsRefusesABadList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ada", auth.RoleAdmin)
	ed := e.user("Ed", auth.RoleEditor)
	e.user("Twin", auth.RoleViewer)
	e.d.Exec(t, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('other', 'twin', 'twin@example.com', 'Twin Two') RETURNING id) INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, 'editor' FROM u`)
	ops := foldertest.Open(t, e.d, "Ops")
	path := "/api/v1/folders/" + ops.String() + "/permissions"
	entries := func(list ...map[string]any) map[string]any { return map[string]any{"entries": list} }
	tooMany := make([]map[string]any, 51)
	for i := range tooMany {
		tooMany[i] = map[string]any{"group": "g" + strings.Repeat("x", i), "level": "view"}
	}
	cases := []struct {
		body   any
		status int
		want   string
	}{
		{map[string]any{}, 400, `{"error":"entries is required","code":"invalid_request"}`},
		{entries(tooMany...), 400, `{"error":"at most 50 entries are allowed","code":"invalid_request"}`},
		{entries(map[string]any{"group": "g", "level": "owner"}), 400, `{"error":"level must be view, comment, edit or admin","code":"invalid_request"}`},
		{entries(map[string]any{"group": "g", "email": "a@b", "level": "view"}), 400, `{"error":"each entry needs exactly one of user_id, email, group and team_id","code":"invalid_request"}`},
		{entries(map[string]any{"user_id": "x", "level": "view"}), 400, `{"error":"user_id must be a UUID","code":"invalid_request"}`},
		{entries(map[string]any{"user_id": ed.ID, "level": "view"}, map[string]any{"user_id": ed.ID, "level": "edit"}), 400, `{"error":"a user can appear only once","code":"invalid_request"}`},
		{entries(map[string]any{"email": " ", "level": "view"}), 400, `{"error":"email must be a valid address","code":"invalid_request"}`},
		{entries(map[string]any{"email": "a@b", "level": "view"}, map[string]any{"email": "A@B", "level": "view"}), 400, `{"error":"a user can appear only once","code":"invalid_request"}`},
		{entries(map[string]any{"group": "", "level": "view"}), 400, `{"error":"group must be 1 to 256 bytes with no control characters","code":"invalid_request"}`},
		{entries(map[string]any{"group": "g", "level": "view"}, map[string]any{"group": "g", "level": "edit"}), 400, `{"error":"a group can appear only once","code":"invalid_request"}`},
		{entries(map[string]any{"user_id": ed.ID, "level": "view"}, map[string]any{"email": "ed@example.com", "level": "edit"}), 400, `{"error":"a user can appear only once","code":"invalid_request"}`},
		{entries(map[string]any{"email": "ghost@example.com", "level": "view"}), 422, `{"error":"no signed-in user matches that entry","code":"unknown_user","email":"ghost@example.com"}`},
		{entries(map[string]any{"email": "twin@example.com", "level": "view"}), 422, `{"error":"more than one user has that email address","code":"unknown_user","email":"twin@example.com"}`},
		{entries(map[string]any{"user_id": "0190a000-0000-7000-8000-00000000abcd", "level": "view"}), 422, `{"error":"no signed-in user matches that entry","code":"unknown_user"}`},
		{map[string]any{"entries": []map[string]any{{"group": "g", "level": "view"}}, "admins_only": true}, 422, `{"error":"a folder only Admins can read has no entries; send admins_only with an empty list","code":"invalid_request"}`},
		{`{"entries":`, 400, ""},
	}
	for _, c := range cases {
		rec := e.do("Ada", http.MethodPut, path, c.body)
		if c.want == "" {
			if rec.Code != c.status {
				t.Errorf("%v answers %d", c.body, rec.Code)
			}
			continue
		}
		wantBody(t, rec, c.status, c.want)
	}
	wantBody(t, e.do("Ada", http.MethodPut, "/api/v1/folders/"+e.general().String()+"/permissions", map[string]any{"entries": []any{}}), 409,
		`{"error":"the General folder is open to everyone and cannot be restricted","code":"general_folder","allowed_actions":["create_in","move_into"]}`)
	if n := scalar[int](t, e.d, `SELECT count(*)::int FROM folder_permissions`); n != 0 {
		t.Errorf("a refused list wrote %d rows", n)
	}
}

func TestOnlyAnAdminMakesAFolderAdminsOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ada", auth.RoleAdmin)
	e.user("Ed", auth.RoleEditor)
	mine := decode[folderJSON](t, e.do("Ed", http.MethodPost, "/api/v1/folders", titleBody{Title: "Mine"}))
	path := "/api/v1/folders/" + mine.ID + "/permissions"
	wantBody(t, e.do("Ed", http.MethodPut, path, map[string]any{"entries": []any{}, "admins_only": true}), 403,
		`{"error":"only an Admin can make a folder only Admins can read","code":"forbidden"}`)

	var opened []string
	e.h.GuardOpeningWith(func(_ context.Context, _ *dbsqlc.Queries, f dbsqlc.Folder) error {
		opened = append(opened, f.Title)
		if len(opened) == 2 {
			return RestrictedOpening([]ContentItem{{Kind: ContentDashboard, ID: "d1", Title: "Secrets", FolderID: mine.ID, FolderTitle: "Mine"}}, 0, "audit")
		}
		return nil
	})
	got := decode[folderPermissionsJSON](t, e.do("Ada", http.MethodPut, path, map[string]any{"entries": []any{}, "admins_only": true}))
	if !got.AdminsOnly || !got.Restricted {
		t.Errorf("admins only = %+v", got)
	}
	wantBody(t, e.do("Ed", http.MethodGet, "/api/v1/folders/"+mine.ID, nil), 404, `{"error":"folder not found","code":"not_found"}`)
	if rec := e.do("Ada", http.MethodPut, path, map[string]any{"entries": []any{}, "admins_only": true}); rec.Code != http.StatusOK || len(opened) != 0 {
		t.Errorf("staying Admins only: %d, opened %v", rec.Code, opened)
	}
	if rec := e.do("Ada", http.MethodPut, path, map[string]any{"entries": []any{}}); rec.Code != http.StatusOK {
		t.Fatalf("opening: %d %s", rec.Code, rec.Body)
	}
	e.do("Ada", http.MethodPut, path, map[string]any{"entries": []any{}, "admins_only": true})
	wantBody(t, e.do("Ada", http.MethodPut, path, map[string]any{"entries": []any{}}), 409,
		`{"error":"the dashboard \"Secrets\" in this folder reads the datasource \"audit\", which only Admins can query; move it to another folder only Admins can read before you share this one","code":"restricted_content","datasource":"audit","items":[{"kind":"dashboard","id":"d1","title":"Secrets","folder_id":"`+mine.ID+`","folder_title":"Mine"}],"unlisted":0}`)

	shared := decode[folderJSON](t, e.do("Ada", http.MethodPost, "/api/v1/folders", titleBody{Title: "Shared"}))
	dash := e.dashboard(uuidOf(t, shared.ID), "Linked")
	e.d.Exec(t, `INSERT INTO public_links (workspace_id, dashboard_id, token_hash, display_prefix, variables, created_by_kind, created_by_id) VALUES ('00000000-0000-0000-0000-000000000001', $1, sha256('x'), 'abc', 'frozen', 'user', gen_random_uuid())`, dash)
	wantBody(t, e.do("Ada", http.MethodPut, "/api/v1/folders/"+shared.ID+"/permissions", map[string]any{"entries": []any{}, "admins_only": true}), 409,
		`{"error":"`+ErrLinkedFolder.Error()+`","code":"admins_only_folder","allowed_actions":["create_in","move_into","rename","set_permissions","delete"]}`)
}

func TestCreationFolderPicksTheRequestedThenPersonalThenGeneral(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	vic := e.user("Vic", auth.RoleViewer)
	ed := e.user("Ed", auth.RoleEditor)
	viewerKey := e.key("viewer-key", auth.RoleViewer)
	editorKey := e.key("editor-key", auth.RoleEditor)
	open := foldertest.Open(t, e.d, "Open")
	hidden := foldertest.Restricted(t, e.d, "Hidden", "nobody")
	ctx := t.Context()
	cases := []struct {
		who       auth.Principal
		requested pgtype.UUID
		want      string
		err       error
	}{
		{vic, pgtype.UUID{}, "My Dashboards", nil},
		{editorKey, pgtype.UUID{}, "General", nil},
		{viewerKey, pgtype.UUID{}, "", ErrForbidden},
		{ed, open, "Open", nil},
		{vic, open, "", ErrForbidden},
		{ed, hidden, "", ErrNotFound},
		{auth.Principal{ID: "x"}, pgtype.UUID{}, "", ErrForbidden},
	}
	for _, c := range cases {
		folder, err := e.access.CreationFolder(ctx, c.who, c.requested)
		if !errors.Is(err, c.err) || folder.Title != c.want {
			t.Errorf("%s in %v: %q, %v", c.who.Name, c.requested, folder.Title, err)
		}
	}
}

func TestAnImportGoesToItsNamedFolderWhenTheCallerMayCreateThere(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	vic := e.user("Vic", auth.RoleViewer)
	foldertest.Open(t, e.d, "Shared")
	foldertest.Restricted(t, e.d, "Hidden", "nobody")
	ctx := t.Context()
	cases := []struct {
		who     auth.Principal
		title   string
		folder  string
		created bool
		note    string
	}{
		{ed, "", "My Dashboards", false, ""},
		{ed, "general", "My Dashboards", false, ""},
		{ed, "shared", "Shared", false, ""},
		{ed, "Brand New", "Brand New", true, ""},
		{ed, "Hidden", "My Dashboards", false, `Folder "Hidden" is not available to you, so the dashboard went to "My Dashboards".`},
		{vic, "Shared", "My Dashboards", false, `Folder "Shared" is not available to you, so the dashboard went to "My Dashboards".`},
		{vic, "Elsewhere", "My Dashboards", false, `Folder "Elsewhere" is not available to you, so the dashboard went to "My Dashboards".`},
	}
	for _, c := range cases {
		got, err := e.access.ForImport(ctx, c.who, c.title)
		if err != nil || got.Folder.Title != c.folder || got.Created != c.created || got.Note != c.note {
			t.Errorf("%s imports into %q: %+v, %v", c.who.Name, c.title, got, err)
		}
	}
	if _, err := e.access.ForImport(ctx, auth.Principal{ID: "x", Role: auth.RoleEditor}, "Any"); !errors.Is(err, ErrForbidden) {
		t.Errorf("an import without a principal id: %v", err)
	}
	key := e.key("viewer-key", auth.RoleViewer)
	if _, err := e.access.ForImport(ctx, key, "Missing"); !errors.Is(err, ErrForbidden) {
		t.Errorf("a viewer key with nowhere to import: %v", err)
	}
	editorKey := e.key("editor-key", auth.RoleEditor)
	if _, _, err := e.access.createImportFolder(ctx, editorKey, "shared"); err != nil {
		t.Errorf("a raced import folder: %v", err)
	}
	if _, raced, err := e.access.createImportFolder(ctx, editorKey, "shared"); !raced || err != nil {
		t.Errorf("a duplicate import folder is not reported as raced: %v %v", raced, err)
	}
	if _, _, err := e.access.createImportFolder(ctx, auth.Principal{ID: "x"}, "shared"); !errors.Is(err, ErrForbidden) {
		t.Errorf("an import folder without a principal id: %v", err)
	}
}

func TestAWriteByARunThatReadAdminsOnlyDataStaysInAdminsOnlyFolders(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	run := scalar[string](t, e.d, `INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, read_restricted)
VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', '{"prompt": "audit"}', 'user', $1, 'Ada', 'user', true) RETURNING id::text`, ada.ID)
	inRun := actor.WithRun(t.Context(), run)
	if _, _, err := e.access.CreateFolder(inRun, ada, "Shared"); !errors.Is(err, ErrRestrictedAnswer) || RestrictedAnswerReason(err) != ConfinedPermanent {
		t.Errorf("a run that read audit data creates a shared folder: %v", err)
	}
	if _, err := e.access.CreateAdminsOnlyFolder(inRun, ada, "Vault"); err != nil {
		t.Errorf("an Admins-only folder: %v", err)
	}
	open := foldertest.Open(t, e.d, "Open")
	if _, _, err := e.access.RenameFolder(inRun, ada, open, "Renamed"); !errors.Is(err, ErrRestrictedAnswer) {
		t.Errorf("a run renames a shared folder: %v", err)
	}
	if _, _, err := e.access.CreateFolder(actor.WithRun(t.Context(), "nope"), ada, "Other"); err == nil || !strings.Contains(err.Error(), "actor run id") {
		t.Errorf("a malformed run id: %v", err)
	}
	q := e.d.Queries()
	if kept, err := RunAnswerKeptWithAdmins(t.Context(), q, uuidOf(t, "0190a000-0000-7000-8000-00000000abcd")); kept || err != nil {
		t.Errorf("an unknown run: %v %v", kept, err)
	}
	if kept, err := RunAnswerKeptWithAdmins(t.Context(), q, pgtype.UUID{}); kept || err != nil {
		t.Errorf("no run: %v %v", kept, err)
	}
	if id, err := RunOf(t.Context(), actor.Actor{RunID: run}); err != nil || id.String() != run {
		t.Errorf("RunOf = %v, %v", id, err)
	}
	e.d.Exec(t, `DROP FUNCTION run_answer_kept_with_admins(uuid, uuid[]) CASCADE`)
	if _, err := RunAnswerKeptWithAdmins(t.Context(), q, uuidOf(t, run)); err == nil {
		t.Error("a failing read is not reported")
	}
}

func TestRestrictedRefusalsAnswerWhyTheContentStays(t *testing.T) {
	t.Parallel()
	answer := AnswerRef{RunID: "r1", Prompt: strings.Repeat("why  ", 30)}
	item := ContentItem{Kind: ContentObservation, ID: "o1", Title: "Outage", FolderID: "f1", FolderTitle: "Vault"}
	cases := []struct {
		name string
		err  error
		code int
		body string
	}{
		{"answer move", RestrictedAnswerMove(ContentSavedSearch, AnswerRef{}), 409,
			`{"error":"this saved search holds an answer that read data only Admins can query, such as the audit trail, so it can only move to another folder only Admins can read","code":"restricted_answer","reason":"permanent"}`},
		{"bare answer", ErrRestrictedAnswer, 409, `{"error":"` + ErrRestrictedAnswer.Error() + `","code":"restricted_answer","reason":"permanent"}`},
		{"copy", RestrictedAnswerCopy(ContentProposal), 409,
			`{"error":"this proposal holds an answer that read data only Admins can query, such as the audit trail, so a copy of it can only go in a folder only Admins can read","code":"restricted_answer","reason":"permanent"}`},
		{"run in flight", RunInFlightMove(ContentAnswer), 409,
			`{"error":"an agent run on this answer has not finished, and what it writes may read data only Admins can query, such as the audit trail; wait for it to end before you move the answer out of folders only Admins can read","code":"restricted_answer","reason":"run_in_flight"}`},
		{"provisioned", ErrProvisioned, 409, `{"error":"` + ErrProvisioned.Error() + `","code":"provisioned"}`},
		{"linked", ErrLinkedMove, 409, `{"error":"` + ErrLinkedMove.Error() + `","code":"admins_only_folder","allowed_actions":[]}`},
		{"save", RestrictedSave(ContentDashboard, "audit"), 409,
			`{"error":"this dashboard reads the datasource \"audit\", which only Admins can query; save it in a folder only Admins can read","code":"restricted_content","datasource":"audit"}`},
		{"move", RestrictedMove(ContentObservation, "audit"), 409,
			`{"error":"this observation reads the datasource \"audit\", which only Admins can query, so it can only move to another folder only Admins can read","code":"restricted_content","datasource":"audit"}`},
		{"opening many", RestrictedOpening([]ContentItem{item}, 2, "audit"), 409,
			`{"error":"3 items in this folder read datasources only Admins can query, such as \"audit\"; move them to another folder only Admins can read before you share this one","code":"restricted_content","datasource":"audit","items":[{"kind":"observation","id":"o1","title":"Outage","folder_id":"f1","folder_title":"Vault"}],"unlisted":2}`},
		{"audience", RestrictedAudience("audit", nil, 1, 2), 409,
			`{"error":"dashboards, observations or saved searches outside folders only Admins can read use the datasource \"audit\"; move them to a folder only Admins can read before you make it Admins only; 1 more is not listed; 2 of them are in users' My Dashboards, which only their owners can open, so the owners must move or remove them; you cannot see which","code":"restricted_content","datasource":"audit","hidden":2}`},
	}
	for _, c := range cases {
		engine := gin.New()
		engine.GET("/", func(ctx *gin.Context) {
			ctx.Request = ctx.Request.WithContext(auth.WithPrincipal(ctx.Request.Context(), auth.Principal{Role: auth.RoleEditor}))
			if !AbortRestricted(ctx, c.err) {
				ctx.Status(http.StatusTeapot)
			}
		})
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		wantBody(t, rec, c.code, c.body)
	}
	if AbortRestricted(nil, errors.New("other")) {
		t.Error("an unrelated error is answered")
	}
	if !strings.Contains(RestrictedAnswerMove(ContentDashboard, answer).Error(), `the answer to "why why`) || !strings.Contains(RestrictedAnswerMove(ContentDashboard, answer).Error(), "…\" (run r1)") {
		t.Errorf("a named answer: %v", RestrictedAnswerMove(ContentDashboard, answer))
	}
	two := []ContentItem{item, item}
	for _, c := range []struct {
		err    error
		reason Confinement
		prefix string
	}{
		{RestrictedAnswerOpening(two[:1]), ConfinedPermanent, `the observation "Outage" in this folder holds`},
		{RestrictedAnswerOpening(two), ConfinedPermanent, `2 items in this folder, such as the observation "Outage"`},
		{RunInFlightOpening(two[:1]), ConfinedRunInFlight, `an agent run on the observation "Outage"`},
		{RunInFlightOpening(two), ConfinedRunInFlight, `agent runs on 2 items in this folder`},
	} {
		if RestrictedAnswerReason(c.err) != c.reason || !strings.HasPrefix(c.err.Error(), c.prefix) {
			t.Errorf("%v: reason %s", c.err, RestrictedAnswerReason(c.err))
		}
	}
	if ConfinementOf(true, true) != ConfinedPermanent || ConfinementOf(false, true) != ConfinedRunInFlight || ConfinementOf(false, false) != NotConfined {
		t.Error("ConfinementOf does not rank a kept answer first")
	}
	if ShowAnswer(true, true) != nil || ShowAnswer(false, false) != nil || !errors.Is(ShowAnswer(true, false), ErrRestrictedAnswer) {
		t.Error("ShowAnswer lets a kept answer out")
	}
	if !LinkedRefusal(ErrLinkedObservationMove) || !LinkedRefusal(ErrLinkedFolder) || LinkedRefusal(ErrProvisioned) {
		t.Error("LinkedRefusal misses a linked refusal")
	}
	if ContentKind("other").Noun() != "dashboard" || Agree(1, "is", "are") != "is" || Agree(2, "is", "are") != "are" {
		t.Error("nouns and agreement")
	}
	if !AdminsOnly(dbsqlc.Folder{AdminsOnly: true}) {
		t.Error("AdminsOnly ignores the column")
	}
}

func TestAPersonalFolderRefusalListsWhatTheOwnerMayDo(t *testing.T) {
	t.Parallel()
	engine := gin.New()
	engine.GET("/", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), auth.Principal{Role: auth.RoleViewer}))
		AbortPersonalFolder(c, ErrMoveIntoPersonal.Error())
	})
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	wantBody(t, rec, 409, `{"error":"`+ErrMoveIntoPersonal.Error()+`","code":"personal_folder","allowed_actions":["create_in"]}`)
}

func TestBuiltInListsWhatTheServerSeeded(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	starter := e.dashboard(e.general(), "Starter")
	e.d.Exec(t, `UPDATE dashboards SET created_via = 'starter' WHERE id = $1`, starter)
	builtIn, err := e.access.BuiltIn(t.Context())
	if err != nil || len(builtIn) != 1 || !builtIn[starter] {
		t.Errorf("BuiltIn = %v, %v", builtIn, err)
	}
	audit, err := e.access.AuditFolder(t.Context())
	if err != nil || audit.Valid {
		t.Errorf("no audit folder = %v, %v", audit, err)
	}
	e.d.Exec(t, `ALTER TABLE dashboards RENAME TO gone`)
	e.d.Exec(t, `ALTER VIEW live_dashboards RENAME TO live_dashboards_gone`)
	if _, err := e.access.BuiltIn(t.Context()); err == nil {
		t.Error("a failing read is not reported")
	}
	e.d.Exec(t, `ALTER TABLE folders RENAME TO folders_gone`)
	if _, err := e.access.AuditFolder(t.Context()); err == nil {
		t.Error("a failing audit folder read is not reported")
	}
}

func TestTheAuditFolderIsTheRecordedOneElseTheAdminsOnlyFolderTheProvisioningPrincipalMade(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	provisioner := auth.Principal{Kind: auth.KindServiceAccount, ID: ProvisioningPrincipalID, Name: "Provisioning", Role: auth.RoleAdmin}
	audit := func() pgtype.UUID {
		t.Helper()
		id, err := e.access.AuditFolder(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	if got := audit(); got.Valid {
		t.Fatalf("a workspace with no such folder has the audit folder %v", got)
	}
	foldertest.AdminsOnlyMadeBy(t, e.d, "Made by a user", ada)
	e.d.Exec(t, `INSERT INTO folders (workspace_id, title, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', 'Open', 'service_account', $1, 'Provisioning')`, ProvisioningPrincipalID)
	if got := audit(); got.Valid {
		t.Fatalf("a folder not made by the provisioning principal, or not Admins only, is the audit folder %v", got)
	}
	made := foldertest.AdminsOnlyMadeBy(t, e.d, "Audit", provisioner)
	if got := audit(); got != made {
		t.Fatalf("the audit folder is %v, want the Admins-only folder the provisioning principal made, %v", got, made)
	}
	adopted := foldertest.AdminsOnlyMadeBy(t, e.d, "Adopted", ada)
	if err := RecordStarterImport(t.Context(), e.d.Queries(), adopted, StarterKey{Key: "audit/dashboards/one", DashboardID: made.String()}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := audit(); got != adopted {
		t.Fatalf("the audit folder is %v, want the recorded one, %v", got, adopted)
	}
	imported, done, err := StarterImported(t.Context(), e.d.Queries())
	if err != nil || !done || imported.Folder != adopted || !imported.Has("audit/dashboards/one") || imported.Has("audit/dashboards/two") {
		t.Errorf("StarterImported = %v, %v, %v", imported, done, err)
	}
	if id, ok := imported.Dashboard("audit/dashboards/one"); !ok || id != made {
		t.Errorf("the dashboard of the first key = %v, %v", id, ok)
	}
	if _, ok := imported.Dashboard("audit/dashboards/two"); ok {
		t.Error("a key that was never added has a dashboard")
	}
	if err := RecordStarterImport(t.Context(), e.d.Queries(), made, StarterKey{Key: "audit/dashboards/two", DashboardID: adopted.String()}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := audit(); got != adopted {
		t.Errorf("a second import record replaced the first folder: %v", got)
	}
	if again, _, err := StarterImported(t.Context(), e.d.Queries()); err != nil || !again.Has("audit/dashboards/one") || !again.Has("audit/dashboards/two") {
		t.Errorf("the second record did not add its key: %v, %v", again, err)
	}
}

func TestATrashedDashboardIsReadOnlyThroughTheTrashLookup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	vic := e.user("Vic", auth.RoleViewer)
	owen := e.user("Owen", auth.RoleEditor)
	live := e.dashboard(e.general(), "Live")
	gone := e.dashboard(e.general(), "Gone")
	private := e.dashboard(e.personalOf(owen), "Mine")
	e.d.Exec(t, `UPDATE dashboards SET deleted_at = now(), deleted_by_kind = 'user', deleted_by_id = gen_random_uuid(), deleted_by_name = 'Gone' WHERE id = ANY($1)`, []pgtype.UUID{gone, private})

	found, err := e.access.TrashedDashboard(t.Context(), vic, gone)
	if err != nil || found.DashboardID != gone || found.Folder.ID != e.general() || found.Abilities != AbilitiesFor(LevelView) {
		t.Errorf("a trashed dashboard = %+v, %v", found, err)
	}
	if _, err := e.access.TrashedDashboard(t.Context(), ada, live); !errors.Is(err, ErrNotFound) {
		t.Errorf("a live dashboard through the trash lookup: %v", err)
	}
	if _, err := e.access.Dashboard(t.Context(), ada, gone); !errors.Is(err, ErrNotFound) {
		t.Errorf("a trashed dashboard through the live lookup: %v", err)
	}
	if _, err := e.access.TrashedDashboard(t.Context(), ada, private); !errors.Is(err, ErrNoAccess) {
		t.Errorf("a trashed dashboard in another's personal folder: %v", err)
	}
	if _, err := e.access.TrashedDashboard(t.Context(), auth.Principal{ID: "nope", Role: auth.RoleAdmin}, gone); !errors.Is(err, ErrForbidden) {
		t.Errorf("a principal without a UUID: %v", err)
	}
}

func TestAllowingListsTheFoldersWhereTheCallerHasTheNeed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	vic := e.user("Vic", auth.RoleViewer)
	ada := e.user("Ada", auth.RoleAdmin)
	general := e.general()
	ids := func(p auth.Principal, n Need) []pgtype.UUID {
		levels, err := e.access.Levels(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		return levels.Allowing(n)
	}
	if got := ids(vic, NeedManage); len(got) != 0 {
		t.Errorf("a viewer manages %v", got)
	}
	if got := ids(vic, NeedEdit); len(got) != 1 || got[0] != e.personalOf(vic) {
		t.Errorf("a viewer edits %v", got)
	}
	if got := ids(ada, NeedManage); !slices.Contains(got, general) {
		t.Errorf("an admin manages %v", got)
	}
}
