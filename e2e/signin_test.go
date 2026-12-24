//go:build e2e

package e2e

import (
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
)

type me struct {
	Kind, Email, Role string
}

type accountKey struct {
	Token string
	Key   struct {
		ID        string
		AccountID string `json:"service_account_id"`
	}
}

var loginForm = regexp.MustCompile(`<form method="post" action="([^"]+)"`)

func signIn(email string) (session caller, landed string, err error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return caller{}, "", err
	}
	browser := &http.Client{Jar: jar, Timeout: callLimit, Transport: transport}
	page, err := browser.Get(baseURL + "/api/v1/auth/login?return_to=/")
	if err != nil {
		return caller{}, "", errors.New(redacted(err.Error()))
	}
	defer func() { _ = page.Body.Close() }()
	body, err := io.ReadAll(page.Body)
	if err != nil {
		return caller{}, "", err
	}
	form := loginForm.FindSubmatch(body)
	if form == nil {
		return caller{}, "", fmt.Errorf("sign-in of %s answered %d without a login form at %s", email, page.StatusCode, redacted(page.Request.URL.String()))
	}
	action, err := page.Request.URL.Parse(html.UnescapeString(string(form[1])))
	if err != nil {
		return caller{}, "", errors.New(redacted(err.Error()))
	}
	done, err := browser.PostForm(action.String(), url.Values{"login": {email}, "password": {"password"}})
	if err != nil {
		return caller{}, "", errors.New(redacted(err.Error()))
	}
	server, err := url.Parse(baseURL)
	if err != nil {
		return caller{}, "", err
	}
	session = caller{name: email, sign: func(r *http.Request) {
		r.Header.Set("Origin", baseURL)
		for _, cookie := range jar.Cookies(server) {
			r.AddCookie(cookie)
		}
	}}
	return session, done.Request.URL.String(), done.Body.Close()
}

func mustSignIn(t *testing.T, email string) caller {
	t.Helper()
	session, landed, err := signIn(email)
	if err != nil {
		t.Fatal(err)
	}
	if landed != baseURL+"/" {
		t.Fatalf("want %s back at %s/ after sign-in, got %s", email, baseURL, redacted(landed))
	}
	return session
}

var signInAdmin = sync.OnceValues(func() (caller, error) {
	session, landed, err := signIn("admin@example.com")
	if err == nil && landed != baseURL+"/" {
		err = fmt.Errorf("want admin@example.com back at %s/ after sign-in, got %s", baseURL, redacted(landed))
	}
	return session, err
})

func admin(t *testing.T) caller {
	t.Helper()
	session, err := signInAdmin()
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func newKey(t *testing.T, role string) (caller, accountKey) {
	t.Helper()
	by, name := admin(t), unique("e2e-"+role)
	account := read[struct{ ID string }](t, by.post(t, "/api/v1/service-accounts", map[string]any{"name": name}).want(t, http.StatusCreated)).ID
	by.send(t, http.MethodPatch, "/api/v1/service-accounts/"+account, map[string]any{"role": role}).want(t, http.StatusOK)
	made := read[accountKey](t, by.post(t, "/api/v1/service-accounts/"+account+"/keys", map[string]any{"name": "e2e"}).want(t, http.StatusCreated))
	return withKey("the "+role+" key", made.Token), made
}

func adminKey(t *testing.T) caller {
	t.Helper()
	key, _ := newKey(t, "admin")
	return key
}

func TestAnAnonymousRequestIsRefusedWithABearerChallenge(t *testing.T) {
	t.Parallel()
	got := nobody.get(t, "/api/v1/me").want(t, http.StatusUnauthorized)
	if challenge := got.header.Get("WWW-Authenticate"); !strings.HasPrefix(challenge, "Bearer") {
		t.Errorf("WWW-Authenticate = %q, want a Bearer challenge", challenge)
	}
}

func TestTheAdminSignsInThroughTheProvider(t *testing.T) {
	t.Parallel()
	got := admin(t).get(t, "/api/v1/me").want(t, http.StatusOK)
	got.must(t, read[me](t, got) == me{Kind: "user", Email: "admin@example.com", Role: "superuser"}, "the session of admin@example.com as a Superuser")
}

func TestAUserOutsideTheAllowedDomainsGetsNoSession(t *testing.T) {
	t.Parallel()
	session, landed, err := signIn("outsider@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(landed, baseURL+"/login?error=") {
		t.Errorf("want the outsider at the login error page, got %s", redacted(landed))
	}
	session.get(t, "/api/v1/me").want(t, http.StatusUnauthorized)
}

func TestSigningOutEndsTheSession(t *testing.T) {
	t.Parallel()
	editor := mustSignIn(t, "editor@example.com")
	got := editor.get(t, "/api/v1/me").want(t, http.StatusOK)
	got.must(t, read[me](t, got).Role == "editor", "an Editor")
	editor.post(t, "/api/v1/auth/logout", nil).want(t, http.StatusNoContent)
	editor.get(t, "/api/v1/me").want(t, http.StatusUnauthorized)
}

func TestACookieChangesNothingFromAnotherOrigin(t *testing.T) {
	t.Parallel()
	admin(t).with("Origin", "http://evil.example").
		post(t, "/api/v1/folders", map[string]any{"title": unique("e2e cross-origin")}).
		refused(t, http.StatusForbidden, "csrf_rejected")
}

func TestAKeyActsAsItsAccountButManagesNoAccounts(t *testing.T) {
	t.Parallel()
	for _, role := range []string{"viewer", "admin"} {
		key, _ := newKey(t, role)
		got := key.get(t, "/api/v1/me").want(t, http.StatusOK)
		who := read[me](t, got)
		got.must(t, who.Kind == "service_account" && who.Role == role, "a service account with the role "+role)

		name := unique("e2e-by-key")
		key.post(t, "/api/v1/service-accounts", map[string]any{"name": name}).want(t, http.StatusForbidden)
		listed := admin(t).get(t, "/api/v1/service-accounts").want(t, http.StatusOK)
		listed.must(t, !strings.Contains(string(listed.body), name), "no account made by a key")
	}
}

func TestARevokedKeyIsRefused(t *testing.T) {
	t.Parallel()
	key, made := newKey(t, "viewer")
	key.get(t, "/api/v1/me").want(t, http.StatusOK)
	admin(t).send(t, http.MethodDelete, "/api/v1/service-accounts/"+made.Key.AccountID+"/keys/"+made.Key.ID, nil).want(t, http.StatusNoContent)
	key.get(t, "/api/v1/me").want(t, http.StatusUnauthorized)
}
