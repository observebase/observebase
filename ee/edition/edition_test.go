package edition

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/ee/audit"
	"github.com/observebase/observebase/ee/licensing"
	"github.com/observebase/observebase/ee/licensing/licensetest"
	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
)

func TestMain(m *testing.M) { os.Exit(extensiontest.Main(m)) }

func TestTheEnterpriseServerCreatesServesAndSuspendsAWorkspaceOnlyForSuperusers(t *testing.T) {
	s := runLicensed(t)
	root, plain := s.SignIn(t, "root", true), s.SignIn(t, "pat", false)

	readOnly, changes := s.SignInFromCLI(t, "pat", extension.Read), s.SignInFromCLI(t, "pat", extension.Write)

	id := uuid.NewString()
	for route, class := range map[string]extension.Class{
		"GET /workspaces":                             extension.Read,
		"POST /workspaces":                            extension.Write,
		"PATCH /workspaces/" + id:                     extension.Write,
		"DELETE /workspaces/" + id:                    extension.Write,
		"GET /workspaces/" + id + "/members":          extension.Read,
		"PUT /workspaces/" + id + "/members/" + id:    extension.Write,
		"DELETE /workspaces/" + id + "/members/" + id: extension.Write,
		"GET /install/users":                          extension.Read,
		"GET /install/audit/events":                   extension.Read,
		"GET /install/audit/events/" + id:             extension.Read,
		"GET /license":                                extension.Read,
		"GET /license/usage":                          extension.Read,
		"POST /license":                               extension.BrowserOnly,
	} {
		method, path, _ := strings.Cut(route, " ")
		if got := s.Send(t, plain, method, "/api/v1"+path, "").Status; got != http.StatusForbidden {
			t.Errorf("%s for an Admin who is not a Superuser = %d", route, got)
		}
		for token, access := range map[string]extension.Class{readOnly: extension.Read, changes: extension.Write} {
			want := "forbidden_role"
			if class == extension.BrowserOnly || class == extension.Write && access == extension.Read {
				want = "user_token_scope"
			}
			var refused struct{ Code string }
			answer := s.SendFromCLI(t, token, method, "/api/v1"+path, "")
			if err := json.Unmarshal(answer.Body, &refused); err != nil || answer.Status != http.StatusForbidden || refused.Code != want {
				t.Errorf("%s for a CLI sign-in with %s access = %d %q, want 403 %q", route, access, answer.Status, refused.Code, want)
			}
		}
	}

	answer := s.Send(t, root, http.MethodPost, "/api/v1/workspaces", `{"slug":"payments","name":"Payments"}`)
	var created struct{ ID string }
	if err := json.Unmarshal(answer.Body, &created); err != nil || answer.Status != http.StatusCreated {
		t.Fatalf("create = %d, %v", answer.Status, err)
	}
	dashboards := func() int {
		return s.Send(t, root, http.MethodGet, "/w/payments/api/v1/dashboards", "").Status
	}
	eventually(t, "the new workspace is served", func() bool { return dashboards() == http.StatusOK })
	if got := s.Send(t, root, http.MethodPatch, "/api/v1/workspaces/"+created.ID, `{"state":"suspended"}`).Status; got != http.StatusOK {
		t.Fatalf("suspend = %d", got)
	}
	eventually(t, "the suspended workspace is no longer served", func() bool { return dashboards() != http.StatusOK })
	for _, action := range []string{"workspace.create", "workspace.suspend"} {
		var done int
		for _, e := range s.DB.AuditEvents(t, action) {
			if e.Outcome != "denied" && e.TargetID == created.ID {
				done++
			}
		}
		if done != 1 {
			t.Errorf("%d %s events of the workspace, want 1", done, action)
		}
	}
}

func superuserRoutes(id string) []string {
	return []string{
		"GET /workspaces", "POST /workspaces", "PATCH /workspaces/" + id, "DELETE /workspaces/" + id,
		"GET /workspaces/" + id + "/members", "PUT /workspaces/" + id + "/members/" + id, "DELETE /workspaces/" + id + "/members/" + id,
		"GET /install/users", "GET /install/audit/events", "GET /install/audit/events/" + id,
	}
}

