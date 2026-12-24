package auth

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/audit/audittest"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

const clientID = "observebase"

type grant struct {
	challenge string
	claims    map[string]any
}

type fakeIssuer struct {
	srv       *httptest.Server
	key       *rsa.PrivateKey
	issuer    string
	scopes    []string
	noIDToken bool

	mu     sync.Mutex
	grants map[string]grant
	tokens int
}

func newIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIssuer{key: key, grants: map[string]grant{}, scopes: []string{"openid", "email", "profile", "groups"}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", f.discovery)
	mux.HandleFunc("GET /keys", f.keys)
	mux.HandleFunc("POST /token", f.token)
	f.srv = httptest.NewServer(mux)
	f.issuer = f.srv.URL
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIssuer) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                f.issuer,
		"authorization_endpoint":                f.issuer + "/authorize",
		"token_endpoint":                        f.issuer + "/token",
		"jwks_uri":                              f.issuer + "/keys",
		"scopes_supported":                      f.scopes,
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

func (f *fakeIssuer) keys(w http.ResponseWriter, _ *http.Request) {
	pub := f.key.PublicKey
	writeJSON(w, http.StatusOK, map[string]any{"keys": []map[string]any{{
		"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
		"n": b64(pub.N.Bytes()), "e": b64(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

func (f *fakeIssuer) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	f.mu.Lock()
	g, ok := f.grants[r.PostForm.Get("code")]
	delete(f.grants, r.PostForm.Get("code"))
	f.tokens++
	f.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !ok || b64(sum[:]) != g.challenge {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	body := map[string]any{"access_token": "at-secret", "token_type": "Bearer", "expires_in": 60}
	if !f.noIDToken {
		body["id_token"] = f.sign(g.claims)
	}
	writeJSON(w, http.StatusOK, body)
}

func (f *fakeIssuer) sign(claims map[string]any) string {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	signing := b64(header) + "." + b64(payload)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	return signing + "." + b64(sig)
}

func (f *fakeIssuer) grant(challenge string, claims map[string]any) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	code := "code-" + b64([]byte(time.Now().String()))
	f.grants[code] = grant{challenge: challenge, claims: claims}
	return code
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type env struct {
	t      *testing.T
	d      *dbtest.Database
	svc    *Service
	router *gin.Engine
	logs   *logtest.Capture
	flush  func()
	idp    *fakeIssuer
}

func newEnv(t *testing.T, configure ...func(*Config, *fakeIssuer)) *env {
	t.Helper()
	return newEnvOn(t, dbtest.New(t), newIssuer(t), configure...)
}

func newEnvOn(t *testing.T, d *dbtest.Database, idp *fakeIssuer, configure ...func(*Config, *fakeIssuer)) *env {
	t.Helper()
	cfg := Config{
		PublicURL:           &url.URL{Scheme: "http", Host: "observebase.test"},
		IssuerURL:           idp.issuer,
		ClientID:            clientID,
		ClientSecret:        "client-secret-value",
		SessionTTL:          time.Hour,
		CLISessionTTL:       time.Hour,
		AllowedEmailDomains: []string{"example.com"},
		ProviderName:        "Fake",
		Version:             "test",
	}
	for _, c := range configure {
		c(&cfg, idp)
	}
	logger, logs := logtest.New()
	svc, err := New(cfg, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	svc.RecordChanges(d.DB, unrecorded{})
	mw, flush := audittest.Middleware(t, d)
	r := gin.New()
	r.Use(mw)
	routes := svc.Mount(r.Group("/api/v1"))
	probe := func(c *gin.Context) {
		p, _ := FromContext(c.Request.Context())
		c.JSON(http.StatusOK, p)
	}
	routes.GET("/probe", RoleViewer, Read, probe)
	routes.POST("/probe", RoleViewer, Write, probe)
	routes.POST("/admin-probe", RoleAdmin, BrowserOnly, RequireUser, probe)
	return &env{t: t, d: d, svc: svc, router: r, logs: logs, flush: flush, idp: idp}
}

type req struct {
	method  string
	path    string
	body    string
	header  map[string]string
	cookies []*http.Cookie
	named   *workspace.Name
}

func (e *env) do(r req) *httptest.ResponseRecorder {
	e.t.Helper()
	hr := httptest.NewRequestWithContext(e.t.Context(), cmpOr(r.method, http.MethodGet), r.path, strings.NewReader(r.body))
	for k, v := range r.header {
		hr.Header.Set(k, v)
	}
	for _, c := range r.cookies {
		hr.AddCookie(c)
	}
	if r.named != nil {
		hr = hr.WithContext(workspace.WithNamed(hr.Context(), *r.named))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, hr)
	return w
}

func cmpOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", w.Body, err)
	}
	return out
}

func cookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

type login struct {
	state, nonce, challenge string
	authorize               *url.URL
	cookie                  *http.Cookie
}

func (e *env) startLogin(returnTo string) login {
	e.t.Helper()
	w := e.do(req{path: "/api/v1/auth/login?return_to=" + url.QueryEscape(returnTo)})
	if w.Code != http.StatusFound {
		e.t.Fatalf("login = %d %s", w.Code, w.Body)
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		e.t.Fatal(err)
	}
	q := loc.Query()
	return login{state: q.Get("state"), nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), authorize: loc, cookie: cookie(w, "observebase_login")}
}

func (e *env) claims(l login, email string) map[string]any {
	return map[string]any{
		"iss": e.idp.issuer, "sub": "sub-" + email, "aud": clientID,
		"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": l.nonce,
		"email": email, "email_verified": true, "name": strings.Split(email, "@")[0],
	}
}

func (e *env) callback(l login, code string) *httptest.ResponseRecorder {
	e.t.Helper()
	var cookies []*http.Cookie
	if l.cookie != nil {
		cookies = append(cookies, l.cookie)
	}
	return e.do(req{path: "/api/v1/auth/callback?state=" + url.QueryEscape(l.state) + "&code=" + url.QueryEscape(code), cookies: cookies})
}

func (e *env) signIn(email string, edit ...func(map[string]any)) *http.Cookie {
	e.t.Helper()
	l := e.startLogin("/")
	claims := e.claims(l, email)
	for _, fn := range edit {
		fn(claims)
	}
	w := e.callback(l, e.idp.grant(l.challenge, claims))
	session := cookie(w, "observebase_session")
	if w.Code != http.StatusFound || session == nil || session.Value == "" {
		e.t.Fatalf("callback = %d %s, location %s", w.Code, w.Body, w.Header().Get("Location"))
	}
	return session
}

func (e *env) one(sql string, args ...any) string {
	e.t.Helper()
	var out string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), sql, args...).Scan(&out); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return out
}
