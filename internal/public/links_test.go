package public_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/public"
)

type linkJSON struct {
	ID             string              `json:"id"`
	Prefix         string              `json:"prefix"`
	Label          string              `json:"label"`
	Variables      string              `json:"variables"`
	Selections     map[string][]string `json:"selections"`
	ExpiresAt      *string             `json:"expires_at"`
	CreatedBy      map[string]string   `json:"created_by"`
	LastViewedAt   *string             `json:"last_viewed_at"`
	Expired        bool                `json:"expired"`
	Usable         bool                `json:"usable"`
	UnusableReason *string             `json:"unusable_reason"`
	State          string              `json:"state"`
}

type createdJSON struct {
	Link  linkJSON `json:"link"`
	Token string   `json:"token"`
	URL   string   `json:"url"`
}

func linksURL(dashboard pgtype.UUID) string {
	return "/api/v1/dashboards/" + dashboard.String() + "/public-links"
}

func (w *world) create(t *testing.T, as string, dashboard pgtype.UUID, body string) createdJSON {
	t.Helper()
	rec := w.api.do(t, as, http.MethodPost, linksURL(dashboard), body)
	wantStatus(t, rec, http.StatusCreated)
	return decode[createdJSON](t, rec)
}

func (w *world) list(t *testing.T, as string, dashboard pgtype.UUID) []linkJSON {
	t.Helper()
	rec := w.api.do(t, as, http.MethodGet, linksURL(dashboard), "")
	wantStatus(t, rec, http.StatusOK)
	return decode[struct {
		PublicLinks []linkJSON `json:"public_links"`
	}](t, rec).PublicLinks
}

func TestAManagerCreatesListsAndRevokesAPublicLink(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.user(t, "lead", auth.RoleEditor, "shop")
	admin := w.user(t, "admin", auth.RoleAdmin)
	board := w.dashboard(t, admin, w.managedBy(t, "Shop", "shop"), boardSpec)
	expires := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)

	rec := w.api.do(t, "lead", http.MethodPost, linksURL(board), `{"label":" Status page ","variables":"free","selections":{"env":["prod"]},"expires_at":"`+expires.Format(time.RFC3339)+`"}`)
	wantStatus(t, rec, http.StatusCreated)
	created := decode[createdJSON](t, rec)

	if rec.Header().Get("Location") != linksURL(board)+"/"+created.Link.ID {
		t.Errorf("Location = %q", rec.Header().Get("Location"))
	}
	if !strings.HasPrefix(created.Token, "pub_") || created.Link.Prefix != created.Token[:12] || created.URL != "https://observebase.example.com/p/"+created.Token {
		t.Errorf("token %q prefix %q url %q", created.Token, created.Link.Prefix, created.URL)
	}
	if l := created.Link; l.Label != "Status page" || l.Variables != "free" || strings.Join(l.Selections["env"], ",") != "prod" || *l.ExpiresAt != expires.Format(time.RFC3339) ||
		!l.Usable || l.UnusableReason != nil || l.State != "active" || l.CreatedBy["name"] != "lead" {
		t.Errorf("link = %+v", l)
	}
	if n := w.count(t, `SELECT count(*) FROM public_links WHERE dashboard_id = $1 AND token_hash = sha256($2::bytea)`, board, created.Token); n != 1 {
		t.Errorf("links stored by the token's hash = %d, want 1", n)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'public_link.created' AND target_id = $1 AND dashboard_id = $2 AND data->>'title' = 'Shop'`, created.Link.ID, board); n != 1 {
		t.Errorf("created events = %d, want 1", n)
	}
	if listed := w.list(t, "lead", board); len(listed) != 1 || listed[0].ID != created.Link.ID || listed[0].Label != "Status page" {
		t.Errorf("listed = %+v", listed)
	}
	w.logs.Find(t, "created a public link")

	wantStatus(t, w.api.do(t, "lead", http.MethodDelete, linksURL(board)+"/"+created.Link.ID, ""), http.StatusNoContent)

	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'public_link.revoked' AND target_id = $1`, created.Link.ID); n != 1 {
		t.Errorf("revoked events = %d, want 1", n)
	}
	if listed := w.list(t, "lead", board); len(listed) != 0 {
		t.Errorf("listed after revoke = %+v", listed)
	}
	wantError(t, w.api.do(t, "lead", http.MethodDelete, linksURL(board)+"/"+created.Link.ID, ""), 404, "not_found", "public link not found")
	wantError(t, w.api.do(t, "lead", http.MethodGet, "/api/v1/public/"+created.Token, ""), 404, "not_found", "public link not found")
}

