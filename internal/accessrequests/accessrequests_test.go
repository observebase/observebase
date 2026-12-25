package accessrequests

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type env struct {
	t       *testing.T
	d       *dbtest.Database
	service *Service
}

func newEnv(t *testing.T) env {
	t.Helper()
	d := dbtest.New(t)
	return env{t: t, d: d, service: New(d.DB, folders.NewAccess(d.DB))}
}

func (e env) one(sql string, args ...any) string {
	e.t.Helper()
	var out string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), sql, args...).Scan(&out); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (e env) user(name string, role auth.Role, groups ...string) auth.Principal {
	e.t.Helper()
	id := e.one(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name, groups) VALUES ('https://idp', $1, $1 || '@example.com', $1, coalesce($3, '{}'::text[])) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id FROM u`, name, string(role), groups)
	return auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role, Groups: groups}
}

func (e env) uuid(s string) pgtype.UUID {
	e.t.Helper()
	id, err := db.ParseUUID(s)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e env) dashboard(title string, folder pgtype.UUID) pgtype.UUID {
	e.t.Helper()
	return e.uuid(e.one(`INSERT INTO dashboards (workspace_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via, folder_id)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, 'user', gen_random_uuid(), 'Someone', 'direct', coalesce($2, general_folder_id())) RETURNING id`, title, folder))
}

func (e env) observation(title string, folder pgtype.UUID) pgtype.UUID {
	e.t.Helper()
	return e.uuid(e.one(`INSERT INTO observations (workspace_id, title, folder_id, created_by_kind, created_by_id, created_by_name)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'user', gen_random_uuid(), 'Someone') RETURNING id`, title, folder))
}

func (e env) router(p auth.Principal) *gin.Engine {
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
	})
	NewHandler(e.service, slog.New(slog.DiscardHandler)).Register(auth.NewRoutes(g))
	return r
}

func (e env) do(p auth.Principal, method, path, body string) (int, map[string]any) {
	e.t.Helper()
	w := httptest.NewRecorder()
	e.router(p).ServeHTTP(w, httptest.NewRequestWithContext(e.t.Context(), method, path, strings.NewReader(body)))
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		e.t.Fatalf("%s %s: %d %q", method, path, w.Code, w.Body)
	}
	return w.Code, out
}

func ask(kind string, id pgtype.UUID, note string) string {
	b, _ := json.Marshal(map[string]any{"object": map[string]string{"kind": kind, "id": id.String()}, "note": note})
	return string(b)
}

func TestAViewerAsksForCommentAccessOnceAndTheAdminsAreTheGranters(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.user("root", auth.RoleAdmin)
	e.user("gone", auth.RoleAdmin)
	e.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE name = 'gone'`)
	viewer := e.user("vera", auth.RoleViewer)
	dash := e.dashboard("Checkout", pgtype.UUID{})

	code, body := e.do(viewer, http.MethodPost, "/api/v1/access-requests", ask("dashboard", dash, "  I'm on call  "))
	if code != http.StatusCreated {
		t.Fatalf("POST = %d %v", code, body)
	}
	if body["state"] != "open" || body["note"] != "I'm on call" || body["object"].(map[string]any)["title"] != "Checkout" ||
		body["folder"].(map[string]any)["general"] != true || body["requested_by"].(map[string]any)["name"] != "vera" {
		t.Errorf("created = %v", body)
	}
	if got := e.one(`SELECT granters::text FROM access_requests`); got != "{"+admin.ID+"}" {
		t.Errorf("granters = %s, want only the active Admin", got)
	}
	if got := e.one(`SELECT target_kind || ' ' || (target_id = $1 AND decision IS NULL) FROM access_requests`, dash); got != "dashboard true" {
		t.Errorf("stored target = %s, want the dashboard with no decision", got)
	}
	if got := e.one(`SELECT type || ' ' || (data->>'title') FROM activity`); got != "access_request.opened Checkout" {
		t.Errorf("activity = %s", got)
	}

	code, body = e.do(viewer, http.MethodPost, "/api/v1/access-requests", ask("dashboard", dash, ""))
	if code != http.StatusConflict || body["code"] != CodeRequestOpen || body["requested_at"] == nil || !strings.Contains(body["error"].(string), "still open") {
		t.Errorf("asking again = %d %v, want 409 request_open", code, body)
	}
}