func TestOnlyASuperuserAppointsAnAuditorWhoChangesNothing(t *testing.T) {
	useAuditKey(t)
	s := runLicensed(t)
	root, admin, pat := s.SignIn(t, "root", true), s.SignIn(t, "kim", false), s.SignIn(t, "pat", false)
	const base = "/w/default/api/v1"
	var me struct {
		ID            string
		Role          string
		GrantsAuditor bool `json:"grants_auditor"`
	}
	read := func(session, path string, into any) int {
		answer := s.Send(t, session, http.MethodGet, base+path, "")
		if err := json.Unmarshal(answer.Body, into); err != nil {
			t.Fatalf("%s = %d %s", path, answer.Status, answer.Body)
		}
		return answer.Status
	}
	if read(root, "/me", &me); !me.GrantsAuditor {
		t.Error("a Superuser is not offered the auditor role")
	}
	me.GrantsAuditor = false
	if read(pat, "/me", &me); me.GrantsAuditor {
		t.Error("an Admin is offered the auditor role")
	}
	user := base + "/users/" + me.ID
	if got := s.Send(t, admin, http.MethodPatch, user, `{"role":"auditor"}`); got.Status != http.StatusForbidden || !strings.Contains(string(got.Body), `"needed_role":"superuser"`) {
		t.Errorf("an Admin appoints an auditor = %d %s", got.Status, got.Body)
	}
	if got := s.Send(t, root, http.MethodPatch, user, `{"role":"auditor"}`); got.Status != http.StatusOK {
		t.Fatalf("a Superuser appoints an auditor = %d %s", got.Status, got.Body)
	}

	if status := read(pat, "/me", &me); status != http.StatusOK || me.Role != "auditor" {
		t.Errorf("me = %d %+v", status, me)
	}
	for _, route := range append(superuserRoutes(uuid.NewString()), "GET /license", "POST /license") {
		method, path, _ := strings.Cut(route, " ")
		if got := s.Send(t, pat, method, "/api/v1"+path, "").Status; got != http.StatusForbidden {
			t.Errorf("%s for an auditor = %d", route, got)
		}
	}
	for _, route := range []string{"GET /dashboards", "POST /dashboards", "PATCH /workspace/settings", "PATCH " + strings.TrimPrefix(user, base)} {
		method, path, _ := strings.Cut(route, " ")
		if got := s.Send(t, pat, method, base+path, "").Status; got != http.StatusForbidden {
			t.Errorf("%s for an auditor = %d", route, got)
		}
	}
	if got := s.Send(t, admin, http.MethodPatch, user, `{"role":"viewer"}`).Status; got != http.StatusForbidden {
		t.Errorf("an Admin removes an auditor's role = %d", got)
	}
}

func TestOnlyASuperuserReadsTheRecordWhenItCoversSeveralWorkspaces(t *testing.T) {
	useAuditKey(t)
	for _, c := range []struct {
		name     string
		features []licensing.Feature
		base     string
		member   int
	}{
		{"one workspace", []licensing.Feature{licensing.AuditRecord}, "/api/v1", http.StatusOK},
		{"two workspaces", []licensing.Feature{licensing.AuditRecord, licensing.Workspaces}, "/w/default/api/v1", http.StatusForbidden},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := runLicensed(t, c.features...)
			root, admin, auditor := s.SignIn(t, "root", true), s.SignIn(t, "kim", false), s.SignIn(t, "pat", false)
			if slices.Contains(c.features, licensing.Workspaces) {
				if got := s.Send(t, root, http.MethodPost, "/api/v1/workspaces", `{"slug":"payments","name":"Payments"}`); got.Status != http.StatusCreated {
					t.Fatalf("create = %d %s", got.Status, got.Body)
				}
			}
			var me struct{ ID string }
			if err := json.Unmarshal(s.Send(t, auditor, http.MethodGet, c.base+"/me", "").Body, &me); err != nil {
				t.Fatal(err)
			}
			if got := s.Send(t, root, http.MethodPatch, c.base+"/users/"+me.ID, `{"role":"auditor"}`); got.Status != http.StatusOK {
				t.Fatalf("appoint an auditor = %d %s", got.Status, got.Body)
			}
			for _, path := range []string{"/audit/checkpoints", "/audit/verification"} {
				for _, caller := range []struct {
					name, session string
					want          int
				}{{"nobody", "", http.StatusUnauthorized}, {"a Superuser", root, http.StatusOK}, {"an Admin", admin, c.member}, {"an auditor", auditor, c.member}} {
					got := s.Send(t, caller.session, http.MethodGet, c.base+path, "")
					if got.Status != caller.want || got.Status == http.StatusForbidden && !strings.Contains(string(got.Body), `"needed_role":"superuser"`) {
						t.Errorf("%s for %s = %d %s, want %d", path, caller.name, got.Status, got.Body, caller.want)
					}
				}
			}
			readOnly := s.SignInFromCLI(t, "kim", extension.Read)
			for _, path := range []string{"/audit/checkpoints", "/audit/verification"} {
				got := s.SendFromCLI(t, readOnly, http.MethodGet, c.base+path, "")
				if got.Status != c.member || strings.Contains(string(got.Body), "user_token_scope") {
					t.Errorf("%s for an Admin's read-only CLI sign-in = %d %s, want %d", path, got.Status, got.Body, c.member)
				}
			}
			if got := s.Send(t, auditor, http.MethodGet, c.base+"/audit/events", "").Status; got != http.StatusOK {
				t.Errorf("the workspace's own audit log for its auditor = %d", got)
			}
		})
	}
}

