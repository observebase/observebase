package cli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"sync"
	"time"
)

const (
	browserLoginWait   = 10 * time.Minute
	loopbackCallback   = "/callback"
	maxLoginLabelRunes = 64
)

type userSignIn struct {
	Token     string `json:"token"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Access    string `json:"access"`
	ExpiresAt string `json:"expires_at"`
}

const accessWrite = "write"

type browserLogin struct {
	redirect  string
	state     string
	verifier  string
	challenge string
}

func newBrowserLogin(redirect string) (browserLogin, error) {
	state, err := randomText()
	if err != nil {
		return browserLogin{}, err
	}
	verifier, err := randomText()
	if err != nil {
		return browserLogin{}, err
	}
	sum := sha256.Sum256([]byte(verifier))
	return browserLogin{redirect: redirect, state: state, verifier: verifier, challenge: base64.RawURLEncoding.EncodeToString(sum[:])}, nil
}

func randomText() (string, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", fmt.Errorf("make a sign-in secret: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(secret), nil
}

func (l browserLogin) authorizeURL(base *url.URL, label string, write bool) string {
	u := base.JoinPath("api", "v1", "auth", "cli", "authorize")
	q := url.Values{"redirect_uri": {l.redirect}, "state": {l.state}, "code_challenge": {l.challenge}, "code_challenge_method": {"S256"}}
	if label != "" {
		q.Set("label", label)
	}
	if write {
		q.Set("access", accessWrite)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func hostLabel() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	if runes := []rune(name); len(runes) > maxLoginLabelRunes {
		return string(runes[:maxLoginLabelRunes])
	}
	return name
}

func (a *app) runBrowserLogin(ctx context.Context, path string, saved fileConfig, addr address) error {
	base := addr.root
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen for the browser on this computer: %w", err)
	}
	defer func() { _ = listener.Close() }()
	login, err := newBrowserLogin("http://" + listener.Addr().String() + loopbackCallback)
	if err != nil {
		return err
	}
	answers := make(chan url.Values, 1)
	srv := &http.Server{Handler: callbackHandler(login.state, answers), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(listener) }()
	defer func() { _ = srv.Close() }()

	a.sendToBrowser(login.authorizeURL(base, hostLabel(), a.writingLogin))
	code, err := waitForCode(ctx, answers)
	if err != nil {
		return err
	}
	issued, err := a.exchangeCode(ctx, base, login, code)
	if err != nil {
		return err
	}
	user := &userToken{Server: base.String(), Token: issued.Token, ID: issued.ID, ExpiresAt: issued.ExpiresAt, Name: issued.Name}
	out := a.output()
	me, err := a.enterWorkspace(ctx, out, addr, user)
	if err != nil {
		a.endUserSignIn(ctx, out, user)
		return err
	}
	if !savedServerIs(saved.Server, base) {
		saved.Token, saved.Workspace = "", ""
	}
	saved.Server = base.String()
	saved.User = user
	if err := saveFileConfig(path, saved); err != nil {
		return err
	}
	if a.json {
		out.body(me)
		return nil
	}
	reach := "read-only"
	if issued.Access == accessWrite {
		reach = "may make changes"
	}
	out.confirm("Signed in to %s as %s until %s (%s)", address{root: base, workspace: user.Workspace}.base().String(), text(issued.Name), text(issued.ExpiresAt), reach)
	return nil
}

func (a *app) enterWorkspace(ctx context.Context, out *output, addr address, user *userToken) ([]byte, error) {
	c, err := a.clientFor(addr, user.Token)
	if err != nil {
		return nil, err
	}
	me, err := c.get(ctx, "me", nil)
	if err != nil || addr.workspace != "" {
		user.Workspace = addr.workspace
		return me, err
	}
	multi, workspaces, err := servedWorkspaces(ctx, c)
	if err != nil || !multi {
		return me, err
	}
	if user.Workspace = onlyWorkspace(workspaces); user.Workspace != "" {
		return me, nil
	}
	user.Unplaced = true
	out.notice("This server has several workspaces and the sign-in names none: pass --workspace <slug> to each command, or sign in again with it. observebase workspaces mine lists yours")
	return me, nil
}

func (a *app) sendToBrowser(address string) {
	_, _ = fmt.Fprintf(a.std.Err, "Opening %s\nAllow the sign-in there. If no browser opens, visit the address yourself.\n", address)
	open := a.openBrowser
	if open == nil {
		open = func(address string) error { return openInBrowser(runtime.GOOS, address) }
	}
	if err := open(address); err != nil {
		_, _ = fmt.Fprintf(a.std.Err, "Could not open the browser: %s\n", text(err.Error()))
	}
}

func callbackHandler(state string, answers chan<- url.Values) http.Handler {
	var once sync.Once
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != loopbackCallback || q.Get("state") != state {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "This is not the answer the observebase CLI is waiting for.\n")
			return
		}
		_, _ = io.WriteString(w, "The observebase CLI has the answer. Close this tab and return to the terminal.\n")
		once.Do(func() { answers <- q })
	})
}

func waitForCode(ctx context.Context, answers <-chan url.Values) (string, error) {
	timer := time.NewTimer(browserLoginWait)
	defer timer.Stop()
	select {
	case q := <-answers:
		return codeOf(q)
	case <-ctx.Done():
		return "", errInterrupted
	case <-timer.C:
		return "", errors.New("no answer from the browser within 10 minutes; run observebase login --browser again")
	}
}

func codeOf(q url.Values) (string, error) {
	switch problem := q.Get("error"); {
	case problem == "access_denied":
		return "", errors.New("the sign-in was cancelled in the browser")
	case problem != "":
		return "", fmt.Errorf("the server refused the sign-in: %s (%s)", text(q.Get("error_description")), text(problem))
	case q.Get("code") == "":
		return "", errors.New("the browser came back without a sign-in code; run observebase login --browser again")
	}
	return q.Get("code"), nil
}

func (a *app) exchangeCode(ctx context.Context, base *url.URL, login browserLogin, code string) (userSignIn, error) {
	data, err := a.keylessClient(address{root: base}).post(ctx, "auth/cli/token", map[string]string{"code": code, "code_verifier": login.verifier, "redirect_uri": login.redirect})
	if err != nil {
		return userSignIn{}, err
	}
	issued, err := decode[userSignIn](data)
	if err != nil {
		return userSignIn{}, err
	}
	if !validToken(issued.Token) {
		return userSignIn{}, errors.New("the server sent a user token the CLI cannot use")
	}
	return issued, nil
}

func (a *app) endUserSignIn(ctx context.Context, out *output, p *userToken) {
	err := a.deleteUserSession(ctx, p)
	var api *apiError
	switch {
	case err == nil, errors.Is(err, errUnauthorized), errors.As(err, &api) && api.status == http.StatusNotFound:
	case errors.Is(err, errInterrupted):
		out.warn("Stopped before the server ended the browser sign-in; it ends by itself at %s", text(p.ExpiresAt))
	default:
		out.warn("Could not end the browser sign-in on the server: %s; it ends by itself at %s", text(err.Error()), text(p.ExpiresAt))
	}
}

func (a *app) deleteUserSession(ctx context.Context, p *userToken) error {
	base, err := normalizeServer(p.Server)
	if err != nil {
		return err
	}
	id, err := parseID(p.ID)
	if err != nil {
		return err
	}
	c, err := a.clientFor(address{root: base}, p.Token)
	if err != nil {
		return err
	}
	_, err = c.delete(ctx, "me/cli-sessions/"+id)
	return err
}