func (w *world) version(t *testing.T, dashboard pgtype.UUID, set string) {
	t.Helper()
	w.db.Exec(t, `INSERT INTO dashboard_versions (workspace_id, dashboard_id, version, parent_version, spec, summary, author_kind, author_id, author_name)
		SELECT '00000000-0000-0000-0000-000000000001', dashboard_id, version + 1, version, jsonb_set(spec, `+set+`), 'edited', author_kind, author_id, author_name
		FROM dashboard_versions WHERE dashboard_id = $1 ORDER BY version DESC LIMIT 1`, dashboard)
	w.db.Exec(t, `UPDATE dashboards SET latest_version = latest_version + 1 WHERE id = $1`, dashboard)
}

func TestOnlyAManagerOfAVisibleSharedFolderHandlesPublicLinks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	ed := w.user(t, "ed", auth.RoleEditor)
	general := w.dashboard(t, admin, w.general, boardSpec)
	hidden := w.dashboard(t, admin, foldertest.Restricted(t, w.db, "Secret", "sre"), boardSpec)
	personal, err := w.access.CreationFolder(ctxAs(t, ed), ed, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	mine := w.dashboard(t, ed, personal.ID, boardSpec)
	adminsOnly := w.dashboard(t, admin, foldertest.AdminsOnly(t, w.db, "Admins"), boardSpec)
	link := w.create(t, "admin", general, `{"variables":"frozen"}`)
	for _, tc := range []struct {
		name, as, method, target, body string
		status                         int
		code                           string
	}{
		{"an editor lists", "ed", "GET", linksURL(general), "", 403, forbidden.Code},
		{"an editor creates", "ed", "POST", linksURL(general), `{"variables":"frozen"}`, 403, forbidden.Code},
		{"an editor revokes", "ed", "DELETE", linksURL(general) + "/" + link.Link.ID, "", 403, forbidden.Code},
		{"a hidden dashboard", "ed", "GET", linksURL(hidden), "", 404, "not_found"},
		{"an unknown dashboard", "admin", "GET", linksURL(pgtype.UUID{Bytes: [16]byte{1}, Valid: true}), "", 404, "not_found"},
		{"a personal dashboard", "ed", "POST", linksURL(mine), `{"variables":"frozen"}`, 409, "personal_folder"},
		{"a personal dashboard's list", "ed", "GET", linksURL(mine), "", 409, "personal_folder"},
		{"an admins-only folder", "admin", "POST", linksURL(adminsOnly), `{"variables":"frozen"}`, 409, "admins_only_folder"},
		{"an unknown link", "admin", "DELETE", linksURL(general) + "/" + unknownID, "", 404, "not_found"},
		{"a malformed link id", "admin", "DELETE", linksURL(general) + "/nope", "", 400, "invalid_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, w.api.do(t, tc.as, tc.method, tc.target, tc.body), tc.status, tc.code, "")
		})
	}
	if n := w.count(t, `SELECT count(*) FROM public_links`); n != 1 {
		t.Errorf("links = %d, want 1", n)
	}
	got := decode[map[string]any](t, w.api.do(t, "admin", "POST", linksURL(adminsOnly), `{"variables":"frozen"}`))
	if actions, _ := got["allowed_actions"].([]any); len(actions) == 0 || got["datasource"] != nil {
		t.Errorf("admins-only refusal = %v", got)
	}
}

