package licensing_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/ee/licensing"
	"github.com/observebase/observebase/ee/licensing/licensetest"
	"github.com/observebase/observebase/ee/workspaces"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
)

const defaultWorkspace = "00000000-0000-0000-0000-000000000001"

func (i install) account(name string, active, member bool, lastLogin time.Duration) {
	i.Helper()
	i.d.Exec(i, `INSERT INTO users (oidc_issuer, oidc_subject, email, name, last_login_at, deactivated_at)
		VALUES ('test', $1, $1 || '@example.com', $1, now() - $2::interval, CASE WHEN $3 THEN NULL ELSE now() END)`, name, lastLogin, active)
	if member {
		i.d.Exec(i, `INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $1, id, 'viewer' FROM users WHERE name = $2`, defaultWorkspace, name)
	}
}

func TestTheUsageReportCountsAccountsNobodyUsesAndWhereEachOneIs(t *testing.T) {
	t.Parallel()
	i := newInstall(t)
	const day = 24 * time.Hour
	i.account("ada", true, true, day)
	i.account("idle", true, true, 91*day)
	i.account("nowhere", true, false, day)
	i.account("gone", false, true, 91*day)
	i.people.active = 3
	logger, _ := extensiontest.NewLogger()
	handler := extensiontest.Serve(extensiontest.Superuser(uuid.NewString(), "root"), licensing.NewHandler(i.boot("", issued), extensiontest.Workspaces(t, i.d, logger), licensing.Enabled{}))
	ask := func(ctx context.Context) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/license/usage", nil))
		return w
	}
	type workspace struct {
		Slug     string
		Accounts int
	}
	var got struct {
		InUse            int `json:"accounts_in_use"`
		Idle             int
		WithoutWorkspace int `json:"without_workspace"`
		Workspaces       []workspace
	}
	w := ask(t.Context())
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("usage = %d %s", w.Code, w.Body)
	}
	if got.InUse != 3 || got.Idle != 1 || got.WithoutWorkspace != 1 || len(got.Workspaces) != 1 || got.Workspaces[0] != (workspace{"default", 2}) {
		t.Errorf("usage = %+v", got)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if w := ask(canceled); w.Code == http.StatusOK {
		t.Errorf("a report that could not be read is answered with %d %s", w.Code, w.Body)
	}
}

func TestDatasourceAccessNeedsALicenseThatCoversItAndRuns(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	covers := []licensing.Feature{licensing.DatasourceAccess}
	for name, tc := range map[string]struct {
		features []licensing.Feature
		after    time.Duration
		want     string
	}{
		"no license":              {nil, 0, "not_licensed"},
		"another feature":         {[]licensing.Feature{licensing.Workspaces}, 0, "not_licensed"},
		"a license that runs":     {covers, 0, ""},
		"within the grace period": {covers, year + 13*day, ""},
		"after the grace period":  {covers, year + 15*day, "license_read_only"},
	} {
		i, file := newInstall(t), ""
		if tc.features != nil {
			terms := licensetest.Terms(issued, year)
			terms.Features = tc.features
			file = i.write(i.issuer.File(t, terms))
		}
		err := i.boot(file, issued.Add(tc.after)).AdmitDatasourceAccess(t.Context())
		var refused *workspaces.NotAdmittedError
		if tc.want == "" && err != nil || tc.want != "" && (!errors.As(err, &refused) || refused.Code != tc.want) {
			t.Errorf("%s = %v, want %q", name, err, tc.want)
		}
	}
}

func TestANewWorkspaceNeedsALicenseThatCoversSeveral(t *testing.T) {
	t.Parallel()
	i := newInstall(t)
	admit := func(ctx context.Context, s *licensing.Service) error {
		return i.d.InOwnerSQL(t.Context(), func(tx pgx.Tx) error { return s.AdmitWorkspace(ctx, tx) })
	}
	var refused *workspaces.NotAdmittedError
	if err := admit(t.Context(), i.boot("", issued)); !errors.As(err, &refused) || refused.Code != "not_licensed" {
		t.Errorf("without a license = %v", err)
	}
	licensed := i.boot(i.write(i.issuer.File(t, licensetest.Terms(issued, year))), issued)
	if err := admit(t.Context(), licensed); err != nil {
		t.Errorf("with a license = %v", err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := admit(canceled, licensed); err == nil || errors.As(err, &refused) {
		t.Errorf("when the license cannot be read = %v", err)
	}
}
