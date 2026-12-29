package activity

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/api"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/health/repairprompt"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type env struct {
	d      *dbtest.Database
	store  *Store
	engine *gin.Engine
	users  map[string]auth.Principal
}

func newEnv(t *testing.T) *env {
	d := dbtest.New(t)
	e := &env{d: d, store: NewStore(d.DB, folders.NewAccess(d.DB)), engine: gin.New(), users: map[string]auth.Principal{}}
	group := e.engine.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.users[c.GetHeader("X-As")]))
	})
	NewHandler(e.store, slog.New(slog.DiscardHandler)).Register(auth.NewRoutes(group))
	return e
}

func scalar[T any](t *testing.T, d *dbtest.Database, query string, args ...any) T {
	t.Helper()
	conn := connect(t, d)
	var v T
	if err := conn.QueryRow(t.Context(), query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

func connect(t *testing.T, d *dbtest.Database) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), d.URL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func uid(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) user(t *testing.T, name string, role auth.Role) auth.Principal {
	id := scalar[string](t, e.d, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', $1, lower($1) || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id::text FROM u`, name, string(role))
	p := auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role}
	e.users[name] = p
	return p
}

func (e *env) dashboard(t *testing.T, folder pgtype.UUID, title string, by auth.Principal) string {
	id := scalar[string](t, e.d, `INSERT INTO dashboards (workspace_id, folder_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
VALUES ('00000000-0000-0000-0000-000000000001', coalesce($1::uuid, general_folder_id()), $2, 1, 'user', $3, $4, 'direct') RETURNING id::text`, folder, title, by.ID, by.Name)
	e.d.Exec(t, `INSERT INTO dashboard_versions (workspace_id, dashboard_id, version, spec, summary, author_kind, author_id, author_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, '{}', 'first', 'user', $2, $3)`, id, by.ID, by.Name)
	return id
}

func (e *env) observation(t *testing.T, title string, by auth.Principal) string {
	return scalar[string](t, e.d, `INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', general_folder_id(), $1, 'user', $2, $3) RETURNING id::text`, title, by.ID, by.Name)
}

func by(p auth.Principal) actor.Actor {
	return actor.Of(p, origin.Origin{Kind: origin.Web}, "")
}

func (e *env) add(t *testing.T, entry Entry) int64 {
	t.Helper()
	var seq int64
	err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		var err error
		seq, err = Append(t.Context(), q, entry, nil)
		return err
	})
	if err != nil {
		t.Fatalf("append %s: %v", entry.Type, err)
	}
	return seq
}

func (e *env) do(as, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func masked(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if s, ok := x.(string); ok && k == "created_at" && s != "" {
				v[k] = "*"
			} else {
				v[k] = masked(x)
			}
		}
	case []any:
		for i := range v {
			v[i] = masked(v[i])
		}
	}
	return v
}