func useAuditKey(t *testing.T) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "audit.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(audit.KeyFileSetting, path)
}

func TestABadAuditKeyFileStopsTheServerAndSaysWhy(t *testing.T) {
	issuer := licensetest.NewIssuer(t)
	useFile(t, issuer.File(t, licensetest.Terms(time.Now().Add(-time.Hour), 24*time.Hour)))
	settings := map[string]string{"OBSERVEBASE_LICENSE_FILE": os.Getenv("OBSERVEBASE_LICENSE_FILE"), audit.KeyFileSetting: filepath.Join(t.TempDir(), "missing.pem")}
	d := extensiontest.NewDatabaseWith(t, licensing.Migrations())
	var logs bytes.Buffer
	_, err := set(issuer.Trust).Configure(t.Context(), extension.ConfigureEnv{
		Lookup: func(name string) (string, bool) { v, ok := settings[name]; return v, ok },
		DB:     d.DB, Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	})
	if err == nil || !strings.Contains(logs.String(), audit.KeyFileSetting) || !strings.Contains(logs.String(), "cannot be read") {
		t.Errorf("configure = %v, logged %s", err, logs.String())
	}
}

func runLicensed(t *testing.T, features ...licensing.Feature) extensiontest.Server {
	t.Helper()
	issuer := licensetest.NewIssuer(t)
	terms := licensetest.Terms(time.Now().Add(-time.Hour), 24*time.Hour)
	if len(features) > 0 {
		terms.Features = features
	}
	useFile(t, issuer.File(t, terms))
	return extensiontest.Run(t, set(issuer.Trust))
}

func useFile(t *testing.T, content []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "license.json")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERVEBASE_LICENSE_FILE", path)
}

func TestALicenseThatOnlyTheSettingsFileNamesIsLoaded(t *testing.T) {
	issuer := licensetest.NewIssuer(t)
	folder := t.TempDir()
	license, settings := filepath.Join(folder, "license.json"), filepath.Join(folder, "observebase.yaml")
	for path, content := range map[string][]byte{
		license:  issuer.File(t, licensetest.Terms(time.Now().Add(-time.Hour), 24*time.Hour)),
		settings: []byte("licenseFile: " + license + "\n"),
	} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("OBSERVEBASE_LICENSE_FILE", "")
	t.Setenv("OBSERVEBASE_CONFIG_FILE", settings)
	s := extensiontest.Run(t, set(issuer.Trust))
	answer := s.Send(t, s.SignIn(t, "root", true), http.MethodGet, "/api/v1/license", "")
	var got struct{ State string }
	if err := json.Unmarshal(answer.Body, &got); err != nil || got.State != "active" {
		t.Errorf("license = %d %s, %v", answer.Status, answer.Body, err)
	}
}

