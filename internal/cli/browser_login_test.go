package cli

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

const userTestToken = "obp_user-token" //nolint:gosec // a test credential

type userServer struct {
	t   *testing.T
	srv *httptest.Server

	mu        sync.Mutex
	challenge string
	redirect  string
	label     string
	access    string
	stray     int
	ended     []string
	endStatus int

	tokenStatus int
	tokenReply  string
	meStatus    int
	workspaces  []string
}

func newUserServer(t *testing.T) *userServer {
	t.Helper()
	p := &userServer{t: t, endStatus: http.StatusNoContent}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/cli/token", p.token)
	mux.HandleFunc("GET /api/v1/instance", func(w http.ResponseWriter, _ *http.Request) {
		mode := "single"
		if p.workspaces != nil {
			mode = "multi"
		}
		_, _ = w.Write([]byte(`{"workspace_mode":"` + mode + `"}`))
	})
	mux.HandleFunc("GET /api/v1/me/workspaces", func(w http.ResponseWriter, _ *http.Request) {
		mine := memberWorkspaces{}
		for _, slug := range p.workspaces {
			mine.Workspaces = append(mine.Workspaces, memberWorkspace{Slug: slug})
		}
		_ = json.NewEncoder(w).Encode(mine)
	})
	mux.HandleFunc("GET /w/{slug}/api/v1/me", func(w http.ResponseWriter, r *http.Request) {
		if !slices.Contains(p.workspaces, r.PathValue("slug")) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found","code":"not_found"}`))
			return
		}
		_, _ = w.Write([]byte(`{"kind":"user","id":"` + id2 + `","name":"Ada"}`))
	})
	mux.HandleFunc("GET /api/v1/me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+userTestToken {
			t.Errorf("me Authorization %q", r.Header.Get("Authorization"))
		}
		if p.meStatus != 0 {
			w.WriteHeader(p.meStatus)
			return
		}
		_, _ = w.Write([]byte(`{"kind":"user","id":"` + id2 + `","name":"Ada"}`))
	})
	mux.HandleFunc("DELETE /api/v1/me/cli-sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+userTestToken {
			t.Errorf("logout Authorization %q", r.Header.Get("Authorization"))
		}
		p.mu.Lock()
		p.ended = append(p.ended, r.PathValue("id"))
		status := p.endStatus
		p.mu.Unlock()
		w.WriteHeader(status)
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

