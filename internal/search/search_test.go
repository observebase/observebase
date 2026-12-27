package search

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/links"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

func TestParseQuerySplitsHyphenatedWordsAndKeepsATrailingPrefix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		want Query
	}{
		{"  cpu  ", Query{Words: "cpu"}},
		{"cpu", Query{Words: "cpu", Prefix: "cpu"}},
		{"c", Query{Words: "c"}},
		{"error-rate", Query{Words: "error rate", Prefix: "rate"}},
		{"-error-rate cpu", Query{Words: `-"error rate" cpu`, Prefix: "cpu"}},
		{`"error-rate`, Query{Words: `"error rate`}},
		{`"x -error-rate"`, Query{Words: `"x -error rate"`}},
		{`-"a-b" cpu`, Query{Words: `-"a b" cpu`, Prefix: "cpu"}},
		{"p99-5", Query{Words: "p99-5"}},
		{"cpu -mem", Query{Words: "cpu -mem"}},
		{"Größe", Query{Words: "Größe", Prefix: "Größe"}},
	}
	for _, c := range cases {
		if got, err := ParseQuery(c.raw); err != nil || got != c.want {
			t.Errorf("ParseQuery(%q) = %+v, %v; want %+v", c.raw, got, err, c.want)
		}
	}
	refusals := map[string]string{
		"":                       "q must be 1 to 200 characters",
		"   ":                    "q must be 1 to 200 characters",
		strings.Repeat("a", 201): "q must be 1 to 200 characters",
		"cpu\x01":                "q must not contain control characters",
		"-cpu":                   "q needs a word to search for",
		"--- !!":                 "q needs a word to search for",
	}
	for raw, want := range refusals {
		if _, err := ParseQuery(raw); err == nil || err.Error() != want {
			t.Errorf("ParseQuery(%q) = %v, want %q", raw, err, want)
		}
	}
}

func TestSegmentsMarkMatchesAndCollapseSpace(t *testing.T) {
	t.Parallel()
	cases := []struct {
		headline string
		want     []Segment
	}{
		{"", []Segment{}},
		{"\x02cpu\x03 usage  is\n high", []Segment{{"cpu", true}, {" usage is high", false}}},
		{"a\x02b\x03\x02c\x03", []Segment{{"a", false}, {"bc", true}}},
		{strings.Repeat("x", 301), []Segment{{strings.Repeat("x", 300), false}}},
	}
	for _, c := range cases {
		if got := Segments(c.headline); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Segments(%q) = %+v", c.headline, got)
		}
	}
	if got := PlainText([]Segment{{" cpu", true}, {" usage ", false}}); got != "cpu usage" {
		t.Errorf("PlainText = %q", got)
	}
}

func TestACursorRoundTripsAndRefusesWhatItDidNotWrite(t *testing.T) {
	t.Parallel()
	asOf := time.Date(2026, 1, 2, 3, 4, 5, 6_000_000, time.UTC)
	if got, offset, err := decodeCursor(encodeCursor(asOf, 40)); err != nil || !got.Equal(asOf) || offset != 40 {
		t.Errorf("round trip = %v %d %v", got, offset, err)
	}
	for _, raw := range []string{"!!!", "bm9wZQ", `{"a":0,"o":0}`, `{"a":1,"o":-1}`, `{"a":1,"o":200}`} {
		cursor := raw
		if strings.HasPrefix(raw, "{") {
			cursor = base64.RawURLEncoding.EncodeToString([]byte(raw))
		}
		if _, _, err := decodeCursor(cursor); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("decodeCursor(%s) = %v", raw, err)
		}
	}
}

type env struct {
	t      *testing.T
	d      *dbtest.Database
	engine *gin.Engine
	users  map[string]auth.Principal
}