func wantBody(t *testing.T, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	var got, want any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != status {
		t.Fatalf("%d %s, want %d", rec.Code, rec.Body, status)
	}
	if err := json.Unmarshal([]byte(body), &want); err != nil {
		t.Fatalf("bad want %s: %v", body, err)
	}
	if !reflect.DeepEqual(masked(got), want) {
		t.Errorf("body = %s\nwant %s", rec.Body, body)
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func types(page listJSON) []string {
	out := []string{}
	for _, e := range page.Activity {
		out = append(out, e.Type+" "+e.Target.ID)
	}
	return out
}

type storedRow struct {
	Type   string
	Folder string
	Data   map[string]any
}

func (e *env) rows(t *testing.T) []storedRow {
	t.Helper()
	rows, err := connect(t, e.d).Query(t.Context(), `SELECT type, coalesce(folder_id::text, ''), data::text FROM activity ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []storedRow
	for rows.Next() {
		var r storedRow
		var data string
		if err := rows.Scan(&r.Type, &r.Folder, &data); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal([]byte(data), &r.Data)
		out = append(out, r)
	}
	return out
}

func TestEveryActivityTypeRecordsADeclaredAuditAction(t *testing.T) {
	t.Parallel()
	if len(Types()) != len(knownTypes) || &Types()[0] == &knownTypes[0] {
		t.Fatal("Types must return a copy of every known type")
	}
	for _, typ := range Types() {
		action, ok := AuditAction(typ)
		if !ok {
			t.Errorf("%s has no audit action", typ)
			continue
		}
		if _, declared := audit.Lookup(action); !declared {
			t.Errorf("%s maps to %s, which the audit catalog does not declare", typ, action)
		}
		if family, _, _ := strings.Cut(typ, "."); !strings.HasPrefix(string(action), family+".") {
			t.Errorf("%s maps to %s outside its own family", typ, action)
		}
		if kind := targetKind(typ); kind != "run" && !strings.HasPrefix(typ, kind+".") {
			t.Errorf("%s targets %s", typ, kind)
		}
		if IsAdminType(typ) != slices.Contains(adminTypes, typ) || !Known(typ) {
			t.Errorf("%s is misclassified", typ)
		}
	}
	if _, ok := AuditAction("dashboard.exploded"); ok || Known("dashboard.exploded") || IsAdminType(TypeDashboardCreated) {
		t.Error("an unknown type must not be known or mapped, and a workspace type is not administrative")
	}
}

func TestAnExcerptFlattensWhitespaceAndMentionsAndCutsAtAWord(t *testing.T) {
	t.Parallel()
	mention := "@[Ann Lee](user:0190a0b0-0000-7000-8000-000000000001)"
	cases := []struct {
		text  string
		limit int
		want  string
	}{
		{"  a\n\tb  ", 10, "a b"},
		{"hi " + mention + " and @[x](mcp:0190a0b0-0000-7000-8000-000000000002)", 40, "hi @Ann Lee and @x"},
		{"@[Triage](agent:0190a0b0-0000-7000-8000-000000000003) look", 40, "@Triage look"},
		{"@[x](team:0190a0b0-0000-7000-8000-000000000002)", 80, "@[x](team:0190a0b0-0000-7000-8000-000000000002)"},
		{"alpha beta gamma delta", 12, "alpha beta..."},
		{"alpha, beta", 7, "alpha..."},
		{"abcdefghij", 4, "abcd..."},
		{"ab cdefghij", 6, "ab cde..."},
		{"ééééé", 5, "ééééé"},
	}
	for _, c := range cases {
		if got := Excerpt(c.text, c.limit); got != c.want {
			t.Errorf("Excerpt(%q, %d) = %q, want %q", c.text, c.limit, got, c.want)
		}
	}
}

func TestAFilterReadsIdsTypesAndAnRFC3339Window(t *testing.T) {
	t.Parallel()
	id := "0190a0b0-0000-7000-8000-000000000001"
	full, err := ParseFilter(url.Values{
		"dashboard_id": {id}, "folder_id": {id}, "observation_id": {id}, "actor_id": {id},
		"type": {TypeDashboardCreated, TypeRunFailed}, "since": {"2026-01-02T03:04:05Z"}, "until": {"2026-01-03T00:00:00+05:30"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := Filter{
		DashboardID: uid(t, id), FolderID: uid(t, id), ObservationID: uid(t, id), ActorID: uid(t, id),
		Types: []string{TypeDashboardCreated, TypeRunFailed},
		Since: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Until: time.Date(2026, 1, 2, 18, 30, 0, 0, time.UTC),
	}
	if !reflect.DeepEqual(full.Types, want.Types) || full.DashboardID != want.DashboardID || full.FolderID != want.FolderID ||
		full.ObservationID != want.ObservationID || full.ActorID != want.ActorID || !full.Since.Equal(want.Since) || !full.Until.Equal(want.Until) {
		t.Errorf("filter = %+v, want %+v", full, want)
	}
	if empty, err := ParseFilter(url.Values{}); err != nil || !reflect.DeepEqual(empty, Filter{}) {
		t.Errorf("empty filter = %+v, %v", empty, err)
	}
	tooMany := url.Values{"type": slices.Repeat([]string{TypeRunFailed}, len(knownTypes)+1)}
	for _, c := range []struct {
		q    url.Values
		want string
	}{
		{url.Values{"dashboard_id": {"x"}}, "dashboard_id must be a UUID"},
		{url.Values{"actor_id": {"1"}}, "actor_id must be a UUID"},
		{url.Values{"type": {"dashboard.exploded"}}, `type "dashboard.exploded" is not an activity type`},
		{tooMany, fmt.Sprintf("type may be given at most %d times", len(knownTypes))},
		{url.Values{"since": {"yesterday"}}, "since must be an RFC 3339 time"},
		{url.Values{"until": {"2026-01-02"}}, "until must be an RFC 3339 time"},
	} {
		if _, err := ParseFilter(c.q); err == nil || err.Error() != c.want {
			t.Errorf("ParseFilter(%v) = %v, want %q", c.q, err, c.want)
		}
	}
}

func TestACursorIsAnXidAndASeqAndRefusesAnythingElse(t *testing.T) {
	t.Parallel()
	p := At(42, 7)
	if p.Xid() != 42 || p.Seq() != 7 {
		t.Fatalf("position = %d.%d", p.Xid(), p.Seq())
	}
	if got, err := decodeCursor(encodeCursor(p)); err != nil || got != p {
		t.Errorf("round trip = %+v, %v", got, err)
	}
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, bad := range []string{"!!", enc("42"), enc("0.7"), enc("x.7"), enc("42.0"), enc("42.x"), enc("-1.7")} {
		if _, err := decodeCursor(bad); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("decodeCursor(%q) = %v", bad, err)
		}
	}
	for _, c := range []struct{ a, b, want Position }{
		{At(1, 5), At(2, 1), At(2, 1)},
		{At(2, 1), At(1, 5), At(2, 1)},
		{At(2, 1), At(2, 3), At(2, 3)},
		{At(2, 3), At(2, 3), At(2, 3)},
	} {
		if got := later(c.a, c.b); got != c.want {
			t.Errorf("later(%v, %v) = %v", c.a, c.b, got)
		}
	}
}

func TestAnInboxItemIsDoneThenUnreadThenRead(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		item InboxItem
		want ItemState
	}{
		{InboxItem{Done: true, Unread: true}, ItemDone},
		{InboxItem{Unread: true}, ItemUnread},
		{InboxItem{}, ItemRead},
	} {
		if got := c.item.State(); got != c.want {
			t.Errorf("%+v state = %s, want %s", c.item, got, c.want)
		}
	}
	if len(InboxItemStates.States) != 3 {
		t.Error("every item state is documented")
	}
	for _, v := range Views {
		if got, ok := ParseView(string(v)); !ok || got != v {
			t.Errorf("ParseView(%s) = %s, %v", v, got, ok)
		}
	}
	for _, f := range Triages {
		if got, ok := ParseTriage(string(f)); !ok || got != f {
			t.Errorf("ParseTriage(%s) = %s, %v", f, got, ok)
		}
	}
	if _, ok := ParseView("all"); ok {
		t.Error("an unknown view parses")
	}
	if _, ok := ParseTriage("all"); ok {
		t.Error("an unknown filter parses")
	}
	if got := reasonsOf(ViewProposals); !reflect.DeepEqual(got, []string{"proposal", "proposal_closed"}) {
		t.Errorf("proposals view = %v", got)
	}
	if got := reasonsOf(ViewMentions); !reflect.DeepEqual(got, []string{"mention", "reply"}) {
		t.Errorf("mentions view = %v", got)
	}
	if got := reasonsOf(ViewForYou); len(got) != len(Reasons) {
		t.Errorf("for you view = %v", got)
	}
}

func TestAnAppendWritesTheRowItsAuditEventAndANotice(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	bob := e.user(t, "Bob", auth.RoleEditor)
	ops := foldertest.Open(t, e.d, "Ops")
	dash := e.dashboard(t, ops, "Checkout", bob)
	obs := e.observation(t, "Outage", bob)
	saved := scalar[string](t, e.d, `INSERT INTO saved_searches (workspace_id, kind, title, datasource_uid, query, time_from, time_to, folder_id, created_by_kind, created_by_id, created_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'logs', 'Errors', 'loki', '{app="x"}', 'now-1h', 'now', $1, 'user', $2, 'Bob') RETURNING id::text`, ops, bob.ID)
	general := scalar[string](t, e.d, `SELECT general_folder_id()::text`)

	listener := connect(t, e.d)
	if _, err := listener.Exec(t.Context(), `LISTEN observebase_events`); err != nil {
		t.Fatal(err)
	}
	run := "0190a0b0-0000-7000-8000-0000000000aa"
	viaMCP := actor.Actor{Kind: auth.KindUser, ID: bob.ID, Name: "Bob", Origin: origin.Origin{Kind: origin.MCP, Client: "cursor"}, RunID: run}
	seq := e.add(t, Entry{Type: TypeDashboardCreated, TargetID: uid(t, dash), Owner: OnDashboard(uid(t, dash)), Actor: viaMCP, Data: map[string]any{"title": "Checkout", "version": 1}})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	n, err := listener.WaitForNotification(ctx)
	if err != nil || n.Payload != fmt.Sprintf(`{"seq":%d}`, seq) {
		t.Fatalf("notice = %+v, %v", n, err)
	}

	var nilData *struct{}
	e.add(t, Entry{Type: TypeRunFailed, TargetID: uid(t, run), Owner: General(), Actor: by(bob), Data: nilData, Agent: audit.Agent{Name: "Observer"}})
	e.add(t, Entry{Type: TypeRunKept, TargetID: uid(t, run), Owner: OnDashboard(pgtype.UUID{}), Actor: by(bob)})
	e.add(t, Entry{Type: TypeSavedSearchUpdated, TargetID: uid(t, saved), Owner: OnSavedSearch(uid(t, saved)), Actor: by(bob), Data: map[string]any{"title": "Errors"}})
	finding := "0190a0b0-0000-7000-8000-0000000000bb"
	e.add(t, Entry{Type: TypeObservationMoved, TargetID: uid(t, finding), Owner: OnObservation(uid(t, obs)), Actor: by(bob), AuditOnly: map[string]any{"name": "Cause"}, AuditAction: "observation.create"})

	got := e.rows(t)
	want := []storedRow{
		{TypeDashboardCreated, ops.String(), map[string]any{"title": "Checkout", "version": 1.0}},
		{TypeRunFailed, general, map[string]any{}},
		{TypeRunKept, "", map[string]any{}},
		{TypeSavedSearchUpdated, ops.String(), map[string]any{"title": "Errors"}},
		{TypeObservationMoved, general, map[string]any{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %+v\nwant %+v", got, want)
	}
	owners := scalar[string](t, e.d, `SELECT string_agg(concat_ws('/', coalesce(dashboard_id::text, '-'), coalesce(saved_search_id::text, '-'), coalesce(observation_id::text, '-'), coalesce(finding_id::text, '-'), origin, origin_client, run_id::text), ' ' ORDER BY seq) FROM activity`)
	wantOwners := fmt.Sprintf("%s/-/-/-/mcp/cursor/%s -/-/-/-/web -/-/-/-/web -/%s/-/-/web -/-/%s/-/web", dash, run, saved, obs)
	if owners != wantOwners {
		t.Errorf("owners = %s\nwant   %s", owners, wantOwners)
	}

	created := e.d.AuditEvents(t, "dashboard.create")
	if len(created) != 1 || created[0].TargetKind != "dashboard" || created[0].TargetID != dash || created[0].Origin != "mcp" ||
		!reflect.DeepEqual(created[0].Data, map[string]any{"title": "Checkout", "version": 1.0}) {
		t.Errorf("dashboard.create audit = %+v", created)
	}
	failed := e.d.AuditEvents(t, "run.finish")
	if len(failed) != 1 || failed[0].Outcome != "failed" || !reflect.DeepEqual(failed[0].Data, map[string]any{"result": "failed"}) {
		t.Errorf("run.finish audit = %+v", failed)
	}
	if pinned := e.d.AuditEvents(t, "observation.create"); len(pinned) != 1 || pinned[0].TargetID != finding || len(e.d.AuditEvents(t, "observation.move")) != 0 {
		t.Errorf("an entry's audit action overrides the type's: %+v", pinned)
	}
	if names := scalar[string](t, e.d, `SELECT string_agg(coalesce(target_name, '-') || '/' || coalesce(dashboard_id::text, '-') || '/' || coalesce(observation_id::text, '-') || '/' || coalesce(agent_name, '-'), ' ' ORDER BY occurred_at) FROM audit_events`); names != fmt.Sprintf("Checkout/%s/-/- -/-/-/Observer -/-/-/- Errors/-/-/- Cause/-/%s/-", dash, obs) {
		t.Errorf("audit targets = %s", names)
	}
}

func TestAnAppendRefusesWhatItCannotRecord(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	bob := e.user(t, "Bob", auth.RoleEditor)
	target := uid(t, bob.ID)
	cases := []struct {
		name  string
		entry Entry
		want  string
	}{
		{"unknown type", Entry{Type: "dashboard.exploded", Actor: by(bob)}, `unknown activity type "dashboard.exploded"`},
		{"actor without an id", Entry{Type: TypeRunKept, TargetID: target, Actor: actor.Actor{Kind: auth.KindUser, ID: "me"}}, "activity actor: actor id:"},
		{"run that is not a UUID", Entry{Type: TypeRunKept, TargetID: target, Actor: actor.Actor{Kind: auth.KindUser, ID: bob.ID, RunID: "r"}}, "activity actor: actor run id:"},
		{"data JSON cannot hold", Entry{Type: TypeRunKept, TargetID: target, Actor: by(bob), Data: map[string]any{"c": make(chan int)}}, "marshal activity data:"},
		{"data that is not an object", Entry{Type: TypeRunKept, TargetID: target, Actor: by(bob), Data: []int{1}}, "insert activity:"},
		{"audit action not in the catalog", Entry{Type: TypeRunKept, TargetID: target, Actor: by(bob), AuditAction: "run.explode"}, "audit action is not in the catalog"},
	}
	for _, c := range cases {
		err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
			_, err := Append(t.Context(), q, c.entry, nil)
			return err
		})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
	err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		return AppendAdmin(t.Context(), q, by(bob), TypeDashboardCreated, target, nil)
	})
	if err == nil || err.Error() != `activity type "dashboard.created" is not an administrative type` {
		t.Errorf("AppendAdmin of a workspace type = %v", err)
	}
	for _, c := range []struct {
		name string
		by   actor.Actor
		typ  string
		data any
		want string
	}{
		{"workspace type", by(bob), TypeDashboardCreated, nil, `activity type "dashboard.created" is not an administrative type`},
		{"actor without an id", actor.Actor{Kind: auth.KindUser, ID: "me"}, TypeUserRemoved, nil, "activity actor: actor id:"},
		{"data JSON cannot hold", by(bob), TypeUserRemoved, map[string]any{"c": make(chan int)}, "marshal activity data:"},
	} {
		err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error { return AuditAdminOnly(t.Context(), q, c.by, c.typ, target, c.data) })
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("AuditAdminOnly %s: err = %v, want %q", c.name, err, c.want)
		}
	}
	if err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		return AuditAdminOnly(t.Context(), q, by(bob), TypeUserRemoved, target, map[string]string{"name": "Bob"})
	}); err != nil {
		t.Fatalf("AuditAdminOnly = %v", err)
	}
	if got := scalar[string](t, e.d, `SELECT action || ':' || target_name FROM audit_events WHERE action LIKE 'user.%'`); got != "user.remove:Bob" {
		t.Errorf("audit of an audit-only change = %q", got)
	}
	for _, owner := range []Owner{General(), {}, OnObservation(pgtype.UUID{})} {
		err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error { return Move(t.Context(), q, owner, target) })
		if want := fmt.Sprintf("activity of a %q owner does not move", owner.kind); err == nil || err.Error() != want {
			t.Errorf("Move(%v) = %v, want %q", owner, err, want)
		}
	}
	if n := scalar[int](t, e.d, `SELECT count(*) FROM activity`); n != 0 {
		t.Errorf("%d rows written by refused appends", n)
	}
}

func TestAnAppendOrMoveInAFailedTransactionReportsWhichStepFailed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	bob := e.user(t, "Bob", auth.RoleEditor)
	dash := uid(t, e.dashboard(t, pgtype.UUID{}, "Checkout", bob))
	broken := func(fn func(q *dbsqlc.Queries) error) error {
		tx, err := connect(t, e.d).Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		_, _ = tx.Exec(t.Context(), `SELECT 1/0`)
		return fn(dbsqlc.New(tx))
	}
	err := broken(func(q *dbsqlc.Queries) error {
		_, err := Append(t.Context(), q, Entry{Type: TypeDashboardMoved, TargetID: dash, Owner: OnDashboard(dash), Actor: by(bob)}, nil)
		return err
	})
	if err == nil || !strings.HasPrefix(err.Error(), "lock activity owner:") {
		t.Errorf("append = %v", err)
	}
	err = broken(func(q *dbsqlc.Queries) error { return Move(t.Context(), q, OnDashboard(dash), dash) })
	if err == nil || !strings.HasPrefix(err.Error(), "lock activity owner:") {
		t.Errorf("move = %v", err)
	}

	e.d.Exec(t, `ALTER TABLE audit_events RENAME TO gone_audit`)
	err = e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		_, err := Append(t.Context(), q, Entry{Type: TypeDashboardMoved, TargetID: dash, Owner: OnDashboard(dash), Actor: by(bob)}, nil)
		return err
	})
	if err == nil || !strings.HasPrefix(err.Error(), "insert audit event:") {
		t.Errorf("append without an audit table = %v", err)
	}
	e.d.Exec(t, `ALTER TABLE activity RENAME TO gone_activity`)
	for _, owner := range []Owner{OnDashboard(dash), OnSavedSearch(dash), OnObservation(dash)} {
		err = e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error { return Move(t.Context(), q, owner, dash) })
		if want := fmt.Sprintf("move %s activity:", owner.kind); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("move without an activity table = %v, want %q", err, want)
		}
	}
}

func TestAMoveCarriesOnlyItsOwnersRowsToTheNewFolder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	bob := e.user(t, "Bob", auth.RoleEditor)
	ops := foldertest.Open(t, e.d, "Ops")
	general := scalar[string](t, e.d, `SELECT general_folder_id()::text`)
	moved := uid(t, e.dashboard(t, pgtype.UUID{}, "Checkout", bob))
	stays := uid(t, e.dashboard(t, pgtype.UUID{}, "Payments", bob))
	obs := uid(t, e.observation(t, "Outage", bob))
	saved := uid(t, scalar[string](t, e.d, `INSERT INTO saved_searches (workspace_id, kind, title, datasource_uid, query, time_from, time_to, folder_id, created_by_kind, created_by_id, created_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'logs', 'Errors', 'loki', '{app="x"}', 'now-1h', 'now', general_folder_id(), 'user', $1, 'Bob') RETURNING id::text`, bob.ID))
	e.add(t, Entry{Type: TypeDashboardCreated, TargetID: moved, Owner: OnDashboard(moved), Actor: by(bob)})
	e.add(t, Entry{Type: TypeDashboardCreated, TargetID: stays, Owner: OnDashboard(stays), Actor: by(bob)})
	e.add(t, Entry{Type: TypeObservationCreated, TargetID: obs, Owner: OnObservation(obs), Actor: by(bob)})
	e.add(t, Entry{Type: TypeSavedSearchCreated, TargetID: saved, Owner: OnSavedSearch(saved), Actor: by(bob)})
	for _, owner := range []Owner{OnDashboard(moved), OnObservation(obs), OnSavedSearch(saved)} {
		if err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error { return Move(t.Context(), q, owner, ops) }); err != nil {
			t.Fatal(err)
		}
	}
	var folders []string
	for _, r := range e.rows(t) {
		folders = append(folders, r.Folder)
	}
	if want := []string{ops.String(), general, ops.String(), ops.String()}; !reflect.DeepEqual(folders, want) {
		t.Errorf("folders = %v, want %v", folders, want)
	}
}

func TestAnAppendTakesNoDashboardRowLock(t *testing.T) {
	e := newEnv(t)
	bob := e.user(t, "Bob", auth.RoleEditor)
	ops := foldertest.Open(t, e.d, "Ops")
	dash := uid(t, e.dashboard(t, ops, "Checkout", bob))

	holder, err := connect(t, e.d).Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()
	if _, err := holder.Exec(t.Context(), `SELECT 1 FROM dashboards WHERE id = $1 FOR UPDATE`, dash); err != nil {
		t.Fatal(err)
	}

	appender, err := connect(t, e.d).Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = appender.Rollback(context.Background()) }()
	if _, err := appender.Exec(t.Context(), `SET LOCAL lock_timeout = '5s'`); err != nil {
		t.Fatal(err)
	}
	if _, err := appender.Exec(t.Context(), `SELECT set_config('observebase.workspace_id', $1, true)`, workspace.DefaultID); err != nil {
		t.Fatal(err)
	}
	seq, err := Append(t.Context(), dbsqlc.New(appender), Entry{Type: TypeDashboardVersionCreated, TargetID: dash, Owner: OnDashboard(dash), Actor: by(bob), Data: map[string]any{"version": 2}}, nil)
	if err != nil {
		t.Fatalf("append while another transaction holds the dashboard row: %v", err)
	}
	if err := appender.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(t.Context(), `SELECT 1`); err != nil {
		t.Fatalf("the row lock was not held throughout: %v", err)
	}
	if folder := scalar[string](t, e.d, `SELECT folder_id::text FROM activity WHERE seq = $1`, seq); folder != ops.String() {
		t.Errorf("appended under %s, want the dashboard's folder %s", folder, ops)
	}
}

func TestTheActivityListShowsEachReaderOnlyWhatTheyMaySee(t *testing.T) {
	e := newEnv(t)
	ada := e.user(t, "Ada", auth.RoleAdmin)
	ed := e.user(t, "Ed", auth.RoleEditor)
	vi := e.user(t, "Vi", auth.RoleViewer)
	general := scalar[string](t, e.d, `SELECT general_folder_id()::text`)
	secret := foldertest.Restricted(t, e.d, "Secret", "ops")
	open := e.dashboard(t, pgtype.UUID{}, "Latency", ed)
	hidden := e.dashboard(t, secret, "Payroll", ada)
	run := "0190a0b0-0000-7000-8000-0000000000aa"
	e.add(t, Entry{Type: TypeDashboardCreated, TargetID: uid(t, open), Owner: OnDashboard(uid(t, open)), Actor: by(ed), Data: map[string]any{"title": "Latency"}})
	e.add(t, Entry{Type: TypeDashboardCreated, TargetID: uid(t, hidden), Owner: OnDashboard(uid(t, hidden)), Actor: by(ada)})
	e.add(t, Entry{Type: TypeRunQueued, TargetID: uid(t, run), Actor: by(vi)})
	if err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		return AuthChanges{}.RoleChanged(t.Context(), q, ada, auth.RoleChange{UserID: uid(t, vi.ID), Name: "Vi", From: auth.RoleViewer, To: auth.RoleEditor, Manual: true})
	}); err != nil {
		t.Fatal(err)
	}

	wantBody(t, e.do("Ed", http.MethodGet, "/api/v1/activity", ""), http.StatusOK, fmt.Sprintf(`{"activity":[{"seq":1,"type":"dashboard.created",
"target":{"kind":"dashboard","id":%q},"dashboard_id":%[1]q,"folder_id":%q,
"actor":{"kind":"user","id":%q,"name":"Ed","origin":"web","client":null,"run_id":null,"label":"Ed","acting_for":null,"agent":null},
"data":{"title":"Latency"},"created_at":"*"}],"next_cursor":null}`, open, general, ed.ID))

	for _, c := range []struct {
		as   string
		want []string
	}{
		{"Vi", []string{"run.queued " + run, "dashboard.created " + open}},
		{"Ada", []string{"user.role_changed " + vi.ID, "run.queued " + run, "dashboard.created " + hidden, "dashboard.created " + open}},
	} {
		if got := types(decode[listJSON](t, e.do(c.as, http.MethodGet, "/api/v1/activity", ""))); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s reads %v, want %v", c.as, got, c.want)
		}
	}
}

func TestTheActivityListFiltersAndPagesByCursor(t *testing.T) {
	e := newEnv(t)
	ada := e.user(t, "Ada", auth.RoleAdmin)
	ed := e.user(t, "Ed", auth.RoleEditor)
	ops := foldertest.Open(t, e.d, "Ops")
	one := e.dashboard(t, pgtype.UUID{}, "One", ed)
	two := e.dashboard(t, ops, "Two", ed)
	obs := e.observation(t, "Outage", ed)
	e.add(t, Entry{Type: TypeDashboardCreated, TargetID: uid(t, one), Owner: OnDashboard(uid(t, one)), Actor: by(ed)})
	e.add(t, Entry{Type: TypeDashboardCreated, TargetID: uid(t, two), Owner: OnDashboard(uid(t, two)), Actor: by(ada)})
	e.add(t, Entry{Type: TypeDashboardVersionCreated, TargetID: uid(t, one), Owner: OnDashboard(uid(t, one)), Actor: by(ada)})
	e.add(t, Entry{Type: TypeObservationCreated, TargetID: uid(t, obs), Owner: OnObservation(uid(t, obs)), Actor: by(ed)})
	future := url.QueryEscape(time.Now().Add(time.Hour).Format(time.RFC3339))
	past := url.QueryEscape(time.Now().Add(-time.Hour).Format(time.RFC3339))

	for _, c := range []struct {
		query string
		want  []string
	}{
		{"dashboard_id=" + one, []string{"dashboard.version_created " + one, "dashboard.created " + one}},
		{"folder_id=" + ops.String(), []string{"dashboard.created " + two}},
		{"observation_id=" + obs, []string{"observation.created " + obs}},
		{"actor_id=" + ada.ID, []string{"dashboard.version_created " + one, "dashboard.created " + two}},
		{"type=observation.created&type=dashboard.version_created", []string{"observation.created " + obs, "dashboard.version_created " + one}},
		{"since=" + future, []string{}},
		{"until=" + past, []string{}},
		{"since=" + past + "&until=" + future + "&dashboard_id=" + two, []string{"dashboard.created " + two}},
	} {
		if got := types(decode[listJSON](t, e.do("Ed", http.MethodGet, "/api/v1/activity?"+c.query, ""))); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s = %v, want %v", c.query, got, c.want)
		}
	}

	var seen []string
	target := "/api/v1/activity?limit=3"
	for pages := 0; pages < 3; pages++ {
		page := decode[listJSON](t, e.do("Ed", http.MethodGet, target, ""))
		seen = append(seen, types(page)...)
		if page.NextCursor == nil {
			break
		}
		target = "/api/v1/activity?limit=3&cursor=" + *page.NextCursor
	}
	if want := []string{"observation.created " + obs, "dashboard.version_created " + one, "dashboard.created " + two, "dashboard.created " + one}; !reflect.DeepEqual(seen, want) {
		t.Errorf("pages = %v, want %v", seen, want)
	}

	e.users["Key"] = auth.Principal{Kind: auth.KindServiceAccount, ID: "not-a-uuid", Role: auth.RoleViewer}
	for _, c := range []struct {
		as, query string
		status    int
		body      string
	}{
		{"Ed", "limit=0", 400, `{"error":"limit must be an integer from 1 to 100","code":"invalid_request"}`},
		{"Ed", "limit=101", 400, `{"error":"limit must be an integer from 1 to 100","code":"invalid_request"}`},
		{"Ed", "folder_id=ops", 400, `{"error":"folder_id must be a UUID","code":"invalid_request"}`},
		{"Ed", "cursor=bad", 400, `{"error":"cursor is not valid","code":"invalid_request"}`},
		{"Key", "", 403, `{"error":"you do not have access to this dashboard","code":"forbidden_role"}`},
		{"Nobody", "", 403, `{"error":"your role does not allow this","code":"forbidden_role","needed_role":"viewer"}`},
	} {
		wantBody(t, e.do(c.as, http.MethodGet, "/api/v1/activity?"+c.query, ""), c.status, c.body)
	}

	e.d.Exec(t, `ALTER TABLE activity RENAME TO gone`)
	wantBody(t, e.do("Ed", http.MethodGet, "/api/v1/activity", ""), 500, `{"error":"internal error","code":"internal"}`)
	e.d.Exec(t, `ALTER TABLE folders RENAME TO gone_folders`)
	wantBody(t, e.do("Ed", http.MethodGet, "/api/v1/activity", ""), 500, `{"error":"internal error","code":"internal"}`)
}

func TestAStreamStartsAtTheHeadAndHoldsARowBehindAnOpenTransaction(t *testing.T) {
	e := newEnv(t)
	ada := e.user(t, "Ada", auth.RoleAdmin)
	ctx := t.Context()
	if from, reset, err := e.store.Start(ctx, ""); err != nil || reset || from != (Position{}) {
		t.Fatalf("start on an empty log = %v %v %v", from, reset, err)
	}
	dash := uid(t, e.dashboard(t, pgtype.UUID{}, "Checkout", ada))
	entry := Entry{Type: TypeDashboardVersionCreated, TargetID: dash, Owner: OnDashboard(dash), Actor: by(ada)}
	first, second, third := e.add(t, entry), e.add(t, entry), e.add(t, entry)

	head, reset, err := e.store.Start(ctx, "")
	if err != nil || reset || head.Seq() != third || head.Xid() == 0 {
		t.Fatalf("head = %v %v %v", head, reset, err)
	}
	if from, reset, err := e.store.Start(ctx, "0"); err != nil || reset || from != (Position{}) {
		t.Errorf("Last-Event-ID 0 = %v %v %v", from, reset, err)
	}
	if from, reset, err := e.store.Start(ctx, "999999"); err != nil || !reset || from != head {
		t.Errorf("a pruned Last-Event-ID = %v %v %v, want the head and a reset", from, reset, err)
	}
	for _, bad := range []string{"x", "-1"} {
		if _, _, err := e.store.Start(ctx, bad); !errors.Is(err, ErrInvalidLastEventID) {
			t.Errorf("Start(%q) = %v", bad, err)
		}
	}
	from, _, err := e.store.Start(ctx, strconv.FormatInt(first, 10))
	if err != nil || from.Seq() != first {
		t.Fatalf("from = %v %v", from, err)
	}

	audience, err := e.store.Audience(ctx, ada)
	if err != nil {
		t.Fatal(err)
	}
	seqs := func(page []Event) []int64 {
		out := []int64{}
		for _, e := range page {
			out = append(out, e.Seq)
		}
		return out
	}
	page, to, held, err := e.store.Next(ctx, audience, Filter{}, from, 1)
	if err != nil || !reflect.DeepEqual(seqs(page), []int64{second}) || to.Seq() != second || held {
		t.Errorf("a full page = %v %v %v %v", seqs(page), to, held, err)
	}
	page, to, held, err = e.store.Next(ctx, audience, Filter{Types: []string{TypeDashboardVersionCreated}}, from, 10)
	if err != nil || !reflect.DeepEqual(seqs(page), []int64{second, third}) || to != head || held {
		t.Errorf("the rest = %v %v %v %v", seqs(page), to, held, err)
	}

	named, err := e.store.FoldersBetween(ctx, from, head)
	if err != nil || len(named) != 1 {
		t.Fatalf("folders since the first row = %v %v, want General once", named, err)
	}
	e.d.Exec(t, `UPDATE activity SET folder_id = NULL WHERE seq = $1`, second)
	if got, err := e.store.FoldersBetween(ctx, from, head); err != nil || !reflect.DeepEqual(got, named) {
		t.Errorf("folders with a row that has none = %v %v, want %v", got, err, named)
	}
	e.d.Exec(t, `UPDATE activity SET folder_id = $2 WHERE seq = $1`, second, named[0])
	if got, err := e.store.FoldersBetween(ctx, head, head); err != nil || len(got) != 0 {
		t.Errorf("folders when nothing came after = %v %v", got, err)
	}

	older, err := connect(t, e.d).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = older.Rollback(context.Background()) }()
	if _, err := older.Exec(ctx, `SELECT pg_current_xact_id()`); err != nil {
		t.Fatal(err)
	}
	fourth := e.add(t, entry)
	page, to, held, err = e.store.Next(ctx, audience, Filter{}, head, 10)
	if err != nil || len(page) != 0 || to != head || !held {
		t.Errorf("behind an open transaction = %v %v %v %v, want nothing yet and held", seqs(page), to, held, err)
	}
	if got, _, err := e.store.List(ctx, audience, Filter{}, "", 10); err != nil || !reflect.DeepEqual(seqs(got), []int64{third, second, first}) {
		t.Errorf("list behind an open transaction = %v %v", seqs(got), err)
	}
	if err := older.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	page, to, held, err = e.store.Next(ctx, audience, Filter{}, head, 10)
	if err != nil || !reflect.DeepEqual(seqs(page), []int64{fourth}) || to.Seq() != fourth || held {
		t.Errorf("after it ends = %v %v %v %v", seqs(page), to, held, err)
	}
	if _, _, err := e.store.List(ctx, audience, Filter{}, "bad", 10); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("list with a bad cursor = %v", err)
	}

	e.d.Exec(t, `ALTER TABLE activity RENAME TO gone`)
	if _, _, err := e.store.Start(ctx, ""); err == nil || !strings.HasPrefix(err.Error(), "get activity head:") {
		t.Errorf("start = %v", err)
	}
	if _, _, err := e.store.Start(ctx, "1"); err == nil || !strings.HasPrefix(err.Error(), "get activity position:") {
		t.Errorf("start after = %v", err)
	}
	if _, _, _, err := e.store.Next(ctx, audience, Filter{}, head, 10); err == nil {
		t.Error("next without a table succeeded")
	}
	if _, err := e.store.FoldersBetween(ctx, from, head); err == nil {
		t.Error("folders without a table succeeded")
	}
}

type keptFor time.Duration

func (k keptFor) For(context.Context) (config.WorkspaceSettings, error) {
	return config.WorkspaceSettings{ActivityRetention: time.Duration(k)}, nil
}

type unreadSettings struct{}

func (unreadSettings) For(context.Context) (config.WorkspaceSettings, error) {
	return config.WorkspaceSettings{}, errors.New("unread")
}

func TestPruningDoesNothingWhenTheRetentionCannotBeRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.d.Exec(t, `INSERT INTO activity (workspace_id, type, target_kind, target_id, actor_kind, actor_id, actor_name, created_at)
VALUES ($1, 'dashboard.created', 'dashboard', gen_random_uuid(), 'user', gen_random_uuid(), 'X', now() - interval '400 days')`, workspace.DefaultID)
	if err := PruneJob(e.d.DB, unreadSettings{})(t.Context()); err == nil {
		t.Fatal("the job ran without a retention")
	}
	if n := scalar[int](t, e.d, `SELECT count(*) FROM activity`); n != 1 {
		t.Errorf("%d rows left, want the old one kept", n)
	}
}

func TestPruningDeletesOnlyRowsOlderThanTheCutoffInBatches(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.d.Exec(t, `INSERT INTO activity (workspace_id, type, target_kind, target_id, actor_kind, actor_id, actor_name, created_at)
SELECT $1, 'dashboard.created', 'dashboard', gen_random_uuid(), 'user', gen_random_uuid(), 'X', now() - make_interval(days => 10 + n)
FROM generate_series(1, 5) n`, workspace.DefaultID)
	e.d.Exec(t, `INSERT INTO activity (workspace_id, type, target_kind, target_id, actor_kind, actor_id, actor_name) VALUES ($1, 'dashboard.created', 'dashboard', gen_random_uuid(), 'user', gen_random_uuid(), 'X')`, workspace.DefaultID)
	if n, err := prune(t.Context(), e.d.Queries(), time.Now().Add(-11*24*time.Hour-time.Hour), 2); err != nil || n != 4 {
		t.Errorf("pruned %d, %v; want the 4 rows older than 11 days", n, err)
	}
	if err := PruneJob(e.d.DB, keptFor(24*time.Hour))(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := scalar[int](t, e.d, `SELECT count(*) FROM activity`); n != 1 {
		t.Errorf("%d rows left, want the fresh one", n)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if n, err := prune(canceled, e.d.Queries(), time.Now(), 2); n != 0 || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled prune = %d, %v", n, err)
	}
	e.d.Exec(t, `ALTER TABLE activity RENAME TO gone`)
	if err := PruneJob(e.d.DB, keptFor(time.Hour))(t.Context()); err == nil || !strings.HasPrefix(err.Error(), "prune activity:") {
		t.Errorf("prune without a table = %v", err)
	}
}

func TestAdministrativeChangesAreLoggedWithWhatChanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user(t, "Ada", auth.RoleAdmin)
	account := dbsqlc.ServiceAccount{ID: uid(t, "0190a0b0-0000-7000-8000-0000000000cc"), Name: "ci", Role: string(auth.RoleViewer)}
	promoted := account
	promoted.Role, promoted.TakesRuns, promoted.TakesA2aTasks = string(auth.RoleEditor), true, true
	renamed := account
	renamed.Name, renamed.Description = "ci2", "nightly"
	keyID := uid(t, "0190a0b0-0000-7000-8000-0000000000dd")
	expires := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	expiring := dbsqlc.CreateServiceAccountKeyRow{ID: keyID, Name: "deploy", ExpiresAt: pgtype.Timestamptz{Time: expires, Valid: true}}
	released := dbsqlc.CreateServiceAccountKeyRow{ID: keyID, Name: "release"}
	ctx := actor.WithRun(t.Context(), "0190a0b0-0000-7000-8000-0000000000ee")
	err := e.d.InTx(ctx, func(q *dbsqlc.Queries) error {
		c := AuthChanges{}
		return errors.Join(
			c.RoleChanged(ctx, q, ada, auth.RoleChange{UserID: uid(t, ada.ID), Name: "Ada", From: auth.RoleEditor, To: auth.RoleAdmin, Source: "oidc"}),
			c.ServiceAccountCreated(ctx, q, ada, account),
			c.ServiceAccountUpdated(ctx, q, ada, account, account),
			c.ServiceAccountUpdated(ctx, q, ada, account, promoted),
			c.ServiceAccountUpdated(ctx, q, ada, account, renamed),
			c.KeyCreated(ctx, q, ada, account, dbsqlc.CreateServiceAccountKeyRow{ID: keyID, Name: "deploy", ExpiresAt: pgtype.Timestamptz{Time: expires, Valid: true}}),
			c.KeyCreated(ctx, q, ada, account, dbsqlc.CreateServiceAccountKeyRow{ID: keyID, Name: "forever"}),
			c.KeyUpdated(ctx, q, ada, account, expiring, expiring),
			c.KeyUpdated(ctx, q, ada, account, expiring, released),
			c.KeyUpdated(ctx, q, ada, account, released, expiring),
			c.KeyRevoked(ctx, q, ada, account, keyID, "deploy"),
			c.ServiceAccountDeleted(ctx, q, ada, account),
			DomainChange(ctx, q, ada, TypeOutboundDomainAdded, "example.com"),
		)
	})
	if err != nil {
		t.Fatal(err)
	}
	key := keyID.String()
	want := []storedRow{
		{TypeUserRoleChanged, "", map[string]any{"name": "Ada", "from_role": "editor", "to_role": "admin", "manual": false, "source": "oidc"}},
		{TypeServiceAccountCreated, "", map[string]any{"name": "ci", "role": "viewer", "takes_runs": false, "takes_a2a_tasks": false}},
		{TypeServiceAccountUpdated, "", map[string]any{"name": "ci", "role": map[string]any{"from": "viewer", "to": "editor"}, "takes_runs": map[string]any{"from": false, "to": true}, "takes_a2a_tasks": map[string]any{"from": false, "to": true}}},
		{TypeServiceAccountUpdated, "", map[string]any{"name": "ci2", "renamed": map[string]any{"from": "ci", "to": "ci2"}, "description_changed": true}},
		{TypeServiceAccountKeyCreated, "", map[string]any{"name": "ci", "key_id": key, "key_name": "deploy", "expires_at": "2027-01-02T03:04:05Z"}},
		{TypeServiceAccountKeyCreated, "", map[string]any{"name": "ci", "key_id": key, "key_name": "forever"}},
		{TypeServiceAccountKeyUpdated, "", map[string]any{"name": "ci", "key_id": key, "key_name": "release", "renamed": map[string]any{"from": "deploy", "to": "release"}, "expiry": map[string]any{"from": "2027-01-02T03:04:05Z", "to": nil}}},
		{TypeServiceAccountKeyUpdated, "", map[string]any{"name": "ci", "key_id": key, "key_name": "deploy", "renamed": map[string]any{"from": "release", "to": "deploy"}, "expiry": map[string]any{"from": nil, "to": "2027-01-02T03:04:05Z"}}},
		{TypeServiceAccountKeyRevoked, "", map[string]any{"name": "ci", "key_id": key, "key_name": "deploy"}},
		{TypeServiceAccountDeleted, "", map[string]any{"name": "ci"}},
		{TypeOutboundDomainAdded, "", map[string]any{"domain": "example.com"}},
	}
	if got := e.rows(t); !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %+v\nwant %+v", got, want)
	}
	if target := scalar[string](t, e.d, `SELECT target_id::text || ' ' || run_id::text FROM activity WHERE type = 'outbound_domain.added'`); target != DomainID("example.com").String()+" 0190a0b0-0000-7000-8000-0000000000ee" {
		t.Errorf("domain row = %s", target)
	}
	if DomainID("example.com") == DomainID("example.org") {
		t.Error("two domains share an id")
	}
	if Changed(1, 1) != nil || *Changed("a", "b") != (Change[string]{From: "a", To: "b"}) {
		t.Error("Changed reports only a difference")
	}
	if got := e.d.AuditEvents(t, "outbound_domain.add"); len(got) != 1 || got[0].Data["domain"] != "example.com" {
		t.Errorf("domain audit = %+v", got)
	}
}

type inboxWorld struct {
	ann, bob, ada                 auth.Principal
	dash                          string
	mention, reply, failed, owned int64
	chat, first, second, asked    string
}

func (e *env) inboxWorld(t *testing.T) inboxWorld {
	w := inboxWorld{ann: e.user(t, "Ann", auth.RoleEditor), bob: e.user(t, "Bob", auth.RoleEditor), ada: e.user(t, "Ada", auth.RoleAdmin)}
	w.dash = e.dashboard(t, pgtype.UUID{}, "Checkout", w.bob)
	dash := uid(t, w.dash)
	other := e.dashboard(t, pgtype.UUID{}, "Payments", w.bob)
	obs := e.observation(t, "Outage", w.bob)
	insert := func(query string, args ...any) string {
		return scalar[string](t, e.d, query+` RETURNING id::text`, args...)
	}
	conversation := insert(`INSERT INTO conversations (workspace_id, subject_kind, dashboard_id, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'dashboard', $1, 'shared')`, w.dash)
	root := func(body string, p auth.Principal) string {
		return insert(`INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'user', $2, $3, $4)`, conversation, p.ID, p.Name, body)
	}
	failedRun := func(kind, intent, origin string, dashboard any, input map[string]any, failure any) string {
		encoded, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		return insert(`INSERT INTO runs (workspace_id, requested_by_kind, requested_by_id, requested_by_name, state, kind, intent, origin, dashboard_id, input, subject_observation_id, error)
			VALUES ('00000000-0000-0000-0000-000000000001', 'user', $1, 'Ann', 'failed', $2, $3, $4, $5, $6::jsonb - 'subject_observation_id', ($6::jsonb ->> 'subject_observation_id')::uuid, $7)`, w.ann.ID, kind, intent, origin, dashboard, string(encoded), failure)
	}

	w.owned = e.add(t, Entry{Type: TypeDashboardCreated, TargetID: dash, Owner: OnDashboard(dash), Actor: by(w.ann)})
	e.add(t, Entry{Type: TypeDashboardCreated, TargetID: uid(t, other), Owner: OnDashboard(uid(t, other)), Actor: by(w.bob)})

	hey := root("hey @[Ann](user:"+w.ann.ID+")\n look  at p99", w.bob)
	first := hey
	w.mention = e.add(t, Entry{Type: TypeThreadMentioned, TargetID: uid(t, first), Owner: OnDashboard(dash), Actor: by(w.bob),
		Data: map[string]any{"message_id": hey, "mentioned": map[string]any{"kind": "user", "id": w.ann.ID}}})

	asked := root("why is p99 high?", w.ann)
	second := asked
	run := insert(`INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', jsonb_build_object('prompt', 'why is p99 high?', 'thread_message_id', $2::uuid), 'user', $1, 'Ann', 'mention')`, w.ann.ID, asked)
	answer := insert(`INSERT INTO messages (workspace_id, conversation_id, thread_id, kind, run_id, author_kind, author_id, author_name, body)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'run', $3, 'user', $4, 'Bob', 'because of GC')`, conversation, asked, run, w.bob.ID)
	w.reply = e.add(t, Entry{Type: TypeThreadReplied, TargetID: uid(t, second), Owner: OnDashboard(dash), Actor: by(w.bob),
		Data: map[string]any{"message_id": answer, "object": map[string]any{"kind": "annotation", "id": w.dash}}})

	runs := []string{
		failedRun("revise", "apply", "user", w.dash, map[string]any{"prompt": "show me the errors in checkout"}, "the datasource timed out"),
		failedRun("revise", "apply", "user", w.dash, map[string]any{"prompt": repairprompt.Prefix + "\n- panel p1 fails"}, nil),
		failedRun("ask", "ask", "user", nil, map[string]any{"prompt": "look into it", "subject_observation_id": obs, "thread_message_id": asked}, "no data"),
		failedRun("ask", "ask", "mention", nil, map[string]any{"prompt": "summarise"}, nil),
	}
	e.d.Exec(t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, ref_kind, ref_id, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, 'block', 'observation', $2, '{}')`, runs[3], obs)
	e.d.Exec(t, `UPDATE runs SET observation_id = $2 WHERE id = $1`, runs[3], obs)
	for i, r := range runs {
		seq := e.add(t, Entry{Type: TypeRunFailed, TargetID: uid(t, r), Owner: General(), Actor: by(w.ann)})
		if i == 0 {
			w.failed = seq
		}
	}

	closed := insert(`INSERT INTO proposals (workspace_id, dashboard_id, state, title, author_kind, author_id, author_name, closed_at, closed_by_kind, closed_by_id, closed_by_name, close_reason)
VALUES ('00000000-0000-0000-0000-000000000001', $1, 'discarded', 'Faster p99', 'user', $2, 'Ann', now(), 'user', $3, 'Bob', 'superseded by v3')`, w.dash, w.ann.ID, w.bob.ID)
	e.add(t, Entry{Type: TypeProposalDiscarded, TargetID: uid(t, closed), Owner: OnDashboard(dash), Actor: by(w.bob)})
	opened := insert(`INSERT INTO proposals (workspace_id, dashboard_id, title, author_kind, author_id, author_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'Add an error panel', 'user', $2, 'Bob')`, w.dash, w.bob.ID)
	e.add(t, Entry{Type: TypeProposalOpened, TargetID: uid(t, opened), Owner: OnDashboard(dash), Actor: by(w.bob)})

	request := insert(`INSERT INTO access_requests (workspace_id, id, dashboard_id, requester_kind, requester_id, requester_name, note, granters) VALUES ((SELECT workspace_id FROM dashboards WHERE id = $1), gen_random_uuid(), $1, 'user', $2, 'Bob', 'need it for on-call', ARRAY[$3::uuid])`, w.dash, w.bob.ID, w.ann.ID)
	e.add(t, Entry{Type: TypeAccessRequestOpened, TargetID: uid(t, request), Owner: OnDashboard(dash), Actor: by(w.bob),
		Data: map[string]any{"object": map[string]any{"kind": "dashboard", "id": w.dash}}})

	source := insert(`INSERT INTO datasources (uid, type, name, config, workspace_id) VALUES ('loki', 'loki', 'Prod Loki', '{}', '00000000-0000-0000-0000-000000000001')`)
	read := "0190a0b0-0000-7000-8000-0000000000ff"
	seq := e.add(t, Entry{Type: TypeDatasourceAccessRequested, TargetID: uid(t, read), Actor: by(w.bob)})
	e.d.Exec(t, `INSERT INTO access_requests (id, datasource_id, requester_kind, requester_id, requester_name, note, granters, activity_seq, workspace_id) VALUES ($1, $2, 'user', $3, 'Bob', 'debugging checkout', '{}', $4, '00000000-0000-0000-0000-000000000001')`, read, source, w.bob.ID, seq)
	w.chat, w.first, w.second, w.asked = conversation, first, second, asked
	return w
}

func items(body InboxJSON) []string {
	out := []string{}
	str := func(s *string) string {
		if s == nil {
			return "-"
		}
		return *s
	}
	for _, i := range body.Items {
		out = append(out, strings.Join([]string{i.Type, str(i.Reason), i.State, str(i.TargetTitle), str(i.Excerpt), str(i.Question)}, " | "))
	}
	return out
}

func TestAnInboxItemNamesTheChatAndThreadItHappenedIn(t *testing.T) {
	e := newEnv(t)
	w := e.inboxWorld(t)
	run := scalar[string](t, e.d, `INSERT INTO runs (workspace_id, requested_by_kind, requested_by_id, requested_by_name, state, kind, intent, origin, conversation_id, message_id, thread_id)
		VALUES ('00000000-0000-0000-0000-000000000001', 'user', $1, 'Ann', 'failed', 'ask', 'ask', 'user', $2, $3, $3) RETURNING id::text`, w.ann.ID, w.chat, w.asked)
	e.add(t, Entry{Type: TypeRunFailed, TargetID: uid(t, run), Owner: General(), Actor: by(w.ann)})

	places := map[string]string{}
	for _, item := range decode[InboxJSON](t, e.do("Ann", http.MethodGet, "/api/v1/inbox", "")).Items {
		place := "-"
		if item.ChatID != nil && item.ThreadID != nil {
			place = *item.ChatID + " " + *item.ThreadID
		} else if item.ChatID != nil || item.ThreadID != nil {
			place = "only one of chat_id and thread_id"
		}
		places[item.Type+" "+item.Target.ID] = place
	}
	named := map[string]string{
		"thread.mentioned " + w.first: w.chat + " " + w.first,
		"thread.replied " + w.second:  w.chat + " " + w.second,
		"run.failed " + run:           w.chat + " " + w.second,
	}
	for key, place := range places {
		want, ok := named[key]
		if !ok {
			want = "-"
		}
		if place != want {
			t.Errorf("%s names %q, want %q", key, place, want)
		}
	}
	for key := range named {
		if _, ok := places[key]; !ok {
			t.Errorf("the inbox lists no %s item", key)
		}
	}

	e.d.Exec(t, `ALTER TABLE conversations RENAME TO gone_conversations`)
	audience := folders.Audience{ReaderID: uid(t, w.ann.ID)}
	err := e.store.describeInbox(t.Context(), audience, []InboxItem{{Event: Event{Type: TypeThreadReplied, TargetID: w.second}}})
	if err == nil || !strings.HasPrefix(err.Error(), "list inbox places:") {
		t.Errorf("describing an item when the thread map cannot be read = %v", err)
	}
}

func TestTheInboxListsWhatNeedsEachUserWithItsText(t *testing.T) {
	e := newEnv(t)
	e.inboxWorld(t)
	forYou := []string{
		"access_request.opened | access_request | unread | Checkout | need it for on-call | -",
		"proposal.opened | proposal | unread | Add an error panel | - | -",
		"proposal.discarded | proposal_closed | unread | Faster p99 | superseded by v3 | -",
		"run.failed | run_failed | unread | Outage | - | -",
		"run.failed | run_failed | unread | Outage | no data | why is p99 high?",
		"run.failed | run_failed | unread | Checkout | - | a panel repair",
		"run.failed | run_failed | unread | Checkout | the datasource timed out | show me the errors in checkout",
		"thread.replied | reply | unread | Checkout | because of GC | why is p99 high?",
		"thread.mentioned | mention | unread | Checkout | hey @Ann look at p99 | -",
	}
	ann := decode[InboxJSON](t, e.do("Ann", http.MethodGet, "/api/v1/inbox", ""))
	if got := items(ann); !reflect.DeepEqual(got, forYou) || ann.UnreadCount != 9 || ann.NextCursor != nil {
		t.Errorf("Ann's inbox (%d unread) =\n%s\nwant\n%s", ann.UnreadCount, strings.Join(got, "\n"), strings.Join(forYou, "\n"))
	}
	for _, c := range []struct {
		as, query string
		want      []string
	}{
		{"Ann", "view=mentions", forYou[7:]},
		{"Ann", "view=proposals", forYou[1:3]},
		{"Ann", "view=everything&limit=100", append(slices.Clone(forYou), "dashboard.created | - | unread | Payments | - | -")},
		{"Ada", "", []string{
			"datasource_access.requested | datasource_access | unread | Prod Loki | debugging checkout | -",
			"proposal.opened | proposal | unread | Add an error panel | - | -",
		}},
		{"Bob", "", []string{}},
	} {
		if got := items(decode[InboxJSON](t, e.do(c.as, http.MethodGet, "/api/v1/inbox?"+c.query, ""))); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %s =\n%s\nwant\n%s", c.as, c.query, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
	}

	var paged []string
	target := "/api/v1/inbox?limit=4"
	for pages := 0; pages < 5; pages++ {
		page := decode[InboxJSON](t, e.do("Ann", http.MethodGet, target, ""))
		paged = append(paged, items(page)...)
		if page.NextCursor == nil {
			break
		}
		target = "/api/v1/inbox?limit=4&cursor=" + *page.NextCursor
	}
	if !reflect.DeepEqual(paged, forYou) {
		t.Errorf("paged inbox = %v", paged)
	}
}

func TestTheInboxShowsTheFirstLineOfTheQuestionARunWaitsOnUntilItIsAnswered(t *testing.T) {
	e := newEnv(t)
	ann, bob := e.user(t, "Ann", auth.RoleEditor), e.user(t, "Bob", auth.RoleEditor)
	chat := scalar[string](t, e.d, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ('00000000-0000-0000-0000-000000000001', 'home', 'private', 'user', $1) RETURNING id::text`, ann.ID)
	run := scalar[string](t, e.d, `INSERT INTO runs (workspace_id, requested_by_kind, requested_by_id, requested_by_name, state, kind, intent, origin, conversation_id, input)
		VALUES ('00000000-0000-0000-0000-000000000001', 'user', $1, 'Ann', 'input_required', 'ask', 'ask', 'user', $2, '{"prompt":"why is checkout slow?"}') RETURNING id::text`, ann.ID, chat)
	message := scalar[string](t, e.d, `INSERT INTO messages (workspace_id, conversation_id, kind, run_id, author_kind, author_id, author_name, body)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'run', $2, 'user', $3, 'Ann', E'Which region?\n- EU: Customers\n- US: Tests') RETURNING id::text`, chat, run, ann.ID)
	question := scalar[string](t, e.d, `INSERT INTO run_questions (workspace_id, run_id, message_id, questions, expires_at) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, '[]', now() + interval '1 day') RETURNING id::text`, run, message)
	e.add(t, Entry{Type: TypeRunInputRequested, TargetID: uid(t, run), Owner: General(), Actor: by(ann), Data: map[string]any{"question_id": question}})

	inbox := func(as string) []string {
		return items(decode[InboxJSON](t, e.do(as, http.MethodGet, "/api/v1/inbox", "")))
	}
	if got, want := inbox("Ann"), []string{"run.input_requested | question | unread | - | Which region? | why is checkout slow?"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the inbox of the person asked = %q, want %q", got, want)
	}
	if got := inbox("Bob"); len(got) != 0 {
		t.Errorf("Bob's inbox = %q", got)
	}
	elsewhere := []InboxItem{{Event: Event{Type: TypeRunInputRequested, TargetID: run}, Reason: ReasonQuestion}}
	if err := e.store.describeInbox(t.Context(), folders.Audience{ReaderID: uid(t, bob.ID)}, elsewhere); err != nil || elsewhere[0].Excerpt != "" {
		t.Errorf("a question from someone else's private chat reads %q, %v", elsewhere[0].Excerpt, err)
	}

	e.d.Exec(t, `UPDATE run_questions SET state = 'answered', reply = 'EU', answered_by_id = $2, answered_by_name = 'Ann', settled_at = now() WHERE run_id = $1`, run, ann.ID)
	if got := inbox("Ann"); len(got) != 0 {
		t.Errorf("the inbox after the answer = %q", got)
	}
}

func TestAnAccessRequestItemFollowsItsDecisionAndItsDatasource(t *testing.T) {
	e := newEnv(t)
	e.inboxWorld(t)
	access := func(as, query string) []string {
		t.Helper()
		out := []string{}
		for _, item := range items(decode[InboxJSON](t, e.do(as, http.MethodGet, "/api/v1/inbox?"+query, ""))) {
			if strings.Contains(item, "access") {
				out = append(out, item)
			}
		}
		return out
	}
	opened := scalar[int64](t, e.d, `SELECT seq FROM activity WHERE type = 'access_request.opened'`)
	if rec := e.do("Ann", http.MethodPut, fmt.Sprintf("/api/v1/inbox/items/%d", opened), `{"done":true}`); rec.Code != http.StatusNoContent {
		t.Fatalf("done = %d %s", rec.Code, rec.Body)
	}
	finished := []string{"access_request.opened | access_request | done | Checkout | need it for on-call | -"}
	for _, step := range []struct {
		decision string
		want     []string
	}{
		{"NULL", finished},
		{"'expired'", finished},
		{"'granted'", []string{}},
	} {
		e.d.Exec(t, `UPDATE access_requests SET decision = `+step.decision+`, decided_at = CASE WHEN `+step.decision+` IS NULL THEN NULL ELSE now() END WHERE target_kind = 'dashboard'`)
		if got := access("Ann", "filter=done"); !reflect.DeepEqual(got, step.want) {
			t.Errorf("Ann's done items with decision %s = %v, want %v", step.decision, got, step.want)
		}
	}
	if got := access("Ann", ""); len(got) != 0 {
		t.Errorf("Ann's open access items = %v", got)
	}

	asked := []string{"datasource_access.requested | datasource_access | unread | Prod Loki | debugging checkout | -"}
	for _, step := range []struct {
		change string
		want   []string
	}{
		{`UPDATE access_requests SET decision = 'declined', decided_at = now() WHERE target_kind = 'datasource'`, []string{}},
		{`UPDATE access_requests SET decision = NULL, decided_at = NULL WHERE target_kind = 'datasource'`, asked},
		{`DELETE FROM datasources WHERE uid = 'loki'`, []string{}},
	} {
		e.d.Exec(t, step.change)
		if got := access("Ada", ""); !reflect.DeepEqual(got, step.want) {
			t.Errorf("after %s Ada's access items = %v, want %v", step.change, got, step.want)
		}
	}
}

func TestReadingMarkingAndFinishingInboxItems(t *testing.T) {
	e := newEnv(t)
	w := e.inboxWorld(t)
	inbox := func(query string) InboxJSON {
		return decode[InboxJSON](t, e.do("Ann", http.MethodGet, "/api/v1/inbox?"+query, ""))
	}
	states := func(body InboxJSON) map[string]int {
		out := map[string]int{}
		for _, i := range body.Items {
			out[i.State]++
		}
		return out
	}
	set := func(seq int64, body string) {
		t.Helper()
		if rec := e.do("Ann", http.MethodPut, fmt.Sprintf("/api/v1/inbox/items/%d", seq), body); rec.Code != http.StatusNoContent {
			t.Fatalf("PUT %s = %d %s", body, rec.Code, rec.Body)
		}
	}

	latest := inbox("").Items[0].Seq
	if rec := e.do("Ann", http.MethodPost, "/api/v1/inbox/read", fmt.Sprintf(`{"seq":%d}`, latest)); rec.Code != http.StatusNoContent {
		t.Fatalf("mark read = %d %s", rec.Code, rec.Body)
	}
	if got := inbox(""); got.UnreadCount != 0 || !reflect.DeepEqual(states(got), map[string]int{"read": 9}) {
		t.Errorf("after reading = %d unread, %v", got.UnreadCount, states(got))
	}
	if rec := e.do("Ann", http.MethodPost, "/api/v1/inbox/read", fmt.Sprintf(`{"seq":%d}`, w.mention)); rec.Code != http.StatusNoContent {
		t.Fatalf("reading an older item = %d", rec.Code)
	}
	if got := inbox("filter=unread"); len(got.Items) != 0 {
		t.Errorf("the read position moved back: %v", items(got))
	}

	set(w.mention, `{"unread":true}`)
	set(w.reply, `{"done":true}`)
	set(w.failed, `{"done":true}`)
	set(w.failed, `{"done":false}`)
	if got := inbox("filter=unread"); got.UnreadCount != 1 || len(got.Items) != 1 || got.Items[0].Seq != w.mention {
		t.Errorf("unread = %d %v", got.UnreadCount, items(got))
	}
	if got := inbox("filter=done"); len(got.Items) != 1 || got.Items[0].Seq != w.reply || got.Items[0].State != "done" {
		t.Errorf("done = %v", items(got))
	}
	if got := inbox(""); len(got.Items) != 8 || !reflect.DeepEqual(states(got), map[string]int{"read": 7, "unread": 1}) {
		t.Errorf("open = %v", states(got))
	}
	set(w.reply, `{"unread":true}`)
	if got := inbox("filter=unread"); len(got.Items) != 2 {
		t.Errorf("marking a done item unread brings it back: %v", items(got))
	}

	e.users["Key"] = auth.Principal{Kind: auth.KindServiceAccount, ID: w.bob.ID, Role: auth.RoleAdmin}
	session := `{"error":"the inbox belongs to a signed-in user; service-account keys have none","code":"user_session_required"}`
	positive := `{"error":"seq must be a positive integer","code":"invalid_request"}`
	unknown := `{"error":"no activity has that seq","code":"unknown_seq"}`
	exactlyOne := `{"error":"send exactly one of unread and done, each true or false","code":"invalid_request"}`
	for _, c := range []struct {
		as, method, target, body string
		status                   int
		want                     string
	}{
		{"Key", "GET", "/api/v1/inbox", "", 403, session},
		{"Key", "POST", "/api/v1/inbox/read", `{"seq":1}`, 403, session},
		{"Ann", "GET", "/api/v1/inbox?view=all", "", 400, `{"error":"view must be for_you, everything, proposals or mentions","code":"invalid_view"}`},
		{"Ann", "GET", "/api/v1/inbox?filter=all", "", 400, `{"error":"filter must be open, unread or done","code":"invalid_filter"}`},
		{"Ann", "GET", "/api/v1/inbox?limit=01", "", 400, `{"error":"limit must be an integer from 1 to 100","code":"invalid_limit"}`},
		{"Ann", "GET", "/api/v1/inbox?cursor=bad", "", 400, `{"error":"cursor is not valid","code":"invalid_cursor"}`},
		{"Ann", "POST", "/api/v1/inbox/read", `nope`, 400, `{"error":"request body is not valid JSON; send one JSON object","code":"invalid_request"}`},
		{"Ann", "POST", "/api/v1/inbox/read", `{}`, 400, positive},
		{"Ann", "POST", "/api/v1/inbox/read", `{"seq":0}`, 400, positive},
		{"Ann", "POST", "/api/v1/inbox/read", `{"seq":999999}`, 422, unknown},
		{"Ann", "PUT", "/api/v1/inbox/items/0", `{"done":true}`, 400, positive},
		{"Ann", "PUT", "/api/v1/inbox/items/x", `{"done":true}`, 400, positive},
		{"Ann", "PUT", "/api/v1/inbox/items/1", `nope`, 400, `{"error":"request body is not valid JSON; send one JSON object","code":"invalid_request"}`},
		{"Ann", "PUT", "/api/v1/inbox/items/1", `{}`, 400, exactlyOne},
		{"Ann", "PUT", "/api/v1/inbox/items/1", `{"done":true,"unread":false}`, 400, exactlyOne},
		{"Ann", "PUT", "/api/v1/inbox/items/999999", `{"done":true}`, 422, unknown},
		{"Ann", "PUT", "/api/v1/inbox/items/999999", `{"unread":true}`, 422, unknown},
	} {
		wantBody(t, e.do(c.as, c.method, c.target, c.body), c.status, c.want)
	}

	ctx := t.Context()
	key := e.users["Key"]
	stranger := auth.Principal{Kind: auth.KindUser, ID: "me", Role: auth.RoleViewer}
	if _, err := e.store.Inbox(ctx, key, ViewForYou, TriageOpen, "", 10); !errors.Is(err, ErrUserOnly) {
		t.Errorf("inbox of a key = %v", err)
	}
	if _, err := e.store.Inbox(ctx, stranger, ViewForYou, TriageOpen, "", 10); !errors.Is(err, folders.ErrForbidden) {
		t.Errorf("inbox of a malformed id = %v", err)
	}
	if _, err := e.store.Inbox(ctx, w.ann, ViewForYou, TriageOpen, "bad", 10); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("inbox with a bad cursor = %v", err)
	}
	for name, fn := range map[string]func(auth.Principal) error{
		"MarkRead":      func(p auth.Principal) error { return e.store.MarkRead(ctx, p, w.owned) },
		"SetItemDone":   func(p auth.Principal) error { return e.store.SetItemDone(ctx, p, w.owned, true) },
		"SetItemUnread": func(p auth.Principal) error { return e.store.SetItemUnread(ctx, p, w.owned, true) },
	} {
		if err := fn(key); !errors.Is(err, ErrUserOnly) {
			t.Errorf("%s by a key = %v", name, err)
		}
		if err := fn(stranger); !errors.Is(err, folders.ErrForbidden) {
			t.Errorf("%s by a malformed id = %v", name, err)
		}
	}

	e.d.Exec(t, `ALTER TABLE user_inbox_items RENAME TO gone`)
	internal := `{"error":"internal error","code":"internal"}`
	wantBody(t, e.do("Ann", http.MethodGet, "/api/v1/inbox", ""), 500, internal)
	wantBody(t, e.do("Ann", http.MethodPut, fmt.Sprintf("/api/v1/inbox/items/%d", w.owned), `{"done":true}`), 500, internal)
	wantBody(t, e.do("Ann", http.MethodPut, fmt.Sprintf("/api/v1/inbox/items/%d", w.owned), `{"unread":true}`), 500, internal)
	wantBody(t, e.do("Ann", http.MethodPost, "/api/v1/inbox/read", fmt.Sprintf(`{"seq":%d}`, w.owned)), 500, internal)
	e.d.Exec(t, `ALTER TABLE activity RENAME TO gone_activity`)
	wantBody(t, e.do("Ann", http.MethodPost, "/api/v1/inbox/read", `{"seq":1}`), 500, internal)
	wantBody(t, e.do("Ann", http.MethodPut, "/api/v1/inbox/items/1", `{"done":true}`), 500, internal)
	wantBody(t, e.do("Ann", http.MethodPut, "/api/v1/inbox/items/1", `{"unread":true}`), 500, internal)
}