func TestAServerWithACorruptLicenseStartsAsTheOpenEditionAndSaysWhy(t *testing.T) {
	useFile(t, []byte("{}"))
	s := extensiontest.Run(t, Set())
	root := s.SignIn(t, "root", true)
	if got := s.Send(t, root, http.MethodGet, "/api/v1/workspaces", "").Status; got != http.StatusNotFound {
		t.Errorf("workspaces on an unlicensed server = %d", got)
	}
	if got := s.Send(t, root, http.MethodGet, "/api/v1/audit/checkpoints", "").Status; got != http.StatusNotFound {
		t.Errorf("checkpoints on an unlicensed server = %d", got)
	}
	if got := s.Send(t, root, http.MethodPatch, "/api/v1/users/"+uuid.NewString(), `{"role":"auditor"}`).Status; got != http.StatusBadRequest {
		t.Errorf("an auditor on an unlicensed server = %d", got)
	}
	if got := s.Send(t, root, http.MethodGet, "/api/v1/dashboards", "").Status; got != http.StatusOK {
		t.Errorf("dashboards on an unlicensed server = %d", got)
	}
	answer := s.Send(t, root, http.MethodGet, "/api/v1/license", "")
	var license struct {
		State   string
		Notices []struct{ Code string }
	}
	if err := json.Unmarshal(answer.Body, &license); err != nil || license.State != "unlicensed" || len(license.Notices) != 1 || license.Notices[0].Code != "malformed" {
		t.Errorf("license = %d %s, %v", answer.Status, answer.Body, err)
	}
	if got := s.Send(t, root, http.MethodPost, "/api/v1/license", `{"file":"{}"}`).Status; got != http.StatusUnprocessableEntity {
		t.Errorf("an invalid upload = %d", got)
	}
	if got := s.DB.AuditEvents(t, "license.load"); len(got) != 1 || got[0].Outcome != "failed" {
		t.Errorf("audited %+v", got)
	}
}

func TestAnInstallOverItsLimitTakesNoNewWorkspacesButEverythingElseWorks(t *testing.T) {
	issuer := licensetest.NewIssuer(t)
	terms := licensetest.Terms(time.Now().Add(-time.Hour), 24*time.Hour*365)
	terms.Accounts = 2
	useFile(t, issuer.File(t, terms))
	s := extensiontest.Run(t, set(issuer.Trust))
	root := s.SignIn(t, "root", true)
	s.SignIn(t, "ada", false)
	extra := s.SignIn(t, "extra", false)
	s.SignIn(t, "gone", false)
	s.DB.Exec(t, `UPDATE users SET deactivated_at = now() WHERE name = 'gone'`)
	s.DB.Exec(t, `UPDATE users SET last_login_at = now() - interval '100 days' WHERE name = 'extra'`)
	s.DB.Exec(t, `INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci', 'admin', '00000000-0000-0000-0000-000000000001')`)
	s.DB.Exec(t, `UPDATE ee_license_clock SET over_limit_since = now() - interval '15 days'`)

	read := func(path string, into any) {
		t.Helper()
		if answer := s.Send(t, root, http.MethodGet, path, ""); answer.Status != http.StatusOK || json.Unmarshal(answer.Body, into) != nil {
			t.Fatalf("GET %s = %d %s", path, answer.Status, answer.Body)
		}
	}
	var license struct {
		AccountsInUse int  `json:"accounts_in_use"`
		ReadOnly      bool `json:"read_only"`
	}
	read("/api/v1/license", &license)
	if license.AccountsInUse != 3 || !license.ReadOnly {
		t.Errorf("license = %+v, want 3 accounts without the deactivated one, the service account and the agents", license)
	}
	var usage struct {
		AccountsInUse int `json:"accounts_in_use"`
		Idle          int
		Workspaces    []struct{ Accounts int }
	}
	read("/api/v1/license/usage", &usage)
	if usage.AccountsInUse != 3 || usage.Idle != 1 || len(usage.Workspaces) != 1 || usage.Workspaces[0].Accounts != 3 {
		t.Errorf("usage = %+v", usage)
	}

	refused := s.Send(t, root, http.MethodPost, "/api/v1/workspaces", `{"slug":"search","name":"Search"}`)
	if refused.Status != http.StatusConflict || !strings.Contains(string(refused.Body), "license_read_only") {
		t.Errorf("a new workspace = %d %s", refused.Status, refused.Body)
	}
	if got := s.Send(t, extra, http.MethodGet, "/w/default/api/v1/me", "").Status; got != http.StatusOK {
		t.Errorf("a person over the limit is answered with %d", got)
	}
	var users struct{ Users []struct{ ID, Name string } }
	read("/w/default/api/v1/users?sort=last_sign_in", &users)
	idle := users.Users[0]
	if idle.Name != "extra" {
		t.Errorf("the first user by last sign-in is %s", idle.Name)
	}
	if got := s.Send(t, root, http.MethodPatch, "/w/default/api/v1/users/"+idle.ID, `{"role":"viewer"}`).Status; got != http.StatusOK {
		t.Errorf("a role change while read-only = %d", got)
	}
	if got := s.Send(t, root, http.MethodPost, "/api/v1/users/"+idle.ID+"/deactivate", "").Status; got >= http.StatusBadRequest {
		t.Errorf("a deactivation while read-only = %d", got)
	}
	if got := s.Send(t, root, http.MethodPost, "/api/v1/workspaces", `{"slug":"search","name":"Search"}`); got.Status >= http.StatusBadRequest {
		t.Errorf("a new workspace back at the limit = %d %s", got.Status, got.Body)
	}
}

