package public_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/public"
)

type rcaLinkJSON struct {
	ID        string         `json:"id"`
	Revision  int            `json:"revision"`
	Prefix    string         `json:"prefix"`
	ExpiresAt *string        `json:"expires_at"`
	CreatedBy map[string]any `json:"created_by"`
	Expired   bool           `json:"expired"`
	State     string         `json:"state"`
}

type createdRCAJSON struct {
	Link  rcaLinkJSON `json:"link"`
	Token string      `json:"token"`
	URL   string      `json:"url"`
}

func (w *world) observation(t *testing.T, by auth.Principal, folder pgtype.UUID, title string) pgtype.UUID {
	t.Helper()
	text, _ := json.Marshal(map[string]string{"markdown": "Checkout pods ran out of memory"})
	o, err := w.obs.Create(ctxAs(t, by), by, observations.CreateInput{FolderID: folder, Title: title, Blocks: []observations.BlockInput{
		{Kind: observations.KindText, Body: text},
		{Kind: observations.KindPanel, Body: json.RawMessage(`{"panel":{"type":"timeseries","title":"Errors","datasource":"prom","queries":[{"query":"vector(1)"}]}}`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return id(t, o.ID)
}

func (w *world) publish(t *testing.T, by auth.Principal, observation pgtype.UUID) observations.RCA {
	t.Helper()
	rca, err := w.obs.Publish(ctxAs(t, by), by, observation)
	if err != nil {
		t.Fatal(err)
	}
	return rca
}

func rcaLinksURL(observation pgtype.UUID, revision int) string {
	return fmt.Sprintf("/api/v1/observations/%s/rcas/%d/public-links", observation, revision)
}

func (w *world) shareRCA(t *testing.T, as string, observation pgtype.UUID, revision int, body string) createdRCAJSON {
	t.Helper()
	rec := w.api.do(t, as, http.MethodPost, rcaLinksURL(observation, revision), body)
	wantStatus(t, rec, http.StatusCreated)
	if rec.Header().Get("Location") == "" {
		t.Error("no Location")
	}
	return decode[createdRCAJSON](t, rec)
}

func TestAnRCALinkServesTheStoredRevisionAndItsSnapshots(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	o := w.observation(t, admin, w.general, "Checkout incident")
	rca := w.publish(t, admin, o)

	created := w.shareRCA(t, "admin", o, rca.Revision, `{}`)

	if !strings.HasPrefix(created.Token, "pub_") || created.URL != "https://observebase.example.com/rca/"+created.Token || created.Link.Revision != 1 ||
		created.Link.State != "active" || created.Link.CreatedBy["name"] != "admin" || created.Link.ExpiresAt != nil {
		t.Errorf("created = %+v", created)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'public_link.created' AND target_id = $1 AND data->'object'->>'kind' = 'observation'`, created.Link.ID); n != 1 {
		t.Errorf("created events = %d, want 1", n)
	}
	listed := decode[struct {
		PublicLinks []rcaLinkJSON `json:"public_links"`
	}](t, w.api.do(t, "admin", http.MethodGet, rcaLinksURL(o, 1), ""))
	if len(listed.PublicLinks) != 1 || listed.PublicLinks[0].ID != created.Link.ID {
		t.Errorf("listed = %+v", listed)
	}

	rec := w.api.do(t, "", http.MethodGet, "/api/v1/public/"+created.Token+"/rca", "")
	wantStatus(t, rec, http.StatusOK)
	view := decode[struct {
		Revision         int              `json:"revision"`
		Title            string           `json:"title"`
		Summary          *string          `json:"summary"`
		ObservationState string           `json:"observation_state"`
		Blocks           []map[string]any `json:"blocks"`
		PublishedBy      string           `json:"published_by"`
		SupersededBy     *int             `json:"superseded_by"`
	}](t, rec)
	if view.Revision != 1 || view.Title != "Checkout incident" || view.ObservationState != "open" || view.PublishedBy != "admin" || view.SupersededBy != nil || len(view.Blocks) != 2 {
		t.Fatalf("view = %+v", view)
	}
	snapshot, _ := view.Blocks[1]["snapshot_id"].(string)
	frames := w.api.do(t, "", http.MethodGet, "/api/v1/public/"+created.Token+"/rca/snapshots/"+snapshot, "")
	wantStatus(t, frames, http.StatusOK)
	if !strings.Contains(frames.Body.String(), `"frames"`) {
		t.Errorf("frames = %s", frames.Body)
	}
	for _, path := range []string{"/rca/snapshots/" + unknownID, "/rca/snapshots/nope"} {
		wantError(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+created.Token+path, ""), 404, "not_found", "public link not found")
	}

	text, _ := json.Marshal(map[string]string{"markdown": "a newer finding"})
	if _, err := w.obs.AddBlock(ctxAs(t, admin), admin, o, observations.BlockInput{Kind: observations.KindText, Body: text}); err != nil {
		t.Fatal(err)
	}
	w.publish(t, admin, o)
	view.SupersededBy = nil
	if err := json.Unmarshal(w.api.do(t, "", http.MethodGet, "/api/v1/public/"+created.Token+"/rca", "").Body.Bytes(), &view); err != nil || view.SupersededBy == nil || *view.SupersededBy != 2 || view.Revision != 1 {
		t.Errorf("after a second revision: %+v %v", view, err)
	}

	wantStatus(t, w.api.do(t, "admin", http.MethodDelete, "/api/v1/observations/"+o.String()+"/public-links/"+created.Link.ID, ""), http.StatusNoContent)
	wantError(t, w.api.do(t, "admin", http.MethodDelete, "/api/v1/observations/"+o.String()+"/public-links/"+created.Link.ID, ""), 404, "not_found", "public link not found")
	wantError(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+created.Token+"/rca", ""), 404, "not_found", "public link not found")
	wantError(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+created.Token+"/rca/snapshots/"+snapshot, ""), 404, "not_found", "public link not found")
	w.logs.Find(t, "deleted an RCA public link")
}

func TestAnRCALinkStopsOpeningOnceExpiredOrMovedWhereItCannotBeShared(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	expiring := w.observation(t, admin, w.general, "Expiring")
	moved := w.observation(t, admin, w.general, "Moved")
	w.publish(t, admin, expiring)
	w.publish(t, admin, moved)
	soon := w.shareRCA(t, "admin", expiring, 1, `{"expires_at":"`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"}`)
	kept := w.shareRCA(t, "admin", moved, 1, `{}`)
	if soon.Link.ExpiresAt == nil {
		t.Fatal("no expiry")
	}
	w.db.Exec(t, `UPDATE public_links SET expires_at = now() - interval '1 second' WHERE id = $1`, soon.Link.ID)
	w.db.Exec(t, `UPDATE observations SET folder_id = $1 WHERE id = $2`, foldertest.AdminsOnly(t, w.db, "Admins"), moved)

	for _, token := range []string{soon.Token, kept.Token, "nope", "pub_" + strings.Repeat("b", 43)} {
		wantError(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+token+"/rca", ""), 404, "not_found", "public link not found")
	}
	listed := decode[struct {
		PublicLinks []rcaLinkJSON `json:"public_links"`
	}](t, w.api.do(t, "admin", http.MethodGet, rcaLinksURL(expiring, 1), ""))
	if len(listed.PublicLinks) != 1 || !listed.PublicLinks[0].Expired || listed.PublicLinks[0].State != "expired" {
		t.Errorf("listed = %+v", listed)
	}
}

func TestAnRCALinkNeedsAManagerAndAShareableRevision(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	shared := w.observation(t, admin, w.general, "Shared")
	w.publish(t, admin, shared)
	hidden := w.observation(t, admin, foldertest.Restricted(t, w.db, "Secret", "sre"), "Hidden")
	personal, err := w.access.CreationFolder(ctxAs(t, ed), ed, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	mine := w.observation(t, ed, w.general, "Mine")
	w.publish(t, ed, mine)
	w.db.Exec(t, `UPDATE observations SET folder_id = $1 WHERE id = $2`, personal.ID, mine)
	adminsOnly := w.observation(t, admin, foldertest.AdminsOnly(t, w.db, "Admins"), "Admins")
	w.publish(t, admin, adminsOnly)
	scoped := w.observation(t, admin, w.general, "Scoped")
	rca := w.publish(t, admin, scoped)
	link := w.shareRCA(t, "admin", shared, 1, `{}`)
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	for _, tc := range []struct {
		name, as, method, target, body string
		status                         int
		code, msg                      string
	}{
		{"an editor shares", "ed", "POST", rcaLinksURL(shared, 1), `{}`, 403, forbidden.Code, ""},
		{"an editor lists", "ed", "GET", rcaLinksURL(shared, 1), "", 403, forbidden.Code, ""},
		{"an editor revokes", "ed", "DELETE", "/api/v1/observations/" + shared.String() + "/public-links/" + link.Link.ID, "", 403, forbidden.Code, ""},
		{"a hidden observation", "ed", "GET", rcaLinksURL(hidden, 1), "", 404, "not_found", observations.ErrNotFound.Error()},
		{"an unknown observation", "admin", "POST", rcaLinksURL(id(t, unknownID), 1), `{}`, 404, "not_found", observations.ErrNotFound.Error()},
		{"an unknown revision", "admin", "POST", rcaLinksURL(shared, 7), `{}`, 404, "not_found", observations.ErrRevisionNotFound.Error()},
		{"an unknown revision's links", "admin", "GET", rcaLinksURL(shared, 7), "", 404, "not_found", observations.ErrRevisionNotFound.Error()},
		{"a bad revision", "admin", "POST", "/api/v1/observations/" + shared.String() + "/rcas/zero/public-links", `{}`, 400, "invalid_request", ""},
		{"a bad observation id", "admin", "POST", "/api/v1/observations/nope/rcas/1/public-links", `{}`, 400, "invalid_request", ""},
		{"a bad link id", "admin", "DELETE", "/api/v1/observations/" + shared.String() + "/public-links/nope", "", 400, "invalid_request", ""},
		{"an unknown link", "admin", "DELETE", "/api/v1/observations/" + shared.String() + "/public-links/" + unknownID, "", 404, "not_found", "public link not found"},
		{"a personal observation", "ed", "POST", rcaLinksURL(mine, 1), `{}`, 403, forbidden.Code, public.ErrRCAPersonalFolder.Error()},
		{"an admins-only observation", "admin", "POST", rcaLinksURL(adminsOnly, 1), `{}`, 409, "admins_only_folder", public.ErrRCAAdminsOnly.Error()},
		{"a user-scoped snapshot", "admin", "POST", rcaLinksURL(scoped, rca.Revision), `{}`, 422, "user_scoped", public.ErrRCAUserScoped.Error()},
		{"a past expiry", "admin", "POST", rcaLinksURL(shared, 1), `{"expires_at":"` + past + `"}`, 422, "invalid_expiry", public.ErrInvalidExpiry.Error()},
		{"an expiry that is not a time", "admin", "POST", rcaLinksURL(shared, 1), `{"expires_at":"soon"}`, 400, "invalid_request", "expires_at must be an RFC 3339 time"},
		{"a body that is not JSON", "admin", "POST", rcaLinksURL(shared, 1), `[`, 400, "invalid_request", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, w.api.do(t, tc.as, tc.method, tc.target, tc.body), tc.status, tc.code, tc.msg)
		})
	}
	if n := w.count(t, `SELECT count(*) FROM public_links`); n != 1 {
		t.Errorf("links = %d, want 1", n)
	}
}

func TestAnObservationHasAtMostTwentyRCALinks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	o := w.observation(t, admin, w.general, "Busy")
	rca := w.publish(t, admin, o)
	for i := range 20 {
		w.db.Exec(t, `INSERT INTO public_links (workspace_id, rca_id, token_hash, display_prefix, variables, created_by_kind, created_by_id)
			VALUES ('00000000-0000-0000-0000-000000000001', $1, sha256($2::bytea), 'pub_aaaaaaaa', 'frozen', 'user', $3)`, rca.ID, fmt.Sprint(i), admin.ID)
	}

	wantError(t, w.api.do(t, "admin", http.MethodPost, rcaLinksURL(o, 1), `{}`), 409, "too_many_links", public.ErrTooManyRCALinks.Error())
}

func TestAnRCALinkExpiryChangesAndAnExpiredLinkOpensAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.user(t, "ed", auth.RoleEditor)
	admin := w.user(t, "admin", auth.RoleAdmin)
	o := w.observation(t, admin, w.general, "Checkout down")
	w.publish(t, admin, o)
	link := w.shareRCA(t, "admin", o, 1, `{}`)
	url := fmt.Sprintf("/api/v1/observations/%s/public-links/%s", o, link.Link.ID)
	later := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Second)

	rec := w.api.do(t, "admin", http.MethodPatch, url, `{"expires_at":"`+later.Format(time.RFC3339)+`"}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[rcaLinkJSON](t, rec); got.ID != link.Link.ID || got.Revision != 1 || *got.ExpiresAt != later.Format(time.RFC3339) {
		t.Errorf("updated = %+v", got)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'public_link.updated' AND target_id = $1 AND data->'object'->>'kind' = 'observation'`, link.Link.ID); n != 1 {
		t.Errorf("updated events = %d, want 1", n)
	}

	w.db.Exec(t, `UPDATE public_links SET expires_at = now() - interval '1 hour' WHERE id = $1`, link.Link.ID)
	wantError(t, w.api.do(t, "admin", http.MethodGet, "/api/v1/public/"+link.Token+"/rca", ""), 404, "not_found", "")
	wantStatus(t, w.api.do(t, "admin", http.MethodPatch, url, `{"expires_at":null}`), http.StatusOK)
	wantStatus(t, w.api.do(t, "admin", http.MethodGet, "/api/v1/public/"+link.Token+"/rca", ""), http.StatusOK)

	wantError(t, w.api.do(t, "ed", http.MethodPatch, url, `{"expires_at":null}`), 403, forbidden.Code, "")
	wantError(t, w.api.do(t, "admin", http.MethodPatch, url, `{"expires_at":"`+time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)+`"}`), 422, "invalid_expiry", "")
	wantError(t, w.api.do(t, "admin", http.MethodPatch, url, `{}`), 400, "invalid_request", "")
	wantError(t, w.api.do(t, "admin", http.MethodPatch, fmt.Sprintf("/api/v1/observations/%s/public-links/%s", o, unknownID), `{"expires_at":null}`), 404, "not_found", "")
}
