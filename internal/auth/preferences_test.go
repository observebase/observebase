package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func (e *env) setPreferences(session *http.Cookie, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(req{method: http.MethodPatch, path: "/api/v1/me/preferences", body: body, cookies: []*http.Cookie{session}})
}

func (e *env) wantPreferences(session *http.Cookie, want string) {
	e.t.Helper()
	for _, path := range []string{"/api/v1/me", "/api/v1/auth/session"} {
		body := decode(e.t, e.do(req{path: path, cookies: []*http.Cookie{session}}))
		got := "none"
		if held, ok := body["preferences"]; ok {
			raw, err := json.Marshal(held)
			if err != nil {
				e.t.Fatal(err)
			}
			got = string(raw)
		}
		if got != want {
			e.t.Errorf("%s preferences = %s, want %s", path, got, want)
		}
	}
}

func TestUserStatePreferencesFollowTheUserAndEachFieldIsSetAlone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	laptop, phone, other := e.signIn("root@example.com"), e.signIn("root@example.com"), e.signIn("pat@example.com")
	e.wantPreferences(laptop, `{"model":null,"time_zone":null}`)
	for _, step := range []struct{ body, want string }{
		{`{"time_zone":"Asia/Kolkata"}`, `{"model":null,"time_zone":"Asia/Kolkata"}`},
		{`{"model":{"model":"anthropic/m1","effort":"high"}}`, `{"model":{"effort":"high","model":"anthropic/m1"},"time_zone":"Asia/Kolkata"}`},
		{`{"model":{"model":"anthropic/m2","effort":null}}`, `{"model":{"effort":null,"model":"anthropic/m2"},"time_zone":"Asia/Kolkata"}`},
		{`{"time_zone":null}`, `{"model":{"effort":null,"model":"anthropic/m2"},"time_zone":null}`},
		{`{"time_zone":"UTC","model":null}`, `{"model":null,"time_zone":"UTC"}`},
	} {
		w := e.setPreferences(laptop, step.body)
		if w.Code != http.StatusOK {
			t.Fatalf("set %s = %d %s", step.body, w.Code, w.Body)
		}
		var answered any
		if err := json.Unmarshal(w.Body.Bytes(), &answered); err != nil {
			t.Fatal(err)
		}
		if raw, _ := json.Marshal(answered); string(raw) != step.want {
			t.Errorf("set %s answered %s, want %s", step.body, raw, step.want)
		}
		e.wantPreferences(phone, step.want)
	}
	e.wantPreferences(other, `{"model":null,"time_zone":null}`)
}

func TestUserStatePreferencesRefuseWhatNoClientCouldUse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	session := e.signIn("root@example.com")
	for body, want := range map[string]string{
		`{}`:                           "send time_zone, model or both",
		`{"time_zone":"Nowhere/Land"}`: "is not a known time zone",
		`{"time_zone":""}`:             "is not a known time zone",
		`{"time_zone":"` + strings.Repeat("z", 65) + `"}`:                    "at most 64 bytes",
		`{"model":{"model":"","effort":null}}`:                               "model.model must be",
		`{"model":{"model":"a b","effort":null}}`:                            "model.model must be",
		`{"model":{"model":"` + strings.Repeat("m", 201) + `"}}`:             "model.model must be",
		`{"model":{"model":"m","effort":""}}`:                                "model.effort must be",
		`{"model":{"model":"m","effort":"` + strings.Repeat("e", 33) + `"}}`: "model.effort must be",
		`{"model":{"model":"m","speed":"fast"}}`:                             "valid JSON with known fields",
		`{"theme":"dark"}`:                                                   "valid JSON with known fields",
	} {
		if w := e.setPreferences(session, body); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), want) {
			t.Errorf("set %s = %d %s, want 400 naming %q", body, w.Code, w.Body, want)
		}
	}
	e.wantPreferences(session, `{"model":null,"time_zone":null}`)
}

func TestUserStatePreferencesAreOnlyForUsers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := adminSession{e, e.signIn("root@example.com")}
	_, account := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"ci-bot","role":"viewer"}`)
	_, created := admin.do(http.MethodPost, "/api/v1/service-accounts/"+account["id"].(string)+"/keys", `{"name":"deploy"}`)
	key := bearer(created["token"].(string))
	if w := e.do(req{method: http.MethodPatch, path: "/api/v1/me/preferences", body: `{"time_zone":"UTC"}`, header: key}); w.Code != http.StatusForbidden {
		t.Errorf("a key set preferences: %d %s", w.Code, w.Body)
	}
	me := decode(t, e.do(req{path: "/api/v1/me", header: key}))
	if _, has := me["preferences"]; has || me["kind"] != "service_account" {
		t.Errorf("a key's /me = %v, want no preferences", me)
	}
}

func TestUserStatePreferencesThatCannotBeReadOrSavedNeverEndTheSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	session := e.signIn("root@example.com")
	e.d.Exec(t, `DROP TABLE user_preferences`)
	e.wantPreferences(session, "none")
	if body := decode(t, e.do(req{path: "/api/v1/auth/session", cookies: []*http.Cookie{session}})); body["authenticated"] != true {
		t.Errorf("session without preferences = %v", body)
	}
	if w := e.setPreferences(session, `{"time_zone":"Asia/Kolkata"}`); w.Code != http.StatusInternalServerError {
		t.Errorf("a failed save = %d %s", w.Code, w.Body)
	}
	if logs := e.logs.String(); !strings.Contains(logs, "preferences_read_failed") || !strings.Contains(logs, "preferences_write_failed") || strings.Contains(logs, "Kolkata") {
		t.Errorf("logs = %s", logs)
	}
}