func TestOnlyACallerWhoCanSeeButNotCommentMayAsk(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	viewer := e.user("vera", auth.RoleViewer)
	commenter := e.user("cole", auth.RoleCommenter)
	shown := e.dashboard("Shown", pgtype.UUID{})
	hidden := e.dashboard("Hidden", foldertest.AdminsOnly(t, e.d, "Finance"))
	unknown := e.uuid("0190a0a0-0000-7000-8000-000000000001")

	code, body := e.do(commenter, http.MethodPost, "/api/v1/access-requests", ask("dashboard", shown, ""))
	if code != http.StatusConflict || body["code"] != CodeCanComment || body["error"] != CanCommentMessage {
		t.Errorf("a commenter = %d %v, want 409 already_can_comment", code, body)
	}
	_, hiddenBody := e.do(viewer, http.MethodPost, "/api/v1/access-requests", ask("dashboard", hidden, ""))
	code, unknownBody := e.do(viewer, http.MethodPost, "/api/v1/access-requests", ask("observation", unknown, ""))
	if code != http.StatusNotFound || !mapsEqual(hiddenBody, unknownBody) || unknownBody["code"] != "not_found" {
		t.Errorf("hidden = %v, unknown = %d %v; want the same 404", hiddenBody, code, unknownBody)
	}
	keyless := auth.Principal{Kind: "anonymous", ID: viewer.ID, Role: auth.RoleViewer}
	if code, body := e.do(keyless, http.MethodPost, "/api/v1/access-requests", ask("dashboard", shown, "")); code != http.StatusForbidden || body["code"] != "forbidden_role" {
		t.Errorf("a principal that is neither a user nor a key = %d %v", code, body)
	}
}

func mapsEqual(a, b map[string]any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestMalformedRequestsAreRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	viewer := e.user("vera", auth.RoleViewer)
	dash := e.dashboard("Checkout", pgtype.UUID{})
	cases := []struct{ body, code string }{
		{`{"note":"x"}`, "invalid_request"},
		{`{"object":{"kind":"folder","id":"` + dash.String() + `"}}`, "invalid_request"},
		{`{"object":{"kind":"dashboard","id":"nope"}}`, "invalid_request"},
		{`{"object":{"kind":"dashboard","id":"` + dash.String() + `"},"extra":1}`, "invalid_request"},
		{ask("dashboard", dash, "two\nlines"), CodeInvalidNote},
		{ask("dashboard", dash, strings.Repeat("x", MaxNoteRunes+1)), CodeInvalidNote},
	}
	for _, c := range cases {
		if code, body := e.do(viewer, http.MethodPost, "/api/v1/access-requests", c.body); code != http.StatusBadRequest || body["code"] != c.code {
			t.Errorf("%s = %d %v, want 400 %s", c.body, code, body, c.code)
		}
	}
	if code, body := e.do(viewer, http.MethodGet, "/api/v1/access-requests?scope=all", ""); code != http.StatusBadRequest || body["code"] != "invalid_request" {
		t.Errorf("scope=all = %d %v", code, body)
	}
	if n := e.one(`SELECT count(*)::text FROM access_requests`); n != "0" {
		t.Errorf("%s requests stored", n)
	}
}

