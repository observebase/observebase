package edition

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/ee/licensing"
	"github.com/observebase/observebase/ee/licensing/licensetest"
	"github.com/observebase/observebase/ee/samlsignin"
	"github.com/observebase/observebase/ee/samlsignin/samltest"
	"github.com/observebase/observebase/ee/scim"
	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
)

type reply struct {
	status  int
	to      string
	cookies []*http.Cookie
	body    string
}

func ask(t *testing.T, method, address string, form url.Values, cookies ...*http.Cookie) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, address, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply{resp.StatusCode, resp.Header.Get("Location"), resp.Cookies(), string(body)}
}

func ssoLabel(t *testing.T, s extensiontest.Server) string {
	t.Helper()
	body := ask(t, http.MethodGet, s.URL+"/api/v1/auth/session", nil).body
	var session struct {
		Label string `json:"sso_label"`
	}
	if err := json.Unmarshal([]byte(body), &session); err != nil {
		t.Fatal(err)
	}
	return session.Label
}

func useSAML(t *testing.T) samltest.KeyPair {
	t.Helper()
	keys := samltest.NewKeyPair(t, time.Now().Add(time.Hour))
	t.Setenv(samlsignin.MetadataFileSetting, samltest.MetadataFile(t, samltest.Metadata(keys)))
	return keys
}

func TestAUserSignsInWithSAMLOnce(t *testing.T) {
	idp := useSAML(t)
	s := runLicensed(t, licensing.SAML)
	if got := ssoLabel(t, s); got != "single sign-on" {
		t.Errorf("label = %q", got)
	}
	if got := ask(t, http.MethodGet, s.URL+samlsignin.MetadataPath, nil); got.status != http.StatusOK || !strings.Contains(got.body, s.URL+extension.SignInCallbackPath) {
		t.Errorf("metadata = %d %s", got.status, got.body)
	}

	begin := func() (url.Values, []*http.Cookie) {
		got := ask(t, http.MethodGet, s.URL+"/api/v1/auth/sso/login?return_to=/d/1", nil)
		request, query := samltest.ReadRequest(t, got.to)
		answer := samltest.Encode(t, samltest.SignedAssertion(t, idp, samltest.Answer(request, "u-1", "pat@example.com")))
		return url.Values{"RelayState": {query.Get("RelayState")}, "SAMLResponse": {answer}}, got.cookies
	}
	finish := func(form url.Values, cookies []*http.Cookie) (string, string) {
		got := ask(t, http.MethodPost, s.URL+extension.SignInCallbackPath, form, cookies...)
		for _, c := range got.cookies {
			if c.Name == "observebase_session" {
				return got.to, c.Value
			}
		}
		return got.to, ""
	}

	form, cookies := begin()
	to, session := finish(form, cookies)
	if to != "/d/1" || session == "" {
		t.Fatalf("sign-in went to %q", to)
	}
	var me struct{ Email, Name string }
	if answer := s.Send(t, session, http.MethodGet, "/api/v1/me", ""); json.Unmarshal(answer.Body, &me) != nil || me.Email != "pat@example.com" || me.Name != "Pat" {
		t.Errorf("me = %d %s", answer.Status, answer.Body)
	}
	if to, session := finish(form, cookies); to != "/login?error=state_mismatch" || session != "" {
		t.Errorf("the same answer again went to %q", to)
	}
	later, laterCookies := begin()
	later.Set("SAMLResponse", form.Get("SAMLResponse"))
	if to, session := finish(later, laterCookies); to != "/login?error=invalid_token" || session != "" {
		t.Errorf("the answer replayed in a later sign-in went to %q", to)
	}
}

func TestSAMLNeedsALicenseThatCoversIt(t *testing.T) {
	useSAML(t)
	s := runLicensed(t, licensing.Workspaces)
	if got := ssoLabel(t, s); got != "" {
		t.Errorf("label = %q", got)
	}
	got := ask(t, http.MethodGet, s.URL+"/api/v1/auth/sso/login", nil)
	if got.to != "/login?error=sign_in_off" {
		t.Errorf("sign-in went to %q", got.to)
	}
	got = ask(t, http.MethodPost, s.URL+extension.SignInCallbackPath, url.Values{"SAMLResponse": {"x"}})
	if got.to != "/login?error=sign_in_off" {
		t.Errorf("an answer went to %q", got.to)
	}
}