func TestAnAdminsOnlyFolderRefusalNamesTheRestrictedDatasource(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	raw := strings.ReplaceAll(boardSpec, `"datasource":"prom"`, `"datasource":"audit"`)
	board := w.dashboard(t, admin, foldertest.AdminsOnly(t, w.db, "Admins"), raw)

	got := decode[map[string]any](t, w.api.do(t, "admin", "POST", linksURL(board), `{"variables":"frozen"}`))

	if got["code"] != "admins_only_folder" || got["datasource"] != "audit" || !strings.Contains(got["error"].(string), `reads the datasource "audit"`) {
		t.Errorf("refusal = %v", got)
	}
	listed := w.list(t, "admin", board)
	if len(listed) != 0 {
		t.Errorf("listed = %+v", listed)
	}
}

func TestACreateRefusesBadInput(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	board := w.dashboard(t, admin, w.general, boardSpec)
	user := w.dashboard(t, admin, w.general, strings.ReplaceAll(boardSpec, `vector(1)`, `vector(1) and on() label_replace(vector(1), \"u\", \"${__user.email}\", \"\", \"\")`))
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	for _, tc := range []struct {
		name, body string
		dashboard  pgtype.UUID
		status     int
		code, msg  string
	}{
		{"no mode", `{}`, board, 400, "invalid_request", public.ErrInvalidMode.Error()},
		{"an unknown mode", `{"variables":"open"}`, board, 400, "invalid_request", public.ErrInvalidMode.Error()},
		{"a label on two lines", `{"variables":"frozen","label":"a\nb"}`, board, 400, "invalid_request", public.ErrInvalidLabel.Error()},
		{"a long label", `{"variables":"frozen","label":"` + strings.Repeat("l", 81) + `"}`, board, 400, "invalid_request", public.ErrInvalidLabel.Error()},
		{"an expiry that is not a time", `{"variables":"frozen","expires_at":"tomorrow"}`, board, 400, "invalid_request", "expires_at must be an RFC 3339 time"},
		{"a body that is not JSON", `{`, board, 400, "invalid_request", ""},
		{"a past expiry", `{"variables":"frozen","expires_at":"` + past + `"}`, board, 422, "invalid_expiry", public.ErrInvalidExpiry.Error()},
		{"an unknown variable", `{"variables":"frozen","selections":{"region":["eu"]}}`, board, 422, "unknown_variable", `selections name a variable the dashboard does not declare: "region"`},
		{"a free selection outside its options", `{"variables":"free","selections":{"env":["dev"]}}`, board, 422, "selection_not_allowed", `selection not allowed: variable "env" has a value that is not one of its options; choose one of its options on the dashboard first, or make the link frozen`},
		{"an empty free selection", `{"variables":"free","selections":{"env":[]}}`, board, 422, "selection_not_allowed", ""},
		{"options that cannot be read", `{"variables":"free","selections":{"broken":["x"]}}`, board, 502, "variable_options_unavailable", ""},
		{"a dashboard that reads the viewer", `{"variables":"frozen"}`, user, 422, "user_scoped", public.ErrUserScoped.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, w.api.do(t, "admin", http.MethodPost, linksURL(tc.dashboard), tc.body), tc.status, tc.code, tc.msg)
		})
	}
	if n := w.count(t, `SELECT count(*) FROM public_links`); n != 0 {
		t.Errorf("links = %d, want 0", n)
	}
	record := w.logs.Find(t, "read variable options for a public link")
	w.logs.AssertSafeFailure(t, record, "internal", "secret.example.com")
}

func TestAFrozenLinkKeepsItsSelectionsWithoutCheckingOptions(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	board := w.dashboard(t, admin, w.general, boardSpec)

	created := w.create(t, "admin", board, `{"variables":"frozen","selections":{"env":["anything"]}}`)

	if strings.Join(created.Link.Selections["env"], ",") != "anything" {
		t.Errorf("selections = %v", created.Link.Selections)
	}
	w.options.mu.Lock()
	defer w.options.mu.Unlock()
	if len(w.options.calls) != 0 {
		t.Errorf("options read for a frozen link: %v", w.options.calls)
	}
}