func TestATeamCountsForWhoGrantsARequestAndForClosingIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("root", auth.RoleAdmin)
	lead := e.user("lena", auth.RoleEditor)
	viewer := e.user("vera", auth.RoleViewer)
	teams := map[string]string{}
	for team, member := range map[string]auth.Principal{"leads": lead, "readers": viewer} {
		teams[team] = e.one(`INSERT INTO teams (workspace_id, name) VALUES ('00000000-0000-0000-0000-000000000001', $1) RETURNING id::text`, team)
		e.d.Exec(t, `INSERT INTO team_members (workspace_id, team_id, user_id) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2)`, teams[team], member.ID)
	}
	folder := foldertest.Open(t, e.d, "Team")
	for team, level := range map[string]string{"leads": "admin", "readers": "view"} {
		e.d.Exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, team_id, level) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, $3)`, folder, teams[team], level)
	}
	obs := e.observation("Latency spike", folder)
	if code, out := e.do(viewer, http.MethodPost, "/api/v1/access-requests", ask("observation", obs, "")); code != http.StatusCreated {
		t.Fatalf("POST = %d %v", code, out)
	}
	if got := e.one(`SELECT granters::text FROM access_requests`); got != "{"+lead.ID+"}" {
		t.Errorf("granters = %s, want the member of the team with admin access", got)
	}

	e.d.Exec(t, `UPDATE folder_permissions SET level = 'comment' WHERE folder_id = $1 AND team_id = $2`, folder, teams["readers"])
	if err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		return e.service.SettleFolder(context.Background(), q, lead, folder)
	}); err != nil {
		t.Fatal(err)
	}
	if got := e.one(`SELECT coalesce(decision, 'open') FROM access_requests`); got != "granted" {
		t.Errorf("after the requester's team got comment access the request is %s", got)
	}
}

func TestAFolderAdminGrantsRequestsInTheirFolderAndSeesOnlyThose(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	owner := e.user("olga", auth.RoleEditor)
	viewer := e.user("vera", auth.RoleViewer, "ops")
	team := foldertest.Restricted(t, e.d, "Team", "ops")
	e.d.Exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, user_id, level) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'admin')`, team, owner.ID)
	obs := e.observation("Latency spike", team)
	general := e.dashboard("Checkout", pgtype.UUID{})

	for _, body := range []string{ask("observation", obs, "please"), ask("dashboard", general, "")} {
		if code, out := e.do(viewer, http.MethodPost, "/api/v1/access-requests", body); code != http.StatusCreated {
			t.Fatalf("POST %s = %d %v", body, code, out)
		}
	}
	if got := e.one(`SELECT granters::text FROM access_requests WHERE target_kind = 'observation'`); got != "{"+owner.ID+"}" {
		t.Errorf("granters of the team request = %s, want the folder admin", got)
	}

	titles := func(p auth.Principal, scope string) []string {
		code, body := e.do(p, http.MethodGet, "/api/v1/access-requests"+scope, "")
		if code != http.StatusOK {
			t.Fatalf("GET = %d %v", code, body)
		}
		var out []string
		for _, it := range body["items"].([]any) {
			item := it.(map[string]any)
			out = append(out, item["object"].(map[string]any)["title"].(string)+":"+item["state"].(string))
		}
		return out
	}
	if got := titles(owner, ""); !slices.Equal(got, []string{"Latency spike:open"}) {
		t.Errorf("folder admin sees %v", got)
	}
	if got := titles(root, "?scope=managed"); !slices.Equal(got, []string{"Checkout:open", "Latency spike:open"}) {
		t.Errorf("Admin sees %v", got)
	}
	if got := titles(viewer, ""); len(got) != 0 {
		t.Errorf("the requester manages %v", got)
	}

	e.d.Exec(t, `UPDATE folder_permissions SET level = 'comment' WHERE folder_id = $1 AND group_name = 'ops'`, team)
	if err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		return e.service.SettleFolder(context.Background(), q, owner, team)
	}); err != nil {
		t.Fatal(err)
	}
	if got := titles(viewer, "?scope=mine"); !slices.Equal(got, []string{"Checkout:open", "Latency spike:granted"}) {
		t.Errorf("requester's own = %v", got)
	}
	if got := e.one(`SELECT string_agg(type, ',' ORDER BY seq) FROM activity`); got != "access_request.opened,access_request.opened,access_request.granted" {
		t.Errorf("activity = %s", got)
	}
}

func TestTheRequestersOwnListShowsDismissedExpiredAndSupersededRequests(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.user("root", auth.RoleAdmin)
	viewer := e.user("vera", auth.RoleViewer)
	dismissed := e.dashboard("Dismissed", pgtype.UUID{})
	expired := e.dashboard("Expired", pgtype.UUID{})
	again := e.dashboard("Again", pgtype.UUID{})
	for _, d := range []pgtype.UUID{dismissed, expired, again} {
		if _, err := e.service.Request(t.Context(), viewer, Object{Kind: KindDashboard, ID: d}, ""); err != nil {
			t.Fatal(err)
		}
	}
	e.d.Exec(t, `INSERT INTO user_inbox_items (workspace_id, user_id, seq, unread, done) SELECT workspace_id, $1, activity_seq, false, true FROM access_requests WHERE target_kind = 'dashboard' AND target_id = ANY($2::uuid[])`, admin.ID, []pgtype.UUID{dismissed, again})
	e.d.Exec(t, `UPDATE access_requests SET created_at = now() - interval '31 days' WHERE target_kind = 'dashboard' AND target_id = $1`, expired)
	if _, err := e.service.Request(t.Context(), viewer, Object{Kind: KindDashboard, ID: again}, "again"); err != nil {
		t.Fatalf("asking again after a dismissal: %v", err)
	}
	if got := e.one(`SELECT string_agg(coalesce(decision, 'none'), ',' ORDER BY created_at) FROM access_requests WHERE target_id = $1`, again); got != "expired,none" {
		t.Errorf("decisions after asking again = %s, want the dismissed request expired", got)
	}
	mine, err := e.service.Mine(t.Context(), viewer)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range mine {
		got = append(got, r.Title+":"+string(r.State))
	}
	slices.Sort(got)
	want := []string{"Again:dismissed", "Again:open", "Dismissed:dismissed", "Expired:expired"}
	if !slices.Equal(got, want) {
		t.Errorf("Mine = %v, want %v", got, want)
	}
	managed, err := e.service.List(t.Context(), admin)
	if err != nil || len(managed) != 1 || managed[0].Note != "again" {
		t.Errorf("List = %+v, %v; want only the open request", managed, err)
	}
}

type changes struct {
	auth.ChangeLog
	calls int
}

func (c *changes) RoleChanged(context.Context, *dbsqlc.Queries, auth.Principal, auth.RoleChange) error {
	c.calls++
	return nil
}