func newEnv(t *testing.T) *env {
	d := dbtest.New(t)
	e := &env{t: t, d: d, engine: gin.New(), users: map[string]auth.Principal{}}
	group := e.engine.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.users[c.GetHeader("X-As")]))
	})
	NewHandler(New(d.DB, folders.NewAccess(d.DB), links.Base{}), slog.Default()).Register(auth.NewRoutes(group))
	e.users["Ed"] = auth.Principal{Kind: auth.KindUser, ID: e.scalar(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('t', 'ed', 'ed@example.com', 'Ed') RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, 'editor' FROM u) SELECT id::text FROM u`), Role: auth.RoleEditor}
	return e
}

func (e *env) scalar(query string, args ...any) string {
	e.t.Helper()
	conn, err := pgx.Connect(e.t.Context(), e.d.URL())
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var v string
	if err := conn.QueryRow(e.t.Context(), query, args...).Scan(&v); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
	return v
}

func (e *env) dashboard(title, folder string) string {
	id := e.scalar(`INSERT INTO dashboards (workspace_id, title, folder_id, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
VALUES ('00000000-0000-0000-0000-000000000001', $1, coalesce(nullif($2, '')::uuid, general_folder_id()), 1, 'user', gen_random_uuid(), 'Seed', 'direct') RETURNING id::text`, title, folder)
	e.d.Exec(e.t, `INSERT INTO dashboard_versions (workspace_id, dashboard_id, version, spec, summary, author_kind, author_id, author_name)
VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, jsonb_build_object('title', $2::text, 'panels', jsonb_build_array(jsonb_build_object('title', 'checkout p99'))), 'first', 'user', gen_random_uuid(), 'Seed')`, id, title)
	return id
}

const defaultWorkspace = "00000000-0000-0000-0000-000000000001"

func (e *env) conversation(subjectKind, subject, visibility string) string {
	return e.scalar(`INSERT INTO conversations (workspace_id, subject_kind, dashboard_id, observation_id, visibility, owner_kind, owner_id)
VALUES ($1, $2::text, CASE WHEN $2::text = 'dashboard' THEN nullif($3::text, '')::uuid END, CASE WHEN $2::text = 'observation' THEN nullif($3::text, '')::uuid END, $4::text,
  CASE WHEN $4::text = 'private' THEN 'user' END, CASE WHEN $4::text = 'private' THEN $5::uuid END) RETURNING id::text`,
		defaultWorkspace, subjectKind, subject, visibility, e.users["Ed"].ID)
}

func (e *env) message(conversation, body, root, refs, state string) string {
	return e.scalar(`INSERT INTO messages (workspace_id, conversation_id, thread_id, kind, state, body, refs, author_kind, author_id, author_name)
VALUES ($1, $2, nullif($3::text, '')::uuid, 'message', $4::text, $5, $6::jsonb, 'user', gen_random_uuid(), 'Ed') RETURNING id::text`,
		defaultWorkspace, conversation, root, state, body, refs)
}

func (e *env) search(as, query string) (int, listJSON, string) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search?"+query, nil)
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	var body listJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body, rec.Body.String()
}

func TestSearchFindsEachKindOnlyWhereTheCallerMayLook(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	general := e.scalar(`SELECT id::text FROM folders WHERE general`)
	dash := e.dashboard("Checkout Latency", "")
	e.dashboard("Checkout Secret", foldertest.Restricted(t, e.d, "Hidden", "nobody").String())
	at := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	annotation := e.scalar(`INSERT INTO annotations (workspace_id, dashboard_id, time_from, text) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, E'checkout deploy\nsecond line') RETURNING id::text`, dash, at)
	loose := e.scalar(`INSERT INTO annotations (workspace_id, time_from, time_to, text) VALUES ('00000000-0000-0000-0000-000000000001', $1::timestamptz, $1::timestamptz + interval '1 hour', 'checkout global') RETURNING id::text`, at)
	observation := e.scalar(`INSERT INTO observations (workspace_id, folder_id, title, summary, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'Checkout outage', 'checkout failed', 'user', gen_random_uuid(), 'Ed') RETURNING id::text`, general)
	conversation := e.conversation("dashboard", dash, "shared")
	comment := e.message(conversation, "checkout is slow", "", "{}", "sent")
	saved := e.scalar(`INSERT INTO saved_searches (workspace_id, kind, title, datasource_uid, query, filters, time_from, time_to, folder_id, created_by_kind, created_by_id, created_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'logs', 'Checkout errors', 'loki', 'checkout', '{"columns":["msg"]}', 'now-1h', 'now', $1, 'user', gen_random_uuid(), 'Ed') RETURNING id::text`, general)

	entry := e.scalar(`INSERT INTO knowledge (workspace_id, kind, title, body, created_by_kind, created_by_id, created_by_name, approved_by_id, approved_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'runbook', 'Checkout pool', 'restart checkout', 'user', gen_random_uuid(), 'Ed', gen_random_uuid(), 'Ed') RETURNING id::text`)

	want := map[Kind][]string{
		KindDashboard:   {dash + " /d/" + dash + "/checkout-latency"},
		KindAnnotation:  {annotation + " /d/" + dash + "/checkout-latency?from=1772365500000&to=1772367300000", loose + " "},
		KindObservation: {observation + " /o/" + observation},
		KindComment:     {comment + " /d/" + dash + "/checkout-latency"},
		KindKnowledge:   {entry + " /knowledge/" + entry},
		KindSavedSearch: {saved + " /logs/loki?cols=msg&from=now-1h&q=checkout&to=now"},
	}
	for kind, expected := range want {
		code, body, raw := e.search("Ed", "q=checkout&kind="+string(kind)+"&kind="+string(kind))
		var got []string
		for _, r := range body.Results {
			url := ""
			if r.URL != nil {
				url = *r.URL
			}
			got = append(got, r.ID+" "+url)
			if r.Kind != kind || r.Folder == nil || r.Folder.ID != general || r.Folder.Title != "General" || len(r.Snippet) == 0 || r.UpdatedAt == "" {
				t.Errorf("%s result = %s", kind, raw)
			}
		}
		slices.Sort(got)
		slices.Sort(expected)
		if code != http.StatusOK || !reflect.DeepEqual(got, expected) || body.NextCursor != nil {
			t.Errorf("kind %s: %d %v, want %v", kind, code, got, expected)
		}
	}
	_, comments, _ := e.search("Ed", "q=slow&kind=comment")
	if c := comments.Results[0]; c.Title != "Checkout Latency" || *c.ThreadID != comment || *c.Target != (targetJSON{Kind: KindDashboard, ID: dash, Title: "Checkout Latency"}) {
		t.Errorf("comment = %+v %+v", c, c.Target)
	}
	_, all, _ := e.search("Ed", "q=chec")
	if len(all.Results) != 7 {
		t.Errorf("a prefix finds %d results, want 7 without the hidden dashboard", len(all.Results))
	}

	var seen []string
	query := "q=checkout&limit=4"
	for {
		code, page, raw := e.search("Ed", query)
		if code != http.StatusOK {
			t.Fatalf("page: %s", raw)
		}
		for _, r := range page.Results {
			seen = append(seen, r.ID)
		}
		if page.NextCursor == nil {
			break
		}
		query = "q=checkout&limit=4&cursor=" + *page.NextCursor
	}
	slices.Sort(seen)
	if len(seen) != 7 || len(slices.Compact(seen)) != 7 {
		t.Errorf("paging returns %v", seen)
	}

	e.d.Exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, group_name, level) SELECT workspace_id, id, 'sre', 'view' FROM folders WHERE general`)
	if code, body, raw := e.search("Ed", "q=checkout&kind=knowledge&limit=1"); code != http.StatusOK || len(body.Results) != 0 || body.NextCursor != nil {
		t.Errorf("without View on the General folder: %d %s", code, raw)
	}
}

func TestSearchRefusesABadRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.users["broken"] = auth.Principal{Kind: auth.KindUser, ID: "x", Role: auth.RoleViewer}
	cases := []struct {
		as, query string
		status    int
		want      string
	}{
		{"Ed", "q=cpu&kind=panel", 400, `{"error":"kind must be one of dashboard, observation, annotation, comment, saved_search, knowledge","code":"invalid_request"}`},
		{"Ed", "q=cpu&limit=51", 400, `{"error":"limit must be an integer from 1 to 50","code":"invalid_request"}`},
		{"Ed", "q=", 400, `{"error":"q must be 1 to 200 characters","code":"invalid_request"}`},
		{"Ed", "q=cpu&cursor=zz", 400, `{"error":"cursor is not valid","code":"invalid_request"}`},
		{"broken", "q=cpu", 403, `{"error":"you do not have access to this dashboard","code":"forbidden_role"}`},
		{"nobody", "q=cpu", 403, `{"error":"your role does not allow this","code":"forbidden_role","needed_role":"viewer"}`},
	}
	for _, c := range cases {
		code, _, raw := e.search(c.as, c.query)
		var got, want any
		_ = json.Unmarshal([]byte(raw), &got)
		_ = json.Unmarshal([]byte(c.want), &want)
		if code != c.status || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %d %s", c.query, code, raw)
		}
	}
	e.d.Exec(t, `INSERT INTO saved_searches (workspace_id, kind, title, datasource_uid, query, filters, time_from, time_to, folder_id, created_by_kind, created_by_id, created_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'logs', 'Broken', 'loki', 'broken', '{"columns":"msg"}', 'now-1h', 'now', general_folder_id(), 'user', gen_random_uuid(), 'Ed')`)
	internal := `{"code":"internal","error":"internal error"}`
	if code, _, raw := e.search("Ed", "q=broken"); code != http.StatusInternalServerError || raw != internal {
		t.Errorf("undecodable filters: %d %s", code, raw)
	}
	e.d.Exec(t, `ALTER TABLE saved_searches RENAME TO gone`)
	if code, _, raw := e.search("Ed", "q=cpu"); code != http.StatusInternalServerError || raw != internal {
		t.Errorf("a failing query: %d %s", code, raw)
	}
	e.d.Exec(t, `ALTER TABLE folders RENAME TO gone_folders`)
	if code, _, _ := e.search("Ed", "q=cpu"); code != http.StatusInternalServerError {
		t.Errorf("a failing level read: %d", code)
	}
}