func TestADashboardHasAtMostTwentyLiveLinks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	board := w.dashboard(t, admin, w.general, boardSpec)
	for i := range 20 {
		w.db.Exec(t, `INSERT INTO public_links (workspace_id, dashboard_id, token_hash, display_prefix, variables, created_by_kind, created_by_id)
			VALUES ('00000000-0000-0000-0000-000000000001', $1, sha256($2::bytea), 'pub_aaaaaaaa', 'frozen', 'user', $3)`, board, fmt.Sprint(i), admin.ID)
	}

	wantError(t, w.api.do(t, "admin", http.MethodPost, linksURL(board), `{"variables":"frozen"}`), 422, "too_many_links", public.ErrTooManyLinks.Error())

	w.db.Exec(t, `UPDATE public_links SET expires_at = now() - interval '1 minute' WHERE ctid = (SELECT ctid FROM public_links LIMIT 1)`)
	w.create(t, "admin", board, `{"variables":"frozen"}`)
}

func TestAPublicLinkShowsTheLatestVersionWithoutQueryText(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	board := w.dashboard(t, admin, w.general, boardSpec)
	created := w.create(t, "admin", board, `{"variables":"free","selections":{"env":["staging"]}}`)

	rec := w.api.do(t, "", http.MethodGet, "/api/v1/public/"+created.Token, "")

	wantStatus(t, rec, http.StatusOK)
	got := decode[map[string]any](t, rec)
	if got["dashboard_id"] != board.String() || got["title"] != "Shop" || got["version"] != 1.0 || got["variables"] != "free" || got["expires_at"] != nil {
		t.Errorf("view = %v", got)
	}
	if s, _ := got["selections"].(map[string]any); fmt.Sprint(s["env"]) != "[staging]" {
		t.Errorf("selections = %v", got["selections"])
	}
	body := rec.Body.String()
	if strings.Contains(body, "vector(1)") || strings.Contains(body, "runbook.example.com") || strings.Contains(body, `"team"`) {
		t.Errorf("the view leaks query text, links or tags: %s", body)
	}
	if ds := fmt.Sprint(got["datasources"]); ds != "[map[type:prometheus uid:prom]]" {
		t.Errorf("datasources = %s", ds)
	}
	if n := w.count(t, `SELECT count(*) FROM public_links WHERE last_viewed_at IS NOT NULL`); n != 1 {
		t.Errorf("viewed links = %d, want 1", n)
	}
	if listed := w.list(t, "admin", board); listed[0].LastViewedAt == nil {
		t.Error("last_viewed_at not listed")
	}
}

func TestAPublicLinkStopsOpeningWhenItCannotBeShared(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	expiring := w.dashboard(t, admin, w.general, boardSpec)
	moved := w.dashboard(t, admin, w.general, boardSpec)
	userScoped := w.dashboard(t, admin, w.general, boardSpec)
	restricted := w.dashboard(t, admin, w.general, boardSpec)
	tokens := map[string]string{
		"expired":               w.create(t, "admin", expiring, `{"variables":"frozen","expires_at":"`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"}`).Token,
		"admins_only_folder":    w.create(t, "admin", moved, `{"variables":"frozen"}`).Token,
		"user_scoped":           w.create(t, "admin", userScoped, `{"variables":"frozen"}`).Token,
		"restricted_datasource": w.create(t, "admin", restricted, `{"variables":"frozen"}`).Token,
	}
	w.db.Exec(t, `UPDATE public_links SET expires_at = now() - interval '1 second' WHERE dashboard_id = $1`, expiring)
	foldertest.Move(t, w.db, moved, foldertest.AdminsOnly(t, w.db, "Admins"))
	w.version(t, userScoped, `'{panels,0,queries,0,query}', '"${__user.login}"'`)
	w.version(t, restricted, `'{panels,0,datasource}', '"audit"'`)

	for reason, token := range tokens {
		t.Run(reason, func(t *testing.T) {
			wantError(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+token, ""), 404, "not_found", "public link not found")
		})
	}
	for _, tc := range []struct {
		dashboard pgtype.UUID
		reason    string
		state     string
	}{
		{expiring, "expired", "expired"},
		{moved, "admins_only_folder", "active"},
		{userScoped, "user_scoped", "active"},
		{restricted, "restricted_datasource", "active"},
	} {
		listed := w.list(t, "admin", tc.dashboard)
		if len(listed) != 1 || listed[0].Usable || listed[0].UnusableReason == nil || *listed[0].UnusableReason != tc.reason || listed[0].State != tc.state ||
			listed[0].Expired != (tc.reason == "expired") {
			t.Errorf("%s: listed = %+v", tc.reason, listed)
		}
	}
}

