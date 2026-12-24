package auth

import (
	"net/http"
	"testing"
)

func (e *env) browserSessions(cookie *http.Cookie) []map[string]any {
	e.t.Helper()
	w := e.do(req{path: "/api/v1/me/sessions", cookies: []*http.Cookie{cookie}})
	if w.Code != http.StatusOK {
		e.t.Fatalf("list sessions = %d %s", w.Code, w.Body)
	}
	var out []map[string]any
	for _, s := range decode(e.t, w)["sessions"].([]any) {
		out = append(out, s.(map[string]any))
	}
	return out
}

func TestAUserListsAndEndsTheirOwnBrowserSessionsWithoutSeeingATokenOrAnotherUsers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first := e.signIn("root@example.com")
	second := e.signIn("root@example.com")
	other := e.signIn("pat@example.com")
	e.cliSignIn(first)

	listed := e.browserSessions(first)
	if len(listed) != 2 {
		t.Fatalf("sessions = %v, want the two browser sessions and no CLI session", listed)
	}
	var current, elsewhere string
	for _, s := range listed {
		if len(s) != 4 || s["created_at"] == nil || s["expires_at"] == nil {
			t.Errorf("session fields = %v", s)
		}
		if s["current"] == true {
			current = s["id"].(string)
		} else {
			elsewhere = s["id"].(string)
		}
	}
	if current == "" || elsewhere == "" {
		t.Fatalf("current %q, elsewhere %q", current, elsewhere)
	}
	if w := e.do(req{path: "/api/v1/me/sessions", cookies: []*http.Cookie{other}}); len(decode(t, w)["sessions"].([]any)) != 1 {
		t.Errorf("another user's list = %s", w.Body)
	}

	if w := e.do(req{method: http.MethodDelete, path: "/api/v1/me/sessions/" + elsewhere, cookies: []*http.Cookie{other}}); w.Code != http.StatusNotFound {
		t.Errorf("another user ending it = %d", w.Code)
	}
	if w := e.do(req{method: http.MethodDelete, path: "/api/v1/me/sessions/" + elsewhere, cookies: []*http.Cookie{first}}); w.Code != http.StatusNoContent {
		t.Errorf("ending another browser = %d %s", w.Code, w.Body)
	}
	if w := e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{second}}); w.Code != http.StatusUnauthorized && w.Code != http.StatusOK {
		t.Errorf("the ended browser = %d", w.Code)
	}
	if got := e.browserSessions(first); len(got) != 1 || got[0]["id"] != current {
		t.Errorf("after ending one = %v", got)
	}
	if w := e.do(req{method: http.MethodDelete, path: "/api/v1/me/sessions/" + elsewhere, cookies: []*http.Cookie{first}}); w.Code != http.StatusNotFound {
		t.Errorf("ending it twice = %d", w.Code)
	}
	if w := e.do(req{method: http.MethodDelete, path: "/api/v1/me/sessions/nope", cookies: []*http.Cookie{first}}); w.Code != http.StatusNotFound {
		t.Errorf("a malformed id = %d", w.Code)
	}

	e.flush()
	var ended []string
	for _, ev := range e.d.AuditEvents(t, "auth.session_end") {
		if ev.Outcome == "success" && ev.TargetKind == "session" {
			ended = append(ended, ev.TargetID)
		}
	}
	if len(ended) != 1 || ended[0] != elsewhere {
		t.Errorf("sessions ended and recorded = %v, want [%s]", ended, elsewhere)
	}
}

func TestEndingTheOtherBrowserSessionsKeepsTheCurrentOneAndTheCLISessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	here := e.signIn("root@example.com")
	there := e.signIn("root@example.com")
	e.signIn("root@example.com")
	other := e.signIn("pat@example.com")
	token, _ := e.cliSignIn(here)
	e.signIn("root@example.com")
	e.d.Exec(t, `UPDATE sessions SET expires_at = now() - interval '1 hour' WHERE id = (SELECT s.id FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.email = 'root@example.com' AND s.kind = 'browser' ORDER BY s.created_at DESC OFFSET 1 LIMIT 1)`)

	w := e.do(req{method: http.MethodDelete, path: "/api/v1/me/sessions", cookies: []*http.Cookie{here}})
	if w.Code != http.StatusOK || decode(t, w)["ended"] != 2.0 {
		t.Fatalf("end others = %d %s", w.Code, w.Body)
	}
	if got := e.browserSessions(here); len(got) != 1 || got[0]["current"] != true {
		t.Errorf("after = %v", got)
	}
	if w := e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{there}}); w.Code != http.StatusUnauthorized {
		t.Errorf("an ended browser = %d", w.Code)
	}
	if w := e.do(req{path: "/api/v1/me", header: bearer(token)}); w.Code != http.StatusOK {
		t.Errorf("the CLI token after ending browsers = %d", w.Code)
	}
	if w := e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{other}}); w.Code != http.StatusOK {
		t.Errorf("another user's browser = %d", w.Code)
	}

	e.flush()
	events := e.d.AuditEvents(t, "auth.sessions_end_others")
	if len(events) != 1 || events[0].Data["count"] != 2.0 || events[0].TargetKind != "user" {
		t.Errorf("events = %+v", events)
	}
}

func TestEndingTheCurrentSessionSignsThatBrowserOut(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	here := e.signIn("root@example.com")
	id := e.browserSessions(here)[0]["id"].(string)

	w := e.do(req{method: http.MethodDelete, path: "/api/v1/me/sessions/" + id, cookies: []*http.Cookie{here}})
	if w.Code != http.StatusNoContent || cookie(w, "observebase_session") == nil || cookie(w, "observebase_session").MaxAge >= 0 {
		t.Errorf("ending the current session = %d, cookie %v", w.Code, cookie(w, "observebase_session"))
	}
	if w := e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{here}}); w.Code != http.StatusUnauthorized {
		t.Errorf("after = %d", w.Code)
	}
}

func TestOnlyAUserInTheirBrowserReachesTheirSessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.signIn("root@example.com")
	token, _ := e.cliSignIn(root)
	id := e.browserSessions(root)[0]["id"].(string)
	admin := adminSession{e, root}
	_, account := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"bot"}`)
	_, created := admin.do(http.MethodPost, "/api/v1/service-accounts/"+account["id"].(string)+"/keys", `{"name":"k"}`)
	key := created["token"].(string)

	for name, tc := range map[string]req{
		"an anonymous list":       {path: "/api/v1/me/sessions"},
		"a user token lists":      {path: "/api/v1/me/sessions", header: bearer(token)},
		"a user token ends one":   {method: http.MethodDelete, path: "/api/v1/me/sessions/" + id, header: bearer(token)},
		"a user token ends other": {method: http.MethodDelete, path: "/api/v1/me/sessions", header: bearer(token)},
		"a key lists":             {path: "/api/v1/me/sessions", header: bearer(key)},
		"a key ends all":          {method: http.MethodDelete, path: "/api/v1/me/sessions", header: bearer(key)},
	} {
		if w := e.do(tc); w.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d %s", name, w.Code, w.Body)
		}
	}
	if got := e.browserSessions(root); len(got) != 1 {
		t.Errorf("a refused call changed the sessions: %v", got)
	}
}