func TestTheDiagnosticsReadTheLicenseInUse(t *testing.T) {
	issuer := licensetest.NewIssuer(t)
	useFile(t, issuer.File(t, licensetest.Terms(time.Now().Add(-time.Hour), 24*time.Hour)))
	licensed := set(issuer.Trust)
	s := extensiontest.Run(t, licensed)
	lines, err := licensed.License(t.Context(), extension.ConfigureEnv{Lookup: os.LookupEnv, DB: s.DB.DB, Logger: slog.New(slog.DiscardHandler)})
	if err != nil || len(lines) < 4 || lines[0] != "state: active" {
		t.Errorf("license = %q, %v", lines, err)
	}
}

func TestALicenseThatCannotBeReadIsAnErrorAndNotTheOpenEdition(t *testing.T) {
	t.Parallel()
	enterprise := Set()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	env := extension.ConfigureEnv{Lookup: func(string) (string, bool) { return "", false }, DB: extensiontest.NewDatabaseWith(t, enterprise.Migrations...).DB, Logger: slog.New(slog.DiscardHandler)}
	if edition, err := enterprise.Configure(canceled, env); err == nil {
		t.Errorf("the server starts with %+v", edition)
	}
	if lines, err := enterprise.License(canceled, env); err == nil {
		t.Errorf("the diagnostics say %q", lines)
	}
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("not in time: %s", what)
		}
		<-time.After(20 * time.Millisecond)
	}
}

func TestStoredApprovalRulesStayInForceWithoutALicense(t *testing.T) {
	s := extensiontest.Run(t, set(licensetest.NewIssuer(t).Trust))
	admin := s.SignIn(t, "ada", false)
	const workspace = `'00000000-0000-0000-0000-000000000001'`
	id := uuid.NewString()
	s.DB.Exec(t, `INSERT INTO eeapprovals_rules (workspace_id, revision, rules, updated_by_name) VALUES (`+workspace+`, 1,
		'[{"source":null,"only_destructive":false,"approvers":2,"user_group_ids":[],"not_requester":false}]', 'Kim')`)
	s.DB.Exec(t, `INSERT INTO action_requests (id, workspace_id, source_id, source_uid, source_name, source_url, source_audience, tool, tool_hash, arguments, digest, reason, requested_by_kind, requested_by_id, requested_by_name, expires_at)
		VALUES ('`+id+`', `+workspace+`, gen_random_uuid(), 'ops', 'Ops', 'https://ops.example/mcp', 'everyone', 'restart', repeat('0', 64), '{}', repeat('0', 64), 'Stuck', 'user', (SELECT id FROM users WHERE name = 'ada'), 'Ada', now() + interval '1 hour')`)

	shown := s.Send(t, admin, http.MethodGet, "/api/v1/action-requests/"+id, "")
	if !strings.Contains(string(shown.Body), `"approval_rules":[{"approvers":2,"approved":0,`) {
		t.Errorf("a stored rule without a license = %d %s", shown.Status, shown.Body)
	}
	if got := s.Send(t, admin, http.MethodPut, "/api/v1/action-approval-rules", `{"revision":1,"rules":[]}`); got.Status != http.StatusConflict || !strings.Contains(string(got.Body), "not_licensed") {
		t.Errorf("removing the rules without a license = %d %s", got.Status, got.Body)
	}
}