func TestSearchFindsAnAnswerHeldInARunBlock(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	general := e.scalar(`SELECT id::text FROM folders WHERE general`)
	ed := e.users["Ed"].ID
	observation := e.scalar(`INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'Monday', 'user', $2, 'Ed') RETURNING id::text`, general, ed)
	run := e.scalar(`INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin)
VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', '{"prompt":"why"}', 'user', $1, 'Ed', 'user') RETURNING id::text`, ed)
	e.d.Exec(t, `INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name, observation_id, root_cause_component)
VALUES ('00000000-0000-0000-0000-000000000001', $1, $1, 'Disk pressure', 'The ledger volume filled up.', now() - interval '1 hour', now(), 'user', $2, 'Ed', $3, 'ledgerdb')`, run, ed, observation)
	block := e.scalar(`INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name, run_id)
VALUES ('00000000-0000-0000-0000-000000000001', $1, 'run', 'live', 0, 'full', jsonb_build_object('run_id', $3::text, 'cites', '[]'::jsonb), 'user', $2, 'Ed', $3::uuid) RETURNING id::text`, observation, ed, run)

	for _, q := range []string{"volume", "ledgerdb", "pressure"} {
		_, body, raw := e.search("Ed", "q="+q+"&kind=observation")
		if len(body.Results) != 1 || body.Results[0].ID != observation {
			t.Errorf("%s: %s", q, raw)
		}
	}
	if _, body, raw := e.search("Ed", "q=volume&kind=observation"); len(body.Results) == 1 && !strings.Contains(fmt.Sprint(body.Results[0].Snippet), "volume") {
		t.Errorf("snippet = %s", raw)
	}

	e.d.Exec(t, `UPDATE observation_blocks SET body = jsonb_set(body, '{cites}', '["x"]') WHERE id = $1`, block)
	if _, body, raw := e.search("Ed", "q=volume&kind=observation"); len(body.Results) != 0 {
		t.Errorf("a run block that cites blocks matched its answer: %s", raw)
	}
	e.d.Exec(t, `UPDATE observation_blocks SET body = jsonb_set(body, '{cites}', '[]') WHERE id = $1`, block)
	e.d.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name, run_id)
