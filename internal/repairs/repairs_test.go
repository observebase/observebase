package repairs_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/repairs"
	"github.com/observebase/observebase/internal/revisions"
)

const unknownID = "0190a5c0-0000-7000-8000-00000000abcd"

type itemJSON struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Folder struct {
		ID      string `json:"id"`
		Title   string `json:"title"`
		General bool   `json:"general"`
	} `json:"folder"`
	UnverifiedPanels    int     `json:"unverified_panels"`
	UnverifiedVariables int     `json:"unverified_variables"`
	PlaceholderPanels   int     `json:"placeholder_panels"`
	LastImportAt        *string `json:"last_import_at"`
	Repair              *struct {
		ID         string  `json:"id"`
		Status     string  `json:"status"`
		FinishedAt *string `json:"finished_at"`
	} `json:"repair"`
}

type listJSON struct {
	Dashboards []itemJSON `json:"dashboards"`
	NextCursor *string    `json:"next_cursor"`
	TotalCount int        `json:"total_count"`
}

type outcomeJSON struct {
	Queued []struct {
		DashboardID string `json:"dashboard_id"`
		RequestID   string `json:"request_id"`
	} `json:"queued"`
	Skipped []struct {
		DashboardID string `json:"dashboard_id"`
		Reason      string `json:"reason"`
	} `json:"skipped"`
}

type env struct {
	*world
	api    *client
	svc    *repairs.Service
	logs   *logtest.Capture
	editor auth.Principal
	admin  auth.Principal
	broken pgtype.UUID
	fine   pgtype.UUID
	hidden pgtype.UUID
	secret pgtype.UUID
}

var withAgent = revisions.WithBuiltInAgentWhen(func(context.Context) bool { return true })

func newEnv(t *testing.T, opts ...revisions.Option) *env {
	t.Helper()
	w := newWorld(t)
	logger, logs := logtest.New()
	e := &env{world: w, logs: logs}
	e.editor = w.user(t, "ed", auth.RoleEditor)
	e.admin = w.user(t, "root", auth.RoleAdmin)
	e.svc = repairs.New(repairs.Deps{
		DB: w.db.DB, Access: w.access, Revisions: revisions.NewService(w.db.DB, slog.New(slog.DiscardHandler), opts...),
		Links: links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false), Logger: logger,
	})
	e.broken = w.dashboard(t, e.editor, w.general, "Broken")
	e.unverify(t, e.broken)
	e.fine = w.dashboard(t, e.editor, w.general, "Fine")
	e.secret = foldertest.Restricted(t, w.db, "Secret", "sre")
	e.hidden = w.dashboard(t, e.admin, e.secret, "Hidden")
	e.unverify(t, e.hidden)
	e.api = newClient(repairs.NewHandler(e.svc).Register)
	e.api.as("editor", e.editor)
	e.api.as("admin", e.admin)
	e.api.as("viewer", w.user(t, "vi", auth.RoleViewer))
	return e
}

func (e *env) unverify(t *testing.T, id pgtype.UUID) {
	t.Helper()
	e.db.Exec(t, `UPDATE dashboard_versions SET unverified = '{"panels":[{"panel_id":"note","issues":[],"reason":"imported"}],"variables":[{"name":"job","issues":[]}]}' WHERE dashboard_id = $1`, id)
}

func (e *env) list(t *testing.T, as, query string) listJSON {
	t.Helper()
	rec := e.api.do(t, as, http.MethodGet, "/api/v1/repairs"+query, "")
	wantStatus(t, rec, http.StatusOK)
	return decode[listJSON](t, rec)
}

func (e *env) request(t *testing.T, as, body string) outcomeJSON {
	t.Helper()
	rec := e.api.do(t, as, http.MethodPost, "/api/v1/repairs", body)
	wantStatus(t, rec, http.StatusAccepted)
	return decode[outcomeJSON](t, rec)
}

func titles(l listJSON) string {
	var out []string
	for _, d := range l.Dashboards {
		out = append(out, d.Title)
	}
	return strings.Join(out, ",")
}

