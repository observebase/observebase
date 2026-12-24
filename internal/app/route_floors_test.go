package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/tctest"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	routeFloorsPath = "testdata/route-floors.tsv"
	noSignIn        = "none"
)

type refusal struct {
	Code       string `json:"code"`
	NeededRole string `json:"needed_role"`

	NeededSignIn string `json:"needed_sign_in"`
}

func (p pathServer) refusalOf(s sent) (int, refusal) {
	p.t.Helper()
	status, raw, _ := p.send(s)
	var body refusal
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			p.t.Fatalf("%s %s refused with %q: %v", s.method, s.path, raw, err)
		}
	}
	return status, body
}

type callerWithoutARole struct {
	pathServer
	adminKey          string
	made              int
	cookie            string
	readCLI, writeCLI string
}

func (p pathServer) cliLogin(email string, access auth.Class) string {
	p.t.Helper()
	token, hash, err := opaquetoken.New("obp_")
	if err != nil {
		p.t.Fatal(err)
	}
	p.d.Exec(p.t, `INSERT INTO sessions (token_hash, user_id, expires_at, kind, cli_access) SELECT $1, id, now() + interval '1 hour', 'cli', $3 FROM users WHERE email = $2`, hash, email, string(access))
	return token
}

func (c *callerWithoutARole) renew() {
	c.t.Helper()
	c.made++
	email := fmt.Sprintf("caller-%d@example.com", c.made)
	c.cookie = c.user(email)
	c.readCLI, c.writeCLI = c.cliLogin(email, auth.Read), c.cliLogin(email, auth.Write)
}

func requestFor(op documentedOperation) sent {
	request := sent{method: op.method, path: "/api/v1" + op.path}
	if op.method != http.MethodGet && op.method != http.MethodDelete {
		request.body = "{}"
	}
	return request
}

func (c *callerWithoutARole) floorOf(op documentedOperation) string {
	c.t.Helper()
	request := requestFor(op)
	if status, _ := c.refusalOf(request); status != http.StatusUnauthorized {
		return noSignIn
	}
	signedIn := request
	signedIn.cookie = c.cookie
	status, refused := c.refusalOf(signedIn)
	if status == http.StatusUnauthorized {
		c.t.Fatalf("%s %s: the caller's session no longer works", op.method, op.template)
	}
	if status != http.StatusForbidden || refused.NeededRole == "" {
		c.renew()
		return string(auth.RoleSignedIn)
	}
	switch auth.Role(refused.NeededRole) {
	case auth.RoleSuperuser:
		return string(auth.RoleInstallSuperuser)
	case auth.RoleAdmin:
		if !op.install {
			break
		}
		asAdmin := request
		asAdmin.bearer = c.adminKey
		if _, refused := c.refusalOf(asAdmin); auth.Role(refused.NeededRole) == auth.RoleSuperuser {
			return string(auth.RoleInstallManager)
		}
	}
	return refused.NeededRole
}

func (c *callerWithoutARole) classOf(op documentedOperation) string {
	c.t.Helper()
	reaches := func(token string) (auth.Class, bool) {
		request := requestFor(op)
		request.bearer = token
		status, refused := c.refusalOf(request)
		if status == http.StatusUnauthorized {
			return auth.BrowserOnly, false
		}
		return auth.Class(refused.NeededSignIn), refused.Code != auth.CodeUserTokenScope
	}
	needed, readable := reaches(c.readCLI)
	if readable {
		return string(auth.Read)
	}
	if _, writable := reaches(c.writeCLI); writable != (needed == auth.Write) {
		c.t.Errorf("%s %s asks a read-only sign-in for %q, and one with writes gets through: %v", op.method, op.template, needed, writable)
	}
	return string(needed)
}

func TestEveryRouteKeepsItsListedFloorAndClass(t *testing.T) {
	tctest.LeaveToTheFullRun(t)
	t.Run("the server starts only when it registers exactly the documented routes", func(t *testing.T) {
		runPathServer(t, severalWorkspacesEdition(), func(*dbtest.Database) {}, map[string]string{"OBSERVEBASE_API_CONTRACT_CHECK": "true"})
	})
	p := runPathServer(t, severalWorkspacesEdition(), func(*dbtest.Database) {})
	p.client.Timeout = 30 * time.Second
	caller := &callerWithoutARole{pathServer: p, adminKey: p.key(workspace.Default())}
	p.d.Exec(t, `UPDATE service_accounts SET role = 'admin'`)
	caller.renew()
	var got []string
	for _, op := range documentedOperations(t) {
		if op.enterprise {
			continue
		}
		floor, class := caller.floorOf(op), noSignIn
		if floor != noSignIn {
			class = caller.classOf(op)
			caller.renew()
		}
		got = append(got, strings.Join([]string{op.method, "/api/v1" + op.template, floor, class}, "\t"))
	}
	slices.Sort(got)
	raw, err := os.ReadFile(routeFloorsPath)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if !slices.IsSorted(want) {
		t.Errorf("%s is not sorted", routeFloorsPath)
	}
	for _, route := range got {
		if !slices.Contains(want, route) {
			t.Errorf("the server answers with a floor or class that %s does not list: %q", routeFloorsPath, route)
		}
	}
	for _, route := range want {
		if !slices.Contains(got, route) {
			t.Errorf("%s lists a floor or class that the server does not keep: %q", routeFloorsPath, route)
		}
	}
}