VALUES ('00000000-0000-0000-0000-000000000001', $1, 'text', 'live', 1, 'full', '{"markdown":"copied"}', 'user', $2, 'Ed', $3)`, observation, ed, run)
	if _, body, raw := e.search("Ed", "q=volume&kind=observation"); len(body.Results) != 0 {
		t.Errorf("an answer the run copied matched twice: %s", raw)
	}
}

func TestSearchFindsAMessageOnlyInASharedConversationOfASubjectTheCallerMayRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	general := e.scalar(`SELECT id::text FROM folders WHERE general`)
	open := e.dashboard("Ledger Overview", "")
	hidden := e.dashboard("Ledger Secret", foldertest.Restricted(t, e.d, "Hidden", "nobody").String())
	observation := e.scalar(`INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name) VALUES ($1, $2, 'Ledger outage', 'user', gen_random_uuid(), 'Ed') RETURNING id::text`, defaultWorkspace, general)
	at := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	note := e.scalar(`INSERT INTO annotations (workspace_id, dashboard_id, time_from, text) VALUES ($1, $2, $3, 'ledger note') RETURNING id::text`, defaultWorkspace, open, at)
	hiddenNote := e.scalar(`INSERT INTO annotations (workspace_id, dashboard_id, time_from, text) VALUES ($1, $2, $3, 'hidden note') RETURNING id::text`, defaultWorkspace, hidden, at)

	shared := e.conversation("dashboard", open, "shared")
	root := e.message(shared, "ledger drift", "", "{}", "sent")
	reply := e.message(shared, "ledger reply", root, "{}", "sent")
	e.message(shared, "ledger waiting", "", "{}", "queued")
	e.message(shared, "ledger answered", "", `{"anchor":{"kind":"answer"}}`, "sent")
	noteRoot := e.message(shared, "ledger annotated", "", `{"anchor":{"annotation_id":"`+note+`"}}`, "sent")
	noteReply := e.message(shared, "ledger annotated reply", noteRoot, "{}", "sent")
	e.message(shared, "ledger hidden annotated", "", `{"anchor":{"annotation_id":"`+hiddenNote+`"}}`, "sent")
	e.message(e.conversation("dashboard", open, "private"), "ledger private chat", "", "{}", "sent")
	e.message(e.conversation("dashboard", hidden, "shared"), "ledger restricted", "", "{}", "sent")
	e.message(e.conversation("home", "", "shared"), "ledger home", "", "{}", "sent")
	page := e.message(e.conversation("observation", observation, "shared"), "ledger page", "", "{}", "sent")
	feed := e.scalar(`WITH a AS (INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES ($1, 'Watcher', 'user', $2, 'Look.', 1, 'custom') RETURNING id)
INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility) SELECT $1, 'agent', id, 'shared' FROM a RETURNING id::text`, defaultWorkspace, e.users["Ed"].ID)
	e.message(feed, "ledger automated run", "", "{}", "sent")

	_, body, raw := e.search("Ed", "q=ledger&kind=comment&limit=50")
	got := map[string]targetJSON{}
	for _, r := range body.Results {
		got[r.ID] = *r.Target
	}
	want := map[string]targetJSON{
		root:      {Kind: KindDashboard, ID: open, Title: "Ledger Overview"},
		reply:     {Kind: KindDashboard, ID: open, Title: "Ledger Overview"},
		noteRoot:  {Kind: KindAnnotation, ID: note, Title: "ledger note"},
		noteReply: {Kind: KindAnnotation, ID: note, Title: "ledger note"},
		page:      {Kind: KindObservation, ID: observation, Title: "Ledger outage"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("comments = %v, want %v\n%s", got, want, raw)
	}
	for _, r := range body.Results {
		if r.ID == reply && (r.ThreadID == nil || *r.ThreadID != root) {
			t.Errorf("a reply names its thread %v, want %s", r.ThreadID, root)
		}
	}
}