func TestATokenOfTheWrongShapeOrUnknownIsNotFound(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, token := range []string{"nope", "pub_" + strings.Repeat("a", 42) + "!", "pub_" + strings.Repeat("A", 43), "obk_" + strings.Repeat("a", 43)} {
		wantError(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+token, ""), 404, "not_found", "public link not found")
	}
	if _, err := w.links.Resolve(t.Context(), "pub_"+strings.Repeat("a", 43)); !errors.Is(err, public.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestAFailingStoreAnswersInternalWithoutDetail(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	board := w.dashboard(t, admin, w.general, boardSpec)
	created := w.create(t, "admin", board, `{"variables":"frozen"}`)
	w.db.Exec(t, `ALTER TABLE public_links RENAME TO public_links_gone`)

	wantError(t, w.api.do(t, "admin", http.MethodGet, linksURL(board), ""), 500, "internal", "internal error")
	wantError(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+created.Token, ""), 500, "internal", "internal error")

	w.logs.AssertSafeFailure(t, w.logs.Find(t, "list public links"), "internal", "does not exist")
}

func TestAPublicViewNamesOnlyDatasourcesEveryoneMayQuery(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	board := w.dashboard(t, admin, w.general, `{"specVersion":"0","title":"By datasource","time":{"from":"now-1h","to":"now"},
		"variables":[{"name":"ds","type":"datasource","datasourceType":"prometheus","default":"prom"}],
		"panels":[{"id":"errors","type":"timeseries","title":"Errors","datasource":"${ds}","gridPos":{"x":0,"y":0,"w":12,"h":8},"queries":[{"query":"vector(1)"}]}]}`)
	created := w.create(t, "admin", board, `{"variables":"frozen"}`)

	got := decode[map[string]any](t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+created.Token, ""))

	if ds := fmt.Sprint(got["datasources"]); ds != "[map[type:prometheus uid:prom]]" {
		t.Errorf("datasources = %s, want every public datasource of the variable's type and no Admin-only one", ds)
	}
}