func TestTheListShowsVisibleDashboardsThatNeedRepair(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	got := e.list(t, "editor", "")
	if titles(got) != "Broken" || got.NextCursor != nil {
		t.Fatalf("editor list = %+v", got)
	}
	item := got.Dashboards[0]
	if item.ID != e.broken.String() || item.URL != "https://observebase.example.com/d/"+e.broken.String()+"/broken" || !item.Folder.General ||
		item.UnverifiedPanels != 1 || item.UnverifiedVariables != 1 || item.PlaceholderPanels != 0 || item.LastImportAt != nil || item.Repair != nil {
		t.Errorf("item = %+v", item)
	}
	if got := titles(e.list(t, "admin", "")); got != "Hidden,Broken" {
		t.Errorf("admin list = %s", got)
	}
	if got := titles(e.list(t, "admin", "?folder_id="+e.secret.String())); got != "Hidden" {
		t.Errorf("folder list = %s", got)
	}
	first := e.list(t, "admin", "?limit=1")
	if len(first.Dashboards) != 1 || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	if second := e.list(t, "admin", "?limit=1&cursor="+*first.NextCursor); titles(second) != "Broken" || second.NextCursor != nil {
		t.Errorf("second page = %+v", second)
	}
	if first.TotalCount != 2 {
		t.Errorf("total_count = %d, want 2 whatever the page", first.TotalCount)
	}
	if jumped := e.list(t, "admin", "?limit=1&offset=1"); titles(jumped) != "Broken" || jumped.NextCursor != nil || jumped.TotalCount != 2 {
		t.Errorf("offset page = %+v", jumped)
	}
	if past := e.list(t, "admin", "?limit=1&offset=5"); len(past.Dashboards) != 0 || past.TotalCount != 2 {
		t.Errorf("page past the end = %+v", past)
	}
	if only := e.list(t, "admin", "?folder_id="+e.secret.String()); only.TotalCount != 1 {
		t.Errorf("folder total_count = %d, want 1", only.TotalCount)
	}
	if editor := e.list(t, "editor", ""); editor.TotalCount != 1 {
		t.Errorf("editor total_count = %d, want 1", editor.TotalCount)
	}
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/repairs?cursor=Zm9v&offset=1", ""), 400, "invalid_request", "use cursor or offset, not both")
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/repairs?folder_id="+e.secret.String(), ""), 404, "not_found", "folder not found")
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/repairs?folder_id=x", ""), 400, "invalid_request", "folder_id must be a UUID")
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/repairs?cursor=%21", ""), 400, "invalid_request", "invalid cursor")
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/repairs?limit=251", ""), 400, "invalid_request", "")
	wantError(t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/repairs", ""), 403, "forbidden_role", "")
}

func TestARequestQueuesOneRepairPerDashboardAndSaysWhyItSkipsTheRest(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	starter := e.dashboard(t, e.editor, e.general, "Starter")
	e.unverify(t, starter)
	e.db.Exec(t, `UPDATE dashboards SET created_via = 'starter' WHERE id = $1`, starter)
	ids := []string{e.broken.String(), e.broken.String(), e.fine.String(), e.hidden.String(), unknownID, starter.String()}
	got := e.request(t, "editor", `{"dashboard_ids":["`+strings.Join(ids, `","`)+`"]}`)
	if len(got.Queued) != 1 || got.Queued[0].DashboardID != e.broken.String() {
		t.Errorf("queued = %+v", got.Queued)
	}
	var skipped []string
	for _, s := range got.Skipped {
		skipped = append(skipped, s.Reason)
	}
	if strings.Join(skipped, ",") != "nothing_to_repair,not_found,not_found,provisioned" {
		t.Errorf("skipped = %+v", got.Skipped)
	}
	if n := e.count(t, `SELECT count(*) FROM runs WHERE id = $1 AND dashboard_id = $2 AND run_prompt(input, message_id) = $3 AND base_version = 1 AND requested_by_id = $4`, got.Queued[0].RequestID, e.broken, repairs.Prompt, e.editor.ID); n != 1 {
		t.Errorf("agent requests = %d", n)
	}
	again := e.request(t, "editor", `{"dashboard_ids":["`+e.broken.String()+`"]}`)
	if len(again.Queued) != 0 || len(again.Skipped) != 1 || again.Skipped[0].Reason != "active" {
		t.Errorf("a dashboard has one repair at a time: %+v", again)
	}
	item := e.list(t, "editor", "").Dashboards[0]
	if item.Repair == nil || item.Repair.ID != got.Queued[0].RequestID || item.Repair.Status != "queued" || item.Repair.FinishedAt != nil {
		t.Errorf("repair = %+v", item.Repair)
	}
}

func TestRequestingAllRepairsWalksTheCallersFolders(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	got := e.request(t, "admin", `{"all":true}`)
	if len(got.Queued) != 2 || len(got.Skipped) != 0 {
		t.Errorf("admin all = %+v", got)
	}
	e2 := newEnv(t, withAgent)
	got = e2.request(t, "editor", `{"all":true,"folder_id":"`+e2.general.String()+`"}`)
	if len(got.Queued) != 1 || got.Queued[0].DashboardID != e2.broken.String() {
		t.Errorf("editor folder = %+v", got)
	}
	wantError(t, e2.api.do(t, "editor", http.MethodPost, "/api/v1/repairs", `{"all":true,"folder_id":"`+e2.secret.String()+`"}`), 404, "not_found", "folder not found")
}

func TestAUserWhoCannotEditIsSkippedWithTheirRole(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	viewer := e.user(t, "vy", auth.RoleViewer)
	out, err := e.svc.Request(ctxAs(t, viewer), viewer, repairs.Target{DashboardIDs: []pgtype.UUID{e.broken}})
	if err != nil || len(out.Skipped) != 1 || out.Skipped[0].Reason != repairs.ReasonForbidden {
		t.Errorf("viewer = %+v %v", out, err)
	}
}

func TestARequestOfTheWrongShapeIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	many := strings.TrimSuffix(strings.Repeat(`"`+unknownID+`",`, 101), ",")
	for _, body := range []string{
		`{}`,
		`{"all":false}`,
		`{"all":true,"folder_id":"x"}`,
		`{"all":true,"dashboard_ids":["` + unknownID + `"]}`,
		`{"dashboard_ids":[]}`,
		`{"dashboard_ids":[` + many + `]}`,
		`{"dashboard_ids":["x"]}`,
		`{"dashboard_ids":["` + unknownID + `"],"folder_id":"` + unknownID + `"}`,
	} {
		wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/repairs", body), 400, "invalid_request", "send dashboard_ids with 1 to 100 dashboard UUIDs, or all set to true with an optional folder_id")
	}
	wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/repairs", `{"nope":1}`), 400, "invalid_request", "")
}