func TestTheTimeOfAPositionIsItsRowsAndAPrunedRowHasNone(t *testing.T) {
	e := newEnv(t)
	ada := e.user(t, "Ada", auth.RoleAdmin)
	dash := uid(t, e.dashboard(t, pgtype.UUID{}, "Checkout", ada))
	seq := e.add(t, Entry{Type: TypeDashboardVersionCreated, TargetID: dash, Owner: OnDashboard(dash), Actor: by(ada)})
	want := scalar[time.Time](t, e.d, `SELECT created_at FROM activity WHERE seq = $1`, seq)

	head, _, err := e.store.Start(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if at, found, err := e.store.CreatedAt(t.Context(), head); err != nil || !found || !at.Equal(want) {
		t.Errorf("CreatedAt = %v %v %v, want %v", at, found, err, want)
	}
	if _, found, err := e.store.CreatedAt(t.Context(), At(1, seq+1000)); err != nil || found {
		t.Errorf("CreatedAt of a missing row = %v %v, want not found", found, err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := e.store.CreatedAt(canceled, head); err == nil {
		t.Error("CreatedAt on a canceled context returned no error")
	}
}

func TestASavedAnswerNamesItsRunAndEveryOtherTypeItsOwnKind(t *testing.T) {
	t.Parallel()
	if got := targetKind(TypeFindingCreated); got != "run" {
		t.Errorf("finding.created targets %s, want run", got)
	}
	if got := targetKind(TypeObservationMoved); got != "observation" {
		t.Errorf("observation.moved targets %s, want observation", got)
	}
}

func TestTheAPIListsTheTypesThatWakeAgents(t *testing.T) {
	doc, err := api.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for schema, want := range map[string][]string{
		"ActivityType":       Types(),
		"WakingActivityType": slices.DeleteFunc(Types(), func(t string) bool { return !WakesAgents(t) }),
	} {
		var got []string
		for _, v := range doc.Components.Schemas[schema].Value.Enum {
			got = append(got, v.(string))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", schema, got, want)
		}
	}
}