func TestAManagerChangesWhenALinkExpiresAndRevivesAnExpiredOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.user(t, "lead", auth.RoleEditor, "shop")
	w.user(t, "ed", auth.RoleEditor)
	admin := w.user(t, "admin", auth.RoleAdmin)
	board := w.dashboard(t, admin, w.managedBy(t, "Shop", "shop"), boardSpec)
	link := w.create(t, "lead", board, `{"variables":"frozen"}`)
	url := linksURL(board) + "/" + link.Link.ID
	later := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Second)

	rec := w.api.do(t, "lead", http.MethodPatch, url, `{"expires_at":"`+later.Format(time.RFC3339)+`"}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[linkJSON](t, rec); got.ID != link.Link.ID || got.Prefix != link.Link.Prefix || *got.ExpiresAt != later.Format(time.RFC3339) {
		t.Errorf("updated = %+v", got)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'public_link.updated' AND target_id = $1 AND data->'expiry'->>'from' IS NULL AND data->'expiry'->>'to' IS NOT NULL`, link.Link.ID); n != 1 {
		t.Errorf("updated events = %d, want 1", n)
	}
	w.api.do(t, "lead", http.MethodPatch, url, `{"expires_at":"`+later.Format(time.RFC3339)+`"}`)
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'public_link.updated'`); n != 1 {
		t.Errorf("an unchanged expiry was recorded: %d events", n)
	}

	w.db.Exec(t, `UPDATE public_links SET expires_at = now() - interval '1 hour' WHERE id = $1`, link.Link.ID)
	wantError(t, w.api.do(t, "lead", http.MethodGet, "/api/v1/public/"+link.Token, ""), 404, "not_found", "public link not found")
	wantStatus(t, w.api.do(t, "lead", http.MethodPatch, url, `{"expires_at":null}`), http.StatusOK)
	wantStatus(t, w.api.do(t, "lead", http.MethodGet, "/api/v1/public/"+link.Token, ""), http.StatusOK)
	if got := w.list(t, "lead", board); len(got) != 1 || got[0].ExpiresAt != nil || !got[0].Usable {
		t.Errorf("listed = %+v", got)
	}
	if n := w.count(t, `SELECT count(*) FROM audit_events WHERE action = 'public_link.update'`); n != 2 {
		t.Errorf("audit events = %d, want 2", n)
	}
}

func TestAnUpdateRefusesWhatCreateRefusesAndTheWrongCaller(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	ed := w.user(t, "ed", auth.RoleEditor)
	general := w.dashboard(t, admin, w.general, boardSpec)
	personal, err := w.access.CreationFolder(ctxAs(t, ed), ed, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	mine := w.dashboard(t, ed, personal.ID, boardSpec)
	link := w.create(t, "admin", general, `{"variables":"frozen"}`)
	url := linksURL(general) + "/" + link.Link.ID
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	for _, tc := range []struct {
		name, as, target, body string
		status                 int
		code                   string
	}{
		{"an editor", "ed", url, `{"expires_at":null}`, 403, forbidden.Code},
		{"a past expiry", "admin", url, `{"expires_at":"` + past + `"}`, 422, "invalid_expiry"},
		{"a missing expiry", "admin", url, `{}`, 400, "invalid_request"},
		{"an expiry that is not a time", "admin", url, `{"expires_at":"tomorrow"}`, 400, "invalid_request"},
		{"an unknown field", "admin", url, `{"expires_at":null,"label":"x"}`, 400, "invalid_request"},
		{"an unknown link", "admin", linksURL(general) + "/" + unknownID, `{"expires_at":null}`, 404, "not_found"},
		{"a personal dashboard", "ed", linksURL(mine) + "/" + link.Link.ID, `{"expires_at":null}`, 409, "personal_folder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, w.api.do(t, tc.as, http.MethodPatch, tc.target, tc.body), tc.status, tc.code, "")
		})
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'public_link.updated'`); n != 0 {
		t.Errorf("updated events = %d, want 0", n)
	}
}

func TestRevivingAnExpiredLinkCountsAgainstTheTwentyLiveLinks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	board := w.dashboard(t, admin, w.general, boardSpec)
	link := w.create(t, "admin", board, `{"variables":"frozen"}`)
	w.db.Exec(t, `UPDATE public_links SET expires_at = now() - interval '1 hour' WHERE id = $1`, link.Link.ID)
	for i := range 20 {
		w.db.Exec(t, `INSERT INTO public_links (workspace_id, dashboard_id, token_hash, display_prefix, variables, created_by_kind, created_by_id)
			VALUES ('00000000-0000-0000-0000-000000000001', $1, sha256($2::bytea), 'pub_aaaaaaaa', 'frozen', 'user', $3)`, board, fmt.Sprint(i), admin.ID)
	}

	wantError(t, w.api.do(t, "admin", http.MethodPatch, linksURL(board)+"/"+link.Link.ID, `{"expires_at":null}`), 422, "too_many_links", public.ErrTooManyLinks.Error())
}