func TestWithoutAnAgentNothingIsQueued(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/repairs", `{"all":true}`), 503, "agent_unavailable", "no agent is configured")
	if n := e.count(t, `SELECT count(*) FROM runs`); n != 0 {
		t.Errorf("agent requests = %d", n)
	}
}

func TestAStoreFailureAnswersInternal(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	e.db.Exec(t, `ALTER TABLE dashboards RENAME TO dashboards_gone`)
	e.db.Exec(t, `ALTER VIEW live_dashboards RENAME TO live_dashboards_gone`)
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/repairs", ""), 500, "internal", "internal error")
	wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/repairs", `{"all":true}`), 500, "internal", "internal error")
	wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/repairs", `{"dashboard_ids":["`+e.broken.String()+`"]}`), 500, "internal", "internal error")
	e.logs.AssertSafeFailure(t, e.logs.Records(t)[0], "internal", "does not exist")
}

func TestAFailureWhileQueuingARepairAnswersInternalAndLeavesNoRun(t *testing.T) {
	t.Parallel()
	for _, table := range []string{"conversations", "dashboard_versions", "messages"} {
		t.Run(table, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t, withAgent)
			e.db.Exec(t, `ALTER TABLE `+table+` RENAME TO `+table+`_gone`)
			wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/repairs", `{"dashboard_ids":["`+e.broken.String()+`"]}`), 500, "internal", "internal error")
			if n := e.count(t, `SELECT count(*) FROM runs`); n != 0 {
				t.Errorf("runs = %d", n)
			}
		})
	}
}