func TestSAMLStaysOnWhenItsLicenseEnds(t *testing.T) {
	useSAML(t)
	issuer := licensetest.NewIssuer(t)
	useFile(t, issuer.File(t, licensetest.Terms(time.Now().Add(-48*time.Hour), 24*time.Hour)))
	if got := ssoLabel(t, extensiontest.Run(t, set(issuer.Trust))); got != "single sign-on" {
		t.Errorf("label = %q", got)
	}
}

func TestABadSAMLOrSCIMSettingStopsTheServerAndSaysWhy(t *testing.T) {
	issuer := licensetest.NewIssuer(t)
	useFile(t, issuer.File(t, licensetest.Terms(time.Now().Add(-time.Hour), 24*time.Hour)))
	d := extensiontest.NewDatabaseWith(t, licensing.Migrations())
	metadata := samltest.MetadataFile(t, samltest.Metadata(samltest.NewKeyPair(t, time.Now().Add(time.Hour))))
	for name, c := range map[string]struct {
		settings map[string]string
		want     string
	}{
		"a missing metadata file": {map[string]string{samlsignin.MetadataFileSetting: "/nonexistent/idp.xml"}, samlsignin.MetadataFileSetting},
		"a short SCIM token":      {map[string]string{samlsignin.MetadataFileSetting: metadata, scim.TokenSetting: "short"}, scim.TokenSetting},
		"SCIM without SAML":       {map[string]string{scim.TokenSetting: scimToken}, "SCIM needs SAML"},
	} {
		c.settings["OBSERVEBASE_LICENSE_FILE"] = os.Getenv("OBSERVEBASE_LICENSE_FILE")
		var logs bytes.Buffer
		_, err := set(issuer.Trust).Configure(t.Context(), extension.ConfigureEnv{
			Lookup: func(name string) (string, bool) { v, ok := c.settings[name]; return v, ok },
			DB:     d.DB, Logger: slog.New(slog.NewTextHandler(&logs, nil)),
		})
		if err == nil || !strings.Contains(logs.String(), c.want) || strings.Contains(logs.String(), scimToken) {
			t.Errorf("%s = %v, logged %s", name, err, logs.String())
		}
	}
}

const scimToken = "0123456789abcdef0123456789abcdef"

func addUser(t *testing.T, s extensiontest.Server) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL+scim.Path+"/Users", strings.NewReader(`{"userName":"u-1","emails":[{"value":"pat@example.com"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+scimToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestAUserAddedWithSCIMSignsInWithSAMLToTheSameAccount(t *testing.T) {
	idp := useSAML(t)
	t.Setenv(scim.TokenSetting, scimToken)
	s := runLicensed(t)
	if got := addUser(t, s); got != http.StatusCreated {
		t.Fatalf("adding a user = %d", got)
	}
	begun := ask(t, http.MethodGet, s.URL+"/api/v1/auth/sso/login", nil)
	request, query := samltest.ReadRequest(t, begun.to)
	answer := samltest.Encode(t, samltest.SignedAssertion(t, idp, samltest.Answer(request, "u-1", "pat@example.com")))
	ask(t, http.MethodPost, s.URL+extension.SignInCallbackPath, url.Values{"RelayState": {query.Get("RelayState")}, "SAMLResponse": {answer}}, begun.cookies...)
	var users, sessions int
	if err := s.DB.SQLDB(t).QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM users WHERE email = 'pat@example.com'), (SELECT count(*) FROM sessions)`).Scan(&users, &sessions); err != nil || users != 1 || sessions != 1 {
		t.Errorf("%d users with %d sessions, %v, want one of each", users, sessions, err)
	}
}

func TestSCIMNeedsALicenseThatCoversIt(t *testing.T) {
	useSAML(t)
	t.Setenv(scim.TokenSetting, scimToken)
	if got := addUser(t, runLicensed(t, licensing.SAML)); got == http.StatusCreated || got == http.StatusUnauthorized {
		t.Errorf("adding a user = %d", got)
	}
}