func (p *userServer) token(w http.ResponseWriter, r *http.Request) {
	if h := r.Header.Get("Authorization"); h != "" {
		p.t.Errorf("the code was sent with Authorization %q", h)
	}
	var in struct {
		Code         string `json:"code"`
		CodeVerifier string `json:"code_verifier"`
		RedirectURI  string `json:"redirect_uri"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		p.t.Errorf("token body: %v", err)
	}
	sum := sha256.Sum256([]byte(in.CodeVerifier))
	p.mu.Lock()
	defer p.mu.Unlock()
	if in.Code != "obl_code" || base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge || in.RedirectURI != p.redirect {
		p.t.Errorf("exchange %+v for challenge %s and redirect %s", in, p.challenge, p.redirect)
	}
	if p.tokenStatus != 0 {
		w.WriteHeader(p.tokenStatus)
	}
	_, _ = w.Write([]byte(cmp.Or(p.tokenReply, `{"token":"`+userTestToken+`","id":"`+id1+`","name":"Ada","access":"`+cmp.Or(p.access, "read")+`","expires_at":"`+at1+`"}`)))
}

func (p *userServer) browser(answer url.Values) func(string) error {
	return func(address string) error {
		u, err := url.Parse(address)
		if err != nil {
			return err
		}
		q := u.Query()
		if !strings.HasPrefix(address, p.srv.URL+"/api/v1/auth/cli/authorize?") || q.Get("code_challenge_method") != "S256" {
			p.t.Errorf("opened %s", address)
		}
		p.mu.Lock()
		p.challenge, p.redirect, p.label, p.access = q.Get("code_challenge"), q.Get("redirect_uri"), q.Get("label"), q.Get("access")
		p.mu.Unlock()
		stray, err := http.Get(q.Get("redirect_uri") + "?code=obl_other&state=forged") //nolint:noctx // the test's own loopback listener
		if err != nil {
			return err
		}
		_ = stray.Body.Close()
		p.mu.Lock()
		p.stray = stray.StatusCode
		p.mu.Unlock()
		answer.Set("state", q.Get("state"))
		resp, err := http.Get(q.Get("redirect_uri") + "?" + answer.Encode()) //nolint:noctx // the test's own loopback listener
		if err != nil {
			return err
		}
		return resp.Body.Close()
	}
}

type ran struct {
	out, err string
	failed   error
}

func runApp(t *testing.T, a *app, args ...string) ran {
	t.Helper()
	var stdout, stderr bytes.Buffer
	a.std = IO{In: strings.NewReader(""), Out: &stdout, Err: &stderr}
	a.version = "test"
	root := a.command()
	root.SetArgs(args)
	err := root.ExecuteContext(t.Context())
	return ran{out: stdout.String(), err: stderr.String(), failed: err}
}

func configIn(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv(envServer, "")
	t.Setenv(envToken, "")
	path := filepath.Join(dir, "observebase", "cli.json")
	if content != "" {
		writeFile(t, path, content)
	}
	return path
}

func readConfig(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestBrowserLoginSavesAUserTokenBesideTheKey(t *testing.T) {
	p := newUserServer(t)
	path := configIn(t, `{"server":"`+p.srv.URL+`","token":"`+testKey+`","theme":"dark"}`)
	got := runApp(t, &app{openBrowser: p.browser(url.Values{"code": {"obl_code"}})}, "login", "--browser")
	if got.failed != nil {
		t.Fatalf("login --browser = %v\n%s", got.failed, got.err)
	}
	if got.out != "Signed in to "+p.srv.URL+" as Ada until "+at1+" (read-only)\n" {
		t.Errorf("stdout %q", got.out)
	}
	if !strings.Contains(got.err, "Opening "+p.srv.URL+"/api/v1/auth/cli/authorize?") {
		t.Errorf("stderr %q", got.err)
	}
	if p.stray != http.StatusBadRequest {
		t.Errorf("a callback with another state answered %d", p.stray)
	}
	if want, _ := os.Hostname(); p.label != want && len(want) <= maxLoginLabelRunes {
		t.Errorf("label %q, want %q", p.label, want)
	}
	saved := readConfig(t, path)
	user, _ := saved["user"].(map[string]any)
	if saved["token"] != testKey || saved["server"] != p.srv.URL || saved["theme"] != "dark" ||
		user["server"] != p.srv.URL || user["token"] != userTestToken || user["id"] != id1 || user["expires_at"] != at1 || user["name"] != "Ada" {
		t.Errorf("saved %v", saved)
	}
}

func TestBrowserLoginToAnotherServerDropsTheSavedKey(t *testing.T) {
	p := newUserServer(t)
	path := configIn(t, `{"server":"https://other.example","workspace":"acme","token":"`+testKey+`"}`)
	got := runApp(t, &app{openBrowser: p.browser(url.Values{"code": {"obl_code"}})}, "login", "--browser", "--server", p.srv.URL, "--json")
	if got.failed != nil {
		t.Fatalf("login --browser = %v\n%s", got.failed, got.err)
	}
	if !strings.Contains(got.out, `"name":"Ada"`) {
		t.Errorf("stdout %q", got.out)
	}
	saved := readConfig(t, path)
	user, _ := saved["user"].(map[string]any)
	if _, kept := saved["token"]; kept || saved["workspace"] != nil || saved["server"] != p.srv.URL || user["server"] != p.srv.URL {
		t.Errorf("saved %v", saved)
	}
}

func TestBrowserLoginKeepsTheWorkspaceOfASavedKey(t *testing.T) {
	p := newUserServer(t)
	path := configIn(t, `{"server":"`+p.srv.URL+`","workspace":"acme","token":"`+testKey+`"}`)
	got := runApp(t, &app{openBrowser: p.browser(url.Values{"code": {"obl_code"}})}, "login", "--browser", "--json")
	if got.failed != nil {
		t.Fatalf("login --browser = %v\n%s", got.failed, got.err)
	}
	saved := readConfig(t, path)
	user, _ := saved["user"].(map[string]any)
	if saved["token"] != testKey || saved["workspace"] != "acme" || saved["server"] != p.srv.URL || user["server"] != p.srv.URL {
		t.Errorf("saved %v", saved)
	}
}

func TestBrowserLoginWithWriteAsksForChanges(t *testing.T) {
	p := newUserServer(t)
	configIn(t, "")
	got := runApp(t, &app{openBrowser: p.browser(url.Values{"code": {"obl_code"}})}, "login", "--browser", "--write", "--server", p.srv.URL)
	if got.failed != nil || p.access != "write" || got.out != "Signed in to "+p.srv.URL+" as Ada until "+at1+" (may make changes)\n" {
		t.Errorf("login --browser --write = %v, access %q, stdout %q", got.failed, p.access, got.out)
	}
	var usage usageError
	if got := runApp(t, &app{}, "login", "--write", "--server", p.srv.URL); !errors.As(got.failed, &usage) || !strings.HasPrefix(usage.Error(), "--write belongs to observebase login --browser") {
		t.Errorf("login --write = %v", got.failed)
	}
}

func TestBrowserLoginSavesTheWorkspaceItWorksIn(t *testing.T) {
	for _, c := range []struct {
		name, want, notice string
		mine, args         []string
	}{
		{"the only one", "acme", "", []string{"acme"}, nil},
		{"the one --workspace names", "beta", "", []string{"acme", "beta"}, []string{"--workspace", "beta"}},
		{"none of several", "", "This server has several workspaces and the sign-in names none", []string{"acme", "beta"}, nil},
	} {
		p := newUserServer(t)
		p.workspaces = c.mine
		path := configIn(t, "")
		args := append([]string{"login", "--browser", "--server", p.srv.URL}, c.args...)
		got := runApp(t, &app{openBrowser: p.browser(url.Values{"code": {"obl_code"}})}, args...)
		at := p.srv.URL
		if c.want != "" {
			at += "/w/" + c.want
		}
		if got.failed != nil || !strings.HasPrefix(got.out, "Signed in to "+at+" as Ada") || !strings.Contains(got.err, c.notice) {
			t.Errorf("%s = %v %q %q", c.name, got.failed, got.out, got.err)
		}
		saved := readConfig(t, path)
		user, _ := saved["user"].(map[string]any)
		if named, _ := user["workspace"].(string); named != c.want || (user["needs_workspace"] == true) != (c.want == "") || saved["workspace"] != nil {
			t.Errorf("%s saved %v", c.name, saved)
		}
	}

	p := newUserServer(t)
	p.workspaces = []string{"acme"}
	path := configIn(t, "")
	got := runApp(t, &app{openBrowser: p.browser(url.Values{"code": {"obl_code"}})}, "login", "--browser", "--server", p.srv.URL, "--workspace", "other")
	if got.failed == nil || !strings.HasPrefix(got.failed.Error(), "you belong to no workspace other on this server") {
		t.Errorf("a workspace the user is not in = %v", got.failed)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || len(p.ended) != 1 {
		t.Errorf("a refused workspace left a config (%v) or a live sign-in, ended %v", err, p.ended)
	}
}

func TestTheUserSignInIsReadableOnlyByItsUser(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows has no file modes")
	}
	p := newUserServer(t)
	path := configIn(t, "")
	if got := runApp(t, &app{openBrowser: p.browser(url.Values{"code": {"obl_code"}})}, "login", "--browser", "--server", p.srv.URL); got.failed != nil || strings.Contains(got.out+got.err, userTestToken) {
		t.Fatalf("login = %v %q %q", got.failed, got.out, got.err)
	}
	for name, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s mode = %v %v, want %v", name, info.Mode().Perm(), err, want)
		}
	}
}

func TestBrowserLoginReportsARefusedSignInAndSavesNothing(t *testing.T) {
	for _, c := range []struct {
		answer url.Values
		want   string
	}{
		{url.Values{"error": {"access_denied"}}, "the sign-in was cancelled in the browser"},
		{url.Values{"error": {"too_many_pending"}, "error_description": {"you have 5 CLI sign-ins waiting"}}, "the server refused the sign-in: you have 5 CLI sign-ins waiting (too_many_pending)"},
		{url.Values{}, "the browser came back without a sign-in code; run observebase login --browser again"},
	} {
		p := newUserServer(t)
		path := configIn(t, "")
		got := runApp(t, &app{openBrowser: p.browser(c.answer)}, "login", "--browser", "--server", p.srv.URL)
		if got.failed == nil || got.failed.Error() != c.want {
			t.Errorf("%v = %v", c.answer, got.failed)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%v saved a config: %v", c.answer, err)
		}
	}
}

func TestBrowserLoginSavesNothingWhenTheTokenIsNotUsable(t *testing.T) {
	for _, c := range []struct {
		name  string
		setUp func(*userServer)
		want  string
	}{
		{"a refused code", func(p *userServer) {
			p.tokenStatus, p.tokenReply = http.StatusBadRequest, `{"error":"the sign-in code is not valid","code":"invalid_grant"}`
		}, "the sign-in code is not valid (invalid_grant)"},
		{"a token the CLI cannot send", func(p *userServer) {
			p.tokenReply = `{"token":"obp_ bad","id":"` + id1 + `","name":"Ada","expires_at":"` + at1 + `"}`
		}, "the server sent a user token the CLI cannot use"},
		{"an answer that is not JSON", func(p *userServer) { p.tokenReply = `[]` }, ""},
		{"a token the server then refuses", func(p *userServer) { p.meStatus = http.StatusUnauthorized }, msgUserSignIn},
	} {
		p := newUserServer(t)
		c.setUp(p)
		path := configIn(t, "")
		got := runApp(t, &app{openBrowser: p.browser(url.Values{"code": {"obl_code"}})}, "login", "--browser", "--server", p.srv.URL)
		if got.failed == nil || c.want != "" && got.failed.Error() != c.want {
			t.Errorf("%s = %v", c.name, got.failed)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s saved a config: %v", c.name, err)
		}
	}
}

func TestLogoutWarnsWhenTheServerCannotEndTheUserSignIn(t *testing.T) {
	p := newUserServer(t)
	p.endStatus = http.StatusInternalServerError
	for _, tc := range []struct{ name, server, id, token string }{
		{"the server fails", p.srv.URL, id1, userTestToken},
		{"the saved server is not an address", "ftp://a.example", id1, userTestToken},
		{"the saved id is not an id", p.srv.URL, "x", userTestToken},
		{"the saved token is not a token", p.srv.URL, id1, "obp_ bad"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configIn(t, `{"user":{"server":"`+tc.server+`","token":"`+tc.token+`","id":"`+tc.id+`","expires_at":"`+at1+`"}}`)
			got := runApp(t, &app{}, "logout")
			if got.failed != nil || got.out != "Signed out\n" || !strings.HasPrefix(got.err, "Could not end the browser sign-in on the server: ") || !strings.HasSuffix(got.err, "it ends by itself at "+at1+"\n") {
				t.Errorf("logout = %v %q %q", got.failed, got.out, got.err)
			}
		})
	}
}

func TestBrowserLoginStillPrintsTheAddressWhenNoBrowserOpens(t *testing.T) {
	p := newUserServer(t)
	configIn(t, "")
	open := p.browser(url.Values{"code": {"obl_code"}})
	got := runApp(t, &app{openBrowser: func(address string) error {
		if err := open(address); err != nil {
			return err
		}
		return errors.New("xdg-open was not found")
	}}, "login", "--browser", "--server", p.srv.URL, "-q")
	if got.failed != nil || !strings.Contains(got.err, "If no browser opens, visit the address yourself.") || !strings.Contains(got.err, "Could not open the browser: xdg-open was not found") {
		t.Errorf("login = %v, stderr %q", got.failed, got.err)
	}
}

func TestBrowserLoginTakesNoKey(t *testing.T) {
	configIn(t, "")
	got := runApp(t, &app{}, "login", "--browser", "--with-token", "--server", "https://a.example")
	var usage usageError
	if !errors.As(got.failed, &usage) || usage.Error() != "observebase login --browser reads no key: drop --with-token" {
		t.Errorf("login = %v", got.failed)
	}
}

func TestLogoutEndsTheUserSignInAndForgetsBoth(t *testing.T) {
	p := newUserServer(t)
	user := `"user":{"server":"` + p.srv.URL + `","token":"` + userTestToken + `","id":"` + id1 + `","expires_at":"` + at1 + `","name":"Ada"}`
	path := configIn(t, `{"server":"`+p.srv.URL+`","token":"`+testKey+`",`+user+`}`)
	got := runApp(t, &app{}, "logout")
	if got.failed != nil || got.out != "Signed out; the key stays valid until it is revoked on the server\n" || got.err != "" {
		t.Errorf("logout = %v %q %q", got.failed, got.out, got.err)
	}
	if len(p.ended) != 1 || p.ended[0] != id1 {
		t.Errorf("ended %v", p.ended)
	}
	if saved := readConfig(t, path); len(saved) != 1 || saved["server"] != p.srv.URL {
		t.Errorf("saved %v", saved)
	}

	p.endStatus = http.StatusUnauthorized
	configIn(t, `{`+user+`}`)
	if got := runApp(t, &app{}, "logout"); got.failed != nil || got.out != "Signed out\n" || got.err != "" {
		t.Errorf("logout of an ended sign-in = %v %q %q", got.failed, got.out, got.err)
	}
}

func TestLogoutForgetsTheUserSignInWhenTheServerIsUnreachable(t *testing.T) {
	path := configIn(t, `{"user":{"server":"http://127.0.0.1:1","token":"`+userTestToken+`","id":"`+id1+`","expires_at":"`+at1+`"}}`)
	got := runApp(t, &app{}, "logout")
	if got.failed != nil || got.out != "Signed out\n" || !strings.HasPrefix(got.err, "Could not end the browser sign-in on the server: cannot reach the server at 127.0.0.1:1") || !strings.HasSuffix(got.err, "it ends by itself at "+at1+"\n") {
		t.Errorf("logout = %v %q %q", got.failed, got.out, got.err)
	}
	if saved := readConfig(t, path); len(saved) != 0 {
		t.Errorf("saved %v", saved)
	}
}

func TestTheCallbackAcceptsOnlyItsOwnStateOnce(t *testing.T) {
	t.Parallel()
	answers := make(chan url.Values, 1)
	h := callbackHandler("s1", answers)
	for _, target := range []string{"/callback?state=s2&code=c", "/other?state=s1&code=c", "/callback?code=c"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d", target, w.Code)
		}
	}
	for range 2 {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/callback?state=s1&code=c", nil))
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("answer = %d", w.Code)
		}
	}
	if q := <-answers; q.Get("code") != "c" || len(answers) != 0 {
		t.Errorf("answers %v, %d left", q, len(answers))
	}
}

func TestTheAuthorizeAddressCarriesThePKCEChallenge(t *testing.T) {
	t.Parallel()
	login, err := newBrowserLogin("http://127.0.0.1:5/callback")
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("https://observebase.example/prefix")
	u, err := url.Parse(login.authorizeURL(base, "", false))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	sum := sha256.Sum256([]byte(login.verifier))
	if u.Path != "/prefix/api/v1/auth/cli/authorize" || q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(sum[:]) || q.Get("state") != login.state || q.Has("label") || q.Has("access") || len(login.verifier) != 43 {
		t.Errorf("authorize %s", u)
	}
}

func TestAUserSignInIsSavedForOneServer(t *testing.T) {
	t.Parallel()
	server, _ := normalizeServer("https://observebase.example")
	var none *userToken
	for _, c := range []struct {
		p    *userToken
		want bool
	}{
		{none, false},
		{&userToken{Server: "https://observebase.example:443/"}, true},
		{&userToken{Server: "https://other.example"}, false},
		{&userToken{Server: "ftp://observebase.example"}, false},
	} {
		if got := c.p.savedFor(server); got != c.want {
			t.Errorf("%+v savedFor = %v", c.p, got)
		}
	}
}

func TestAKeyLoginKeepsTheUserSignInOnlyForItsServer(t *testing.T) {
	config := "cfg/observebase/cli.json"
	xdg := map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg"}
	me := []call{{req: "GET me", reply: `{"name":"Bot"}`}, {req: "GET instance", reply: `{"workspace_mode":"single"}`}}
	runCases(t, []cliCase{
		{
			name: "a key for another server drops the user sign-in", bare: true, env: xdg,
			files: map[string]string{config: `{"user":{"server":"https://other.example","token":"p","id":"` + id1 + `","expires_at":"` + at1 + `","name":"Ada"}}`},
			args:  []string{"login", "--server", "{server}", "--with-token", "-q"}, stdin: testKey, calls: me,
			want: map[string]string{config: "{\n  \"server\": \"{server}\",\n  \"token\": \"" + testKey + "\"\n}\n"},
		},
		{
			name: "a key for the same server keeps it", bare: true, env: xdg,
			files: map[string]string{config: `{"user":{"server":"{server}","token":"p","id":"` + id1 + `","expires_at":"` + at1 + `","name":"Ada"}}`},
			args:  []string{"login", "--server", "{server}", "--with-token", "-q"}, stdin: testKey, calls: me,
			want: map[string]string{config: "{\n  \"server\": \"{server}\",\n  \"token\": \"" + testKey + "\",\n  \"user\": {\n    \"server\": \"{server}\",\n    \"token\": \"p\",\n    \"id\": \"" + id1 + "\",\n    \"expires_at\": \"" + at1 + "\",\n    \"name\": \"Ada\"\n  }\n}\n"},
		},
		{
			name: "a user field of the wrong type is refused", bare: true, env: xdg,
			files: map[string]string{config: `{"user":1}`},
			args:  []string{"logout"}, code: 1,
			err: "{dir}/" + config + " is not a valid CLI config (fix or delete it): field \"user\": json: cannot unmarshal number into Go value of type cli.userToken\n",
		},
		{
			name: "a null user field is no sign-in", bare: true, env: xdg,
			files: map[string]string{config: `{"user":null}`},
			args:  []string{"logout"}, out: "No saved key\n",
		},
	})
}
