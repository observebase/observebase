package signals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/pkg/telemetry"
)

type recentEnv struct {
	d       *dbtest.Database
	service *Service
	engine  *gin.Engine
	users   map[string]auth.Principal
}

func newRecentEnv(t *testing.T) *recentEnv {
	t.Helper()
	d := dbtest.New(t)
	sources := visible{
		instance("loki", &fakeDS{kind: "loki"}),
		instance("loki-2", &fakeDS{kind: "loki"}),
		instance("tempo", traceDS{fakeDS: &fakeDS{kind: "tempo"}}),
		instance("prom", &fakeDS{kind: "prometheus"}),
	}
	e := &recentEnv{d: d, service: New(Deps{Datasources: sources, DB: d.DB, Now: func() time.Time { return scenarioNow }}), engine: gin.New(), users: map[string]auth.Principal{}}
	group := e.engine.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.users[c.GetHeader("X-As")]))
		c.Next()
	})
	NewHandler(e.service, nil).Register(auth.NewRoutes(group))
	return e
}

func (e *recentEnv) user(t *testing.T, name string, kind auth.PrincipalKind) auth.Principal {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), e.d.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var id string
	err = conn.QueryRow(t.Context(), `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', $1, $1 || '@example.com', $1) RETURNING id),
		m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, 'viewer' FROM u) SELECT id::text FROM u`, name).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	p := auth.Principal{Kind: kind, ID: id, Name: name, Role: auth.RoleViewer}
	e.users[name] = p
	return p
}

func (e *recentEnv) chat(t *testing.T, owner auth.Principal) string {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), e.d.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var id string
	if err := conn.QueryRow(t.Context(), `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id)
		VALUES ('00000000-0000-0000-0000-000000000001', 'home', 'private', 'user', $1) RETURNING id::text`, owner.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *recentEnv) do(as, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, "/api/v1/signals/"+target, strings.NewReader(body))
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func search(signal, source, query string) RecentSearch {
	return RecentSearch{Signal: signal, DatasourceUID: source, Language: "logql", Query: query}
}

func queriesOf(found []RecentSearch) []string {
	out := make([]string, len(found))
	for i, f := range found {
		out[i] = f.Query
	}
	return out
}