const repairInSharedChat = `SELECT count(*) FROM runs r
JOIN messages m ON m.id = r.message_id AND m.id = r.thread_id AND m.conversation_id = r.conversation_id
JOIN conversations c ON c.id = r.conversation_id
WHERE r.id = $1 AND m.kind = 'system' AND m.thread_id IS NULL AND m.author_id = $2
  AND c.visibility = 'shared' AND c.subject_kind = 'dashboard' AND c.dashboard_id = $3`

func TestARepairStartsAsASystemThreadInTheDashboardsSharedChatAndOpensOneWhenThereIsNone(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	if n := e.count(t, `SELECT count(*) FROM conversations WHERE dashboard_id = $1`, e.broken); n != 0 {
		t.Fatalf("shared chats before = %d", n)
	}
	got := e.request(t, "editor", `{"dashboard_ids":["`+e.broken.String()+`","`+e.fine.String()+`","`+e.hidden.String()+`"]}`)
	if len(got.Queued) != 1 {
		t.Fatalf("queued = %+v", got.Queued)
	}
	if n := e.count(t, repairInSharedChat, got.Queued[0].RequestID, e.editor.ID, e.broken); n != 1 {
		t.Errorf("repairs that are system threads in the dashboard's shared chat = %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM conversations WHERE dashboard_id = $1`, e.broken); n != 1 {
		t.Errorf("shared chats after = %d", n)
	}
	for name, dashboard := range map[string]pgtype.UUID{"a dashboard with nothing to repair": e.fine, "a dashboard the caller cannot see": e.hidden} {
		if n := e.count(t, `SELECT count(*) FROM conversations WHERE dashboard_id = $1`, dashboard); n != 0 {
			t.Errorf("%s got %d shared chats", name, n)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM conversations WHERE visibility = 'private'`); n != 0 {
		t.Errorf("a repair opened %d private chats", n)
	}
}

func TestARepairUsesTheSharedChatThatAlreadyExists(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	chat := e.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, dashboard_id, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'dashboard', $1, 'shared') RETURNING id::text`, e.broken)
	got := e.request(t, "admin", `{"dashboard_ids":["`+e.broken.String()+`"]}`)
	if len(got.Queued) != 1 {
		t.Fatalf("queued = %+v", got.Queued)
	}
	if n := e.count(t, repairInSharedChat, got.Queued[0].RequestID, e.admin.ID, e.broken); n != 1 {
		t.Errorf("repairs in the dashboard's shared chat = %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM runs WHERE id = $1 AND conversation_id = $2`, got.Queued[0].RequestID, chat); n != 1 {
		t.Errorf("the repair left the chat that already existed")
	}
	if n := e.count(t, `SELECT count(*) FROM conversations WHERE dashboard_id = $1`, e.broken); n != 1 {
		t.Errorf("shared chats = %d", n)
	}
}

func TestRepairsRequestedAtTheSameTimeShareOneChatAndQueueOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	outcomes := make([]repairs.Outcome, 4)
	var wg sync.WaitGroup
	for i := range outcomes {
		wg.Go(func() {
			out, err := e.svc.Request(ctxAs(t, e.editor), e.editor, repairs.Target{DashboardIDs: []pgtype.UUID{e.broken}})
			if err != nil {
				t.Error(err)
			}
			outcomes[i] = out
		})
	}
	wg.Wait()
	queued := 0
	for _, out := range outcomes {
		queued += len(out.Queued)
	}
	if queued != 1 {
		t.Errorf("queued = %d", queued)
	}
	if n := e.count(t, `SELECT count(*) FROM conversations WHERE dashboard_id = $1`, e.broken); n != 1 {
		t.Errorf("shared chats = %d", n)
	}
}

func TestACostLimitQueuesNoRepairOnAModelWithoutAPrice(t *testing.T) {
	t.Parallel()
	limited := catalogue.New(catalogue.Input{Provider: "prov-aaaaaaaa", Record: true, Models: []string{"llama"}, PricedOnly: true})
	e := newEnv(t, withAgent, revisions.WithCatalogue(limited))
	wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/repairs", `{"all":true}`), 400, "model_unpriced", "")
}