func (c *changes) ServiceAccountUpdated(context.Context, *dbsqlc.Queries, auth.Principal, dbsqlc.ServiceAccount, dbsqlc.ServiceAccount) error {
	c.calls++
	return nil
}

func TestARaisedRoleGrantsTheRequestersOpenRequests(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.user("root", auth.RoleAdmin)
	viewer := e.user("vera", auth.RoleViewer)
	dash := e.dashboard("Checkout", pgtype.UUID{})
	account := e.uuid(e.one(`INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci', 'viewer', '00000000-0000-0000-0000-000000000001') RETURNING id`))
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: account.String(), Name: "ci", Role: auth.RoleViewer}
	for _, p := range []auth.Principal{viewer, key} {
		if _, err := e.service.Request(t.Context(), p, Object{Kind: KindDashboard, ID: dash}, ""); err != nil {
			t.Fatal(err)
		}
	}
	inner := &changes{}
	log := ChangeLog{ChangeLog: inner, Requests: e.service}
	err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		if err := log.ServiceAccountUpdated(t.Context(), q, admin, dbsqlc.ServiceAccount{ID: account, Role: "viewer"}, dbsqlc.ServiceAccount{ID: account, Role: "viewer"}); err != nil {
			return err
		}
		return log.RoleChanged(t.Context(), q, admin, auth.RoleChange{UserID: e.uuid(viewer.ID), From: auth.RoleViewer, To: auth.RoleViewer})
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := e.one(`SELECT count(*)::text FROM access_requests WHERE decision IS NOT NULL`); n != "0" || inner.calls != 2 {
		t.Fatalf("%s granted without a raised role (inner calls %d)", n, inner.calls)
	}

	e.d.Exec(t, `UPDATE workspace_members SET role = 'commenter' WHERE user_id = $1`, viewer.ID)
	e.d.Exec(t, `UPDATE service_accounts SET role = 'commenter' WHERE id = $1`, account)
	err = e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		if err := log.RoleChanged(t.Context(), q, admin, auth.RoleChange{UserID: e.uuid(viewer.ID), From: auth.RoleViewer, To: auth.RoleCommenter}); err != nil {
			return err
		}
		return log.ServiceAccountUpdated(t.Context(), q, admin, dbsqlc.ServiceAccount{ID: account, Role: "viewer"}, dbsqlc.ServiceAccount{ID: account, Role: "commenter"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.one(`SELECT string_agg(requester_kind || ':' || decided_by_kind || ':' || decided_by_id || ':' || decided_by_name, ',' ORDER BY requester_kind) FROM access_requests WHERE decision = 'granted' AND decided_at IS NOT NULL`); got != "service_account:user:"+admin.ID+":root,user:user:"+admin.ID+":root" {
		t.Errorf("granted = %s", got)
	}
}

func TestStateFollowsGrantDismissalAgeAndSupersession(t *testing.T) {
	t.Parallel()
	cases := []struct {
		s    standing
		want State
	}{
		{standing{}, StateOpen},
		{standing{granted: true, dismissed: true, age: 2 * OpenFor}, StateGranted},
		{standing{dismissed: true, age: 2 * OpenFor}, StateDismissed},
		{standing{superseded: true, age: OpenFor + time.Second}, StateExpired},
		{standing{superseded: true}, StateDismissed},
		{standing{age: OpenFor}, StateOpen},
	}
	for _, c := range cases {
		if got := stateOf(c.s); got != c.want {
			t.Errorf("stateOf(%+v) = %s, want %s", c.s, got, c.want)
		}
	}
	if _, ok := ParseKind("folder"); ok {
		t.Error("folder is a kind")
	}
}

func TestARequesterWithoutANameIsNamedByEmailAndListedAsAsked(t *testing.T) {
	t.Parallel()
	requester, _, err := requesterOf(auth.Principal{Kind: auth.KindUser, ID: "0190a0a0-0000-7000-8000-000000000001", Email: "vera@example.com"})
	if err != nil || requester.Name != "vera@example.com" {
		t.Errorf("requester = %+v, %v; want the email as the name", requester, err)
	}
	list := ListJSONOf([]Request{{ID: "r1", Object: Object{Kind: KindObservation}, RequestedBy: requester, State: StateOpen}})
	if len(list.Items) != 1 || list.Items[0].ID != "r1" || list.Items[0].RequestedBy.Name != "vera@example.com" {
		t.Errorf("listed = %+v", list.Items)
	}
	open := &OpenError{RequestedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	if !strings.Contains(open.Error(), "open request") || !strings.Contains(open.Message(), "2026-01-02T03:04:05Z") {
		t.Errorf("open error = %q, %q", open.Error(), open.Message())
	}
}