func TestAUserKeepsTheirTwentyNewestSearchesPerSignal(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada := e.user(t, "ada", auth.KindUser)
	for i := range 21 {
		if err := e.service.RecordSearch(t.Context(), ada, search("logs", "loki", fmt.Sprintf(`{app="a%d"}`, i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.service.RecordSearch(t.Context(), ada, search("traces", "tempo", "{ status = error }")); err != nil {
		t.Fatal(err)
	}

	logs, err := e.service.RecentSearches(t.Context(), ada, "logs", MaxRecentLimit)
	if err != nil {
		t.Fatal(err)
	}
	traces, err := e.service.RecentSearches(t.Context(), ada, "traces", MaxRecentLimit)
	if err != nil {
		t.Fatal(err)
	}

	if len(logs) != MaxRecentPerSignal || logs[0].Query != `{app="a20"}` || logs[19].Query != `{app="a1"}` || slices.Contains(queriesOf(logs), `{app="a0"}`) {
		t.Errorf("log searches = %v, want the newest 20 with the oldest gone", queriesOf(logs))
	}
	if len(traces) != 1 {
		t.Errorf("trace searches = %v, want the one trace search untouched by the log cap", queriesOf(traces))
	}
}

func TestTheSameQueryOnTheSameSourceReplacesItsRowAndMovesItUp(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada := e.user(t, "ada", auth.KindUser)
	first := search("logs", "loki", `{app="a"}`)
	first.Question = "show me the lines"
	steps := []RecentSearch{first, search("logs", "loki", `{app="b"}`), search("logs", "loki-2", `{app="a"}`)}
	for _, s := range steps {
		if err := e.service.RecordSearch(t.Context(), ada, s); err != nil {
			t.Fatal(err)
		}
	}
	again := search("logs", "loki", `{app="a"}`)
	again.Question = "and again"
	from, to := scenarioNow.Add(-time.Hour), scenarioNow
	again.From, again.To = &from, &to
	again.ConversationID = e.chat(t, ada)
	if err := e.service.RecordSearch(t.Context(), ada, again); err != nil {
		t.Fatal(err)
	}

	found, err := e.service.RecentSearches(t.Context(), ada, "logs", MaxRecentLimit)
	if err != nil {
		t.Fatal(err)
	}

	got := make([]string, len(found))
	for i, f := range found {
		got[i] = f.DatasourceUID + " " + f.Query
	}
	if want := []string{`loki {app="a"}`, `loki-2 {app="a"}`, `loki {app="b"}`}; !slices.Equal(got, want) {
		t.Fatalf("searches = %v, want %v", got, want)
	}
	top := found[0]
	if top.Question != "and again" || top.From == nil || !top.From.Equal(from) || top.To == nil || !top.To.Equal(to) || top.ConversationID != again.ConversationID || top.ID == "" || top.At.IsZero() {
		t.Errorf("replaced row = %+v, want the second search's question, range and chat", top)
	}
}

func TestUsersSeeOnlyTheirOwnRecentSearches(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada, bob := e.user(t, "ada", auth.KindUser), e.user(t, "bob", auth.KindUser)
	for _, who := range []auth.Principal{ada, bob} {
		if err := e.service.RecordSearch(t.Context(), who, search("logs", "loki", `{app="`+who.Name+`"}`)); err != nil {
			t.Fatal(err)
		}
	}

	for _, who := range []auth.Principal{ada, bob} {
		found, err := e.service.RecentSearches(t.Context(), who, "logs", MaxRecentLimit)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{`{app="` + who.Name + `"}`}; !slices.Equal(queriesOf(found), want) {
			t.Errorf("%s sees %v, want %v", who.Name, queriesOf(found), want)
		}
	}
}

func TestTheExplorersRunIsKeptOverHTTPWithoutAQuestionAndListedNewestFirstFiveByDefault(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	e.user(t, "ada", auth.KindUser)
	for i := range 7 {
		body := fmt.Sprintf(`{"signal":"logs","datasource_uid":"loki","language":"logql","query":"{app=\"a%d\"}","from":"2026-03-01T11:00:00Z","to":"2026-03-01T12:00:00Z"}`, i)
		if rec := e.do("ada", http.MethodPost, "recent", body); rec.Code != http.StatusNoContent {
			t.Fatalf("POST = %d %s", rec.Code, rec.Body)
		}
	}

	rec := e.do("ada", http.MethodGet, "recent?signal=logs", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	var list struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != DefaultRecentLimit || list.Items[0]["query"] != `{app="a6"}` || list.Items[0]["from"] != "2026-03-01T11:00:00Z" {
		t.Fatalf("items = %v, want the 5 newest with their range", list.Items)
	}
	if _, has := list.Items[0]["question"]; has {
		t.Errorf("an explorer search carries a question: %v", list.Items[0])
	}
	if rec := e.do("ada", http.MethodGet, "recent?signal=logs&limit=20", ""); strings.Count(rec.Body.String(), `"id"`) != 7 {
		t.Errorf("limit=20 = %s, want all 7", rec.Body)
	}
}

func TestRecentSearchRoutesRefuseBadRequestsAndKeys(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	e.user(t, "ada", auth.KindUser)
	e.user(t, "bot", auth.KindServiceAccount)
	const ok = `{"signal":"logs","datasource_uid":"loki","language":"logql","query":"{a=\"b\"}"`
	cases := []struct {
		name, as, method, target, body string
		want                           int
	}{
		{"a key records", "bot", http.MethodPost, "recent", ok + "}", http.StatusForbidden},
		{"a key lists", "bot", http.MethodGet, "recent?signal=logs", "", http.StatusForbidden},
		{"an unknown signal", "ada", http.MethodPost, "recent", strings.Replace(ok, `"logs"`, `"events"`, 1) + "}", http.StatusBadRequest},
		{"a datasource of another signal", "ada", http.MethodPost, "recent", strings.Replace(ok, `"loki"`, `"tempo"`, 1) + "}", http.StatusNotFound},
		{"a datasource that is not there", "ada", http.MethodPost, "recent", strings.Replace(ok, `"loki"`, `"nope"`, 1) + "}", http.StatusNotFound},
		{"an empty query", "ada", http.MethodPost, "recent", strings.Replace(ok, `{a=\"b\"}`, ` `, 1) + "}", http.StatusBadRequest},
		{"a question from the explorer", "ada", http.MethodPost, "recent", ok + `,"question":"hi"}`, http.StatusBadRequest},
		{"a range that runs backwards", "ada", http.MethodPost, "recent", ok + `,"from":"2026-03-01T12:00:00Z","to":"2026-03-01T11:00:00Z"}`, http.StatusBadRequest},
		{"a chat that is no uuid", "ada", http.MethodPost, "recent", ok + `,"conversation_id":"x"}`, http.StatusBadRequest},
		{"a query over 10000 bytes", "ada", http.MethodPost, "recent", strings.Replace(ok, `{a=\"b\"}`, strings.Repeat("a", maxRecentQuery+1), 1) + "}", http.StatusBadRequest},
		{"no signal listed", "ada", http.MethodGet, "recent", "", http.StatusBadRequest},
		{"a limit of 0", "ada", http.MethodGet, "recent?signal=logs&limit=0", "", http.StatusBadRequest},
		{"a limit of 21", "ada", http.MethodGet, "recent?signal=logs&limit=21", "", http.StatusBadRequest},
		{"a limit that is no number", "ada", http.MethodGet, "recent?signal=logs&limit=x", "", http.StatusBadRequest},
		{"an unknown parameter", "ada", http.MethodGet, "recent?signal=logs&as_of=1", "", http.StatusBadRequest},
	}
	for _, c := range cases {
		if rec := e.do(c.as, c.method, c.target, c.body); rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	if found, err := e.service.RecentSearches(t.Context(), e.users["ada"], "logs", MaxRecentLimit); err != nil || len(found) != 0 {
		t.Errorf("after the refusals ada has %v (%v), want none", queriesOf(found), err)
	}
}

func TestRecordSearchValidatesAndRefusesKeys(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada := e.user(t, "ada", auth.KindUser)
	bot := e.user(t, "bot", auth.KindServiceAccount)

	if err := e.service.RecordSearch(t.Context(), bot, search(telemetry.Logs, "loki", "{a}")); !errors.Is(err, ErrNotAUser) {
		t.Errorf("a key recording = %v, want ErrNotAUser", err)
	}
	if _, err := e.service.RecentSearches(t.Context(), bot, telemetry.Logs, 5); !errors.Is(err, ErrNotAUser) {
		t.Errorf("a key listing = %v, want ErrNotAUser", err)
	}
	bad := search(telemetry.Logs, "loki", "{a}")
	bad.Language = ""
	if err := e.service.RecordSearch(t.Context(), ada, bad); err == nil {
		t.Error("a search without a language was kept")
	}
}

func TestRecentSearchesRefuseWhatTheyCannotKeepOrRead(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada := e.user(t, "ada", auth.KindUser)
	stranger := auth.Principal{Kind: auth.KindUser, ID: "not a uuid"}

	if err := e.service.RecordSearch(t.Context(), stranger, search("logs", "loki", "{a}")); err == nil {
		t.Error("a user with no uuid kept a search")
	}
	if _, err := e.service.RecentSearches(t.Context(), stranger, "logs", 5); err == nil {
		t.Error("a user with no uuid listed searches")
	}
	for _, c := range []struct {
		signal string
		limit  int
	}{{"events", 5}, {"logs", 0}, {"logs", MaxRecentLimit + 1}} {
		if _, err := e.service.RecentSearches(t.Context(), ada, c.signal, c.limit); !errors.Is(err, ErrInvalid) {
			t.Errorf("RecentSearches(%q, %d) = %v, want an invalid request", c.signal, c.limit, err)
		}
	}
	withNul, asked := search("logs", "loki", "{a}\x00"), search("logs", "loki", "{a}")
	asked.Question = "why\x00"
	for _, s := range []RecentSearch{withNul, asked} {
		if err := e.service.RecordSearch(t.Context(), ada, s); !errors.Is(err, ErrInvalid) {
			t.Errorf("RecordSearch(%q, %q) = %v, want an invalid request", s.Query, s.Question, err)
		}
	}

	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if err := e.service.RecordSearch(gone, ada, search("logs", "loki", "{a}")); err == nil {
		t.Error("a search was kept under a canceled context")
	}
	if _, err := e.service.RecentSearches(gone, ada, "logs", 5); err == nil {
		t.Error("searches were listed under a canceled context")
	}
	for _, c := range []struct{ method, target, body string }{
		{http.MethodPost, "recent", `{"signal":"logs","datasource_uid":"loki","language":"logql","query":"{a}"}`},
		{http.MethodGet, "recent?signal=logs", ""},
	} {
		req := httptest.NewRequestWithContext(gone, c.method, "/api/v1/signals/"+c.target, strings.NewReader(c.body))
		req.Header.Set("X-As", "ada")
		rec := httptest.NewRecorder()
		e.engine.ServeHTTP(rec, req)
		if rec.Code == http.StatusNoContent || rec.Code == http.StatusOK {
			t.Errorf("%s %s under a canceled request = %d, want a failure", c.method, c.target, rec.Code)
		}
	}
}

func TestASearchIsKeptOnlyForASourceTheUserCanQueryThatHoldsTheSignal(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada := e.user(t, "ada", auth.KindUser)

	for _, s := range []RecentSearch{search("logs", "tempo", "{a}"), search("logs", "nope", "{a}"), search("traces", "loki", "{a}")} {
		if err := e.service.RecordSearch(t.Context(), ada, s); !errors.Is(err, ErrNoSource) {
			t.Errorf("RecordSearch(%s on %s) = %v, want ErrNoSource", s.Signal, s.DatasourceUID, err)
		}
	}
	if found, err := e.service.RecentSearches(t.Context(), ada, "logs", 5); err != nil || len(found) != 0 {
		t.Errorf("searches = %v (%v), want none kept", queriesOf(found), err)
	}
}

func TestAListedSearchCarriesTheQuestionAndChatItWasSavedWith(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada := e.user(t, "ada", auth.KindUser)
	saved := search("logs", "loki", `{app="a"}`)
	saved.Question = "show me the checkout errors"
	saved.ConversationID = e.chat(t, ada)
	if err := e.service.RecordSearch(t.Context(), ada, saved); err != nil {
		t.Fatal(err)
	}

	rec := e.do("ada", http.MethodGet, "recent?signal=logs", "")

	var list struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 1 {
		t.Fatalf("%d %s (%v)", rec.Code, rec.Body, err)
	}
	if got := list.Items[0]; got["question"] != saved.Question || got["conversation_id"] != saved.ConversationID || got["language"] != "logql" {
		t.Errorf("item = %v, want the question, chat and language it was saved with", got)
	}
}

func TestASearchNamingAChatThatIsNotThereIsKeptWithoutIt(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada := e.user(t, "ada", auth.KindUser)
	lost := search("logs", "loki", `{app="a"}`)
	lost.ConversationID = "a1000000-0000-4000-8000-000000000001"
	if err := e.service.RecordSearch(t.Context(), ada, lost); err != nil {
		t.Fatal(err)
	}
	found, err := e.service.RecentSearches(t.Context(), ada, "logs", 5)
	if err != nil || len(found) != 1 || found[0].ConversationID != "" {
		t.Errorf("searches = %+v (%v), want the search kept with no chat", found, err)
	}
}

func recentIDs(t *testing.T, e *recentEnv, who auth.Principal, signal string) []string {
	t.Helper()
	found, err := e.service.RecentSearches(t.Context(), who, signal, MaxRecentLimit)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(found))
	for i, f := range found {
		ids[i] = f.ID
	}
	return ids
}

func TestAUserDeletesOneOfTheirOwnRecentSearchesAndNotAnotherUsers(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada, bob := e.user(t, "ada", auth.KindUser), e.user(t, "bob", auth.KindUser)
	for _, who := range []auth.Principal{ada, bob} {
		for _, q := range []string{"{a}", "{b}"} {
			if err := e.service.RecordSearch(t.Context(), who, search("logs", "loki", q)); err != nil {
				t.Fatal(err)
			}
		}
	}
	adas, bobs := recentIDs(t, e, ada, "logs"), recentIDs(t, e, bob, "logs")

	if err := e.service.DeleteRecentSearch(t.Context(), ada, bobs[0]); !errors.Is(err, ErrNoRecent) {
		t.Errorf("deleting bob's search = %v, want ErrNoRecent", err)
	}
	if err := e.service.DeleteRecentSearch(t.Context(), ada, adas[0]); err != nil {
		t.Fatal(err)
	}
	if err := e.service.DeleteRecentSearch(t.Context(), ada, adas[0]); !errors.Is(err, ErrNoRecent) {
		t.Errorf("deleting it twice = %v, want ErrNoRecent", err)
	}
	if err := e.service.DeleteRecentSearch(t.Context(), ada, "00000000-0000-0000-0000-0000000000aa"); !errors.Is(err, ErrNoRecent) {
		t.Errorf("deleting an unknown id = %v, want ErrNoRecent", err)
	}
	if err := e.service.DeleteRecentSearch(t.Context(), ada, "x"); !errors.Is(err, ErrInvalid) {
		t.Errorf("deleting id x = %v, want an invalid request", err)
	}
	if got, want := recentIDs(t, e, ada, "logs"), adas[1:]; !slices.Equal(got, want) {
		t.Errorf("ada has %v, want %v", got, want)
	}
	if got := recentIDs(t, e, bob, "logs"); !slices.Equal(got, bobs) {
		t.Errorf("bob has %v, want his two untouched %v", got, bobs)
	}
}

func TestClearingRecentSearchesRemovesEverySignalOfTheCallerAndLeavesOthers(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada, bob := e.user(t, "ada", auth.KindUser), e.user(t, "bob", auth.KindUser)
	for _, who := range []auth.Principal{ada, bob} {
		if err := e.service.RecordSearch(t.Context(), who, search("logs", "loki", "{a}")); err != nil {
			t.Fatal(err)
		}
		if err := e.service.RecordSearch(t.Context(), who, search("traces", "tempo", "{ status = error }")); err != nil {
			t.Fatal(err)
		}
	}

	if err := e.service.ClearRecentSearches(t.Context(), ada); err != nil {
		t.Fatal(err)
	}
	if err := e.service.ClearRecentSearches(t.Context(), ada); err != nil {
		t.Errorf("clearing nothing = %v, want no error", err)
	}

	for _, signal := range []string{"logs", "traces"} {
		if got := recentIDs(t, e, ada, signal); len(got) != 0 {
			t.Errorf("ada has %d %s searches, want none", len(got), signal)
		}
		if got := recentIDs(t, e, bob, signal); len(got) != 1 {
			t.Errorf("bob has %d %s searches, want his 1", len(got), signal)
		}
	}
}

func TestRecentSearchDeleteRoutesAnswerStatusesAndRefuseKeys(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada, bob := e.user(t, "ada", auth.KindUser), e.user(t, "bob", auth.KindUser)
	e.user(t, "bot", auth.KindServiceAccount)
	for _, who := range []auth.Principal{ada, bob} {
		if err := e.service.RecordSearch(t.Context(), who, search("logs", "loki", "{a}")); err != nil {
			t.Fatal(err)
		}
	}
	adas, bobs := recentIDs(t, e, ada, "logs"), recentIDs(t, e, bob, "logs")
	cases := []struct {
		name, as, target string
		want             int
	}{
		{"a key deletes one", "bot", "recent/" + adas[0], http.StatusForbidden},
		{"a key clears", "bot", "recent", http.StatusForbidden},
		{"another user's id", "ada", "recent/" + bobs[0], http.StatusNotFound},
		{"an unknown id", "ada", "recent/00000000-0000-0000-0000-0000000000aa", http.StatusNotFound},
		{"an id that is no uuid", "ada", "recent/x", http.StatusBadRequest},
		{"own id", "ada", "recent/" + adas[0], http.StatusNoContent},
		{"own id again", "ada", "recent/" + adas[0], http.StatusNotFound},
		{"clearing nothing", "ada", "recent", http.StatusNoContent},
		{"bob clears", "bob", "recent", http.StatusNoContent},
	}
	for _, c := range cases {
		if rec := e.do(c.as, http.MethodDelete, c.target, ""); rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	if rec := e.do("ada", http.MethodDelete, "recent/"+bobs[0], ""); !strings.Contains(rec.Body.String(), `"not_found"`) {
		t.Errorf("a deleted id answered %s, want code not_found", rec.Body)
	}
	if got := recentIDs(t, e, bob, "logs"); len(got) != 0 {
		t.Errorf("bob has %v after clearing, want none", got)
	}
}

func TestDeletingRecentSearchesNeedsAUserAndALiveContext(t *testing.T) {
	t.Parallel()
	e := newRecentEnv(t)
	ada := e.user(t, "ada", auth.KindUser)
	bot := e.user(t, "bot", auth.KindServiceAccount)
	stranger := auth.Principal{Kind: auth.KindUser, ID: "not a uuid"}
	const id = "00000000-0000-0000-0000-0000000000aa"

	if err := e.service.DeleteRecentSearch(t.Context(), bot, id); !errors.Is(err, ErrNotAUser) {
		t.Errorf("a key deleting = %v, want ErrNotAUser", err)
	}
	if err := e.service.ClearRecentSearches(t.Context(), bot); !errors.Is(err, ErrNotAUser) {
		t.Errorf("a key clearing = %v, want ErrNotAUser", err)
	}
	if err := e.service.DeleteRecentSearch(t.Context(), stranger, id); err == nil || errors.Is(err, ErrNoRecent) {
		t.Errorf("a user with no uuid deleting = %v, want a failure", err)
	}
	if err := e.service.ClearRecentSearches(t.Context(), stranger); err == nil {
		t.Error("a user with no uuid cleared")
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if err := e.service.DeleteRecentSearch(gone, ada, id); err == nil || errors.Is(err, ErrNoRecent) {
		t.Errorf("deleting under a canceled context = %v, want a failure", err)
	}
	if err := e.service.ClearRecentSearches(gone, ada); err == nil {
		t.Error("clearing under a canceled context succeeded")
	}
	for _, target := range []string{"recent/" + id, "recent"} {
		req := httptest.NewRequestWithContext(gone, http.MethodDelete, "/api/v1/signals/"+target, nil)
		req.Header.Set("X-As", "ada")
		rec := httptest.NewRecorder()
		e.engine.ServeHTTP(rec, req)
		if rec.Code == http.StatusNoContent || rec.Code == http.StatusNotFound {
			t.Errorf("DELETE %s under a canceled request = %d, want a failure", target, rec.Code)
		}
	}
}
