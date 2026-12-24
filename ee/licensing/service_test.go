package licensing_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/ee/licensing"
	"github.com/observebase/observebase/ee/licensing/licensetest"
	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
)

func TestMain(m *testing.M) { os.Exit(extensiontest.Main(m)) }

type people struct{ active int }

func (p *people) ActiveAccounts(context.Context) (int, error) { return p.active, nil }

type install struct {
	*testing.T
	d      *extensiontest.Database
	issuer licensetest.Issuer
	people *people
}

func newInstall(t *testing.T) install {
	t.Helper()
	return install{t, extensiontest.NewDatabaseWith(t, licensing.Migrations()), licensetest.NewIssuer(t), &people{active: 1}}
}

func (i install) write(content []byte) string {
	i.Helper()
	path := filepath.Join(i.TempDir(), "license.json")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		i.Fatal(err)
	}
	return path
}

func (i install) boot(path string, at time.Time) *licensing.Service {
	i.Helper()
	return i.bootLogging(path, at, slog.New(slog.DiscardHandler))
}

func (i install) bootLogging(path string, at time.Time, logger *slog.Logger) *licensing.Service {
	i.Helper()
	s := licensing.New(i.d.DB, i.issuer.Trust, logger)
	s.At(at)
	s.ReadFile(func(string) (string, bool) { return path, path != "" })
	decided, err := s.Status(i.Context())
	if err != nil {
		i.Fatal(err)
	}
	if err := s.Start(i.Context(), i.people); err != nil {
		i.Fatal(err)
	}
	if after := i.status(s); after.State != decided.State || after.Edition() != decided.Edition() {
		i.Errorf("configured as %+v and started as %+v", decided, after)
	}
	return s
}

func (i install) status(s *licensing.Service) licensing.Status {
	i.Helper()
	status, err := s.Status(i.Context())
	if err != nil {
		i.Fatal(err)
	}
	return status
}

func (i install) expect(s *licensing.Service, state licensing.State, id string, codes ...string) {
	i.Helper()
	status := i.status(s)
	var got []string
	for _, n := range status.Notices {
		got = append(got, n.Code)
	}
	var current string
	if status.Current != nil {
		current = status.Current.ID
	}
	if status.State != state || current != id || !slices.Equal(got, codes) {
		i.Errorf("%s %q %v, want %s %q %v", status.State, current, got, state, id, codes)
	}
}

func (i install) load(s *licensing.Service, terms licensing.License, want string) {
	i.Helper()
	if _, err := s.Load(i.Context(), i.issuer.File(i, terms)); reasonOf(i.T, err) != want {
		i.Errorf("load = %v, want %q", err, want)
	}
}

func TestAnInvalidFileFallsBackToTheLastValidStoredLicense(t *testing.T) {
	t.Parallel()
	i := newInstall(t)
	i.expect(i.boot("", issued), licensing.Unlicensed, "")
	terms := licensetest.Terms(issued, year)
	file := i.issuer.File(t, terms)
	corrupt := []byte(strings.Replace(string(file), `"payload":"`, `"payload":"A`, 1))
	i.expect(i.boot(i.write(corrupt), issued), licensing.Unlicensed, "", "malformed")
	i.expect(i.boot(i.write(file), issued), licensing.Active, terms.ID)

	logger, logs := extensiontest.NewLogger()
	at := issued.Add(24 * time.Hour)
	i.expect(i.bootLogging(i.write(corrupt), at, logger), licensing.Active, terms.ID, "malformed")
	if record := logs.Find(t, "license problem"); record["reason"] != "malformed" || record["fix"] == "" || !strings.Contains(record["detail"].(string), "OBSERVEBASE_LICENSE_FILE") {
		t.Errorf("logged %v", record)
	}
	i.expect(i.boot(filepath.Join(t.TempDir(), "missing"), at), licensing.Active, terms.ID, "file_unreadable")
	i.expect(i.boot(t.TempDir(), at), licensing.Active, terms.ID, "file_unreadable")
	i.expect(i.boot("", at), licensing.Active, terms.ID)
}

func TestReadingTheLicenseAtConfigureChangesNothing(t *testing.T) {
	t.Parallel()
	i := newInstall(t)
	s := licensing.New(i.d.DB, i.issuer.Trust, slog.New(slog.DiscardHandler))
	path := i.write(i.issuer.File(t, licensetest.Terms(time.Now(), year)))
	s.ReadFile(func(string) (string, bool) { return path, true })
	if status := i.status(s); status.State != licensing.Active || status.Current.Source != licensing.FromFile {
		t.Errorf("read %+v", status)
	}
	var stored int
	if err := i.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) + count(latest) FROM ee_licenses FULL JOIN ee_license_clock ON true`).Scan(&stored); err != nil || stored != 1 {
		t.Errorf("%d rows were written, %v", stored-1, err)
	}
}

func TestEveryServerSeesAnUploadedLicenseAtOnceAndAnInvalidOneChangesNothing(t *testing.T) {
	t.Parallel()
	i := newInstall(t)
	old, current := licensetest.Terms(issued, year), licensetest.Terms(issued.Add(time.Hour), year)
	at := issued.Add(2 * time.Hour)
	a, b := i.boot(i.write(i.issuer.File(t, old)), at), i.boot("", at)
	i.load(a, current, "")
	i.load(a, current, "")
	i.expect(a, licensing.Active, current.ID)
	i.expect(b, licensing.Active, current.ID)

	over := licensetest.Terms(issued.Add(-2*year), year)
	i.load(b, over, "ended")
	i.load(b, licensetest.Terms(issued.Add(-time.Hour), year), "older")
	if _, err := b.Load(t.Context(), []byte("{}")); reasonOf(t, err) != "malformed" {
		t.Errorf("load = %v", err)
	}
	withdrawn := licensetest.Terms(issued.Add(90*time.Minute), year)
	i.issuer.Trust.Refused[withdrawn.ID] = true
	i.load(b, withdrawn, "refused")

	renewal := licensetest.Terms(issued.Add(90*time.Minute), 2*year)
	renewal.StartsAt = current.EndsAt
	i.load(b, renewal, "")
	i.expect(a, licensing.Active, current.ID)
	if next := i.status(a).Next; next == nil || next.ID != renewal.ID {
		t.Errorf("next = %+v", next)
	}
	i.expect(i.boot(i.write(i.issuer.File(t, old)), at), licensing.Active, current.ID)
}

func TestAnEndedOrWithdrawnLicenseStaysInUseWithANoticeAndANewInstallDoesNotTakeAWithdrawnOne(t *testing.T) {
	t.Parallel()
	i := newInstall(t)
	terms := licensetest.Terms(issued, year)
	path := i.write(i.issuer.File(t, terms))
	i.expect(i.boot(path, issued), licensing.Active, terms.ID)
	i.expect(i.boot(path, terms.EndsAt), licensing.Ended, terms.ID, "ended")

	i.issuer.Trust.Refused[terms.ID] = true
	at := issued.Add(24 * time.Hour)
	s := i.boot(path, at)
	i.expect(s, licensing.Refused, terms.ID, "refused")
	if since := i.status(s).Current.RefusedSince; since == nil || !since.Equal(at) {
		t.Errorf("refused since %v, want %s", since, at)
	}
	if !i.status(s).Edition().MultiWorkspace {
		t.Error("a withdrawn license stops serving several workspaces")
	}
	fresh := install{t, extensiontest.NewDatabaseWith(t, licensing.Migrations()), i.issuer, i.people}
	i.expect(fresh.boot(path, at), licensing.Unlicensed, "", "refused")

	delete(i.issuer.Trust.Refused, terms.ID)
	s = i.boot(path, at)
	i.expect(s, licensing.Active, terms.ID)
	if since := i.status(s).Current.RefusedSince; since != nil {
		t.Errorf("a license that is accepted again is still refused since %s", since)
	}
}

func TestAClockSetBackDoesNotBringAnEndedLicenseBack(t *testing.T) {
	t.Parallel()
	i := newInstall(t)
	terms := licensetest.Terms(issued, 10*24*time.Hour)
	path := i.write(i.issuer.File(t, terms))
	s := i.boot(path, issued)
	for at := issued; at.Before(issued.Add(12 * 24 * time.Hour)); at = at.Add(6 * time.Hour) {
		s.At(at)
		if err := s.RecordClock(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	s.At(issued)
	i.expect(s, licensing.Ended, terms.ID, "ended", "clock_behind")
	i.expect(i.boot(path, issued), licensing.Ended, terms.ID, "ended", "clock_behind")
}

func TestTheAccountLimitIsHeldFromWhenItWasPassedAcrossServersAndRestarts(t *testing.T) {
	t.Parallel()
	i := newInstall(t)
	terms := licensetest.Terms(issued, year)
	path := i.write(i.issuer.File(t, terms))
	s := i.boot(path, issued)
	i.people.active = terms.Accounts + 1
	passed := issued.Add(24 * time.Hour)
	for at := passed; !at.After(passed.Add(13 * 24 * time.Hour)); at = at.Add(12 * time.Hour) {
		s.At(at)
		if err := s.RecordClock(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	after := passed.Add(14 * 24 * time.Hour)
	other := i.boot("", after)
	i.expect(other, licensing.Active, terms.ID, "over_limit")
	if got := i.status(other); !got.ReadOnly || !got.Accounts.OverSince.Equal(passed) || got.Accounts.InUse != terms.Accounts+1 {
		t.Errorf("14 days over = %+v", got)
	}

	larger := licensetest.Terms(issued.Add(time.Hour), year)
	larger.Accounts = terms.Accounts + 5
	i.load(other, larger, "")
	i.expect(s, licensing.Active, larger.ID)
	i.people.active = larger.Accounts + 1
	if got := i.status(other); got.ReadOnly || !got.Accounts.OverSince.Equal(after) {
		t.Errorf("passing the larger limit does not start a new grace: %+v", got)
	}
	i.people.active = 1
	i.expect(other, licensing.Active, larger.ID)
}

func TestAStoredLicenseIsVerifiedOnEveryLoad(t *testing.T) {
	t.Parallel()
	i := newInstall(t)
	i.boot(i.write(i.issuer.File(t, licensetest.Terms(issued, year))), issued)
	i.d.Exec(t, `UPDATE ee_licenses SET file = convert_to(replace(convert_from(file, 'UTF8'), '"signature":"', '"signature":"AAAA'), 'UTF8')`)
	i.expect(i.boot("", issued), licensing.Unlicensed, "", "bad_signature")
	stranger := licensing.New(i.d.DB, licensing.Trust{}, slog.New(slog.DiscardHandler))
	stranger.At(issued)
	i.expect(stranger, licensing.Unlicensed, "", "no_keys")
}

func TestTheLicenseTablesAreSharedByEveryWorkspace(t *testing.T) {
	t.Parallel()
	shared := extensiontest.Tables{Shared: map[string]string{
		"ee_licenses":      "A license covers the whole install.",
		"ee_license_clock": "The latest time the install has seen.",
	}}
	if problems := extensiontest.IsolationProblems(t, extensiontest.NewDatabaseWith(t, licensing.Migrations()), shared); len(problems) > 0 {
		t.Error(problems)
	}
}

type answer struct {
	State   string                       `json:"state"`
	License *struct{ ID, Source string } `json:"license"`
	Notices []licensing.Problem          `json:"notices"`
	Code    string                       `json:"code"`
	Reason  string                       `json:"reason"`
	Error   string                       `json:"error"`
}

func TestOnlyASuperuserLoadsALicenseAndTheAnswerSaysWhenARestartIsNeeded(t *testing.T) {
	t.Parallel()
	i := newInstall(t)
	logger, _ := extensiontest.NewLogger()
	handler := licensing.NewHandler(i.boot("", issued), extensiontest.Workspaces(t, i.d, logger), licensing.Enabled{})
	send := func(caller extension.Principal, method, body string) (int, answer) {
		w := httptest.NewRecorder()
		extensiontest.Serve(caller, handler).ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, "/api/v1/license", strings.NewReader(body)))
		var out answer
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v", w.Body, err)
		}
		return w.Code, out
	}
	root := extensiontest.Superuser(uuid.NewString(), "root")
	admin := extension.Principal{ID: uuid.NewString(), Role: extension.RoleAdmin, ManagesInstall: true}
	terms := licensetest.Terms(issued, year)
	body, err := json.Marshal(map[string]string{"file": string(i.issuer.File(t, terms))})
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := send(admin, http.MethodPost, string(body)); status != http.StatusForbidden {
		t.Errorf("an Admin loads a license = %d", status)
	}
	if status, got := send(admin, http.MethodGet, ""); status != http.StatusOK || got.State != "unlicensed" || got.License != nil || len(got.Notices) != 0 {
		t.Errorf("an Admin reads %d %+v", status, got)
	}
	if status, got := send(root, http.MethodPost, `{"file":"x"}`); status != http.StatusUnprocessableEntity || got.Code != "invalid_license" || got.Reason != "malformed" || got.Error == "" {
		t.Errorf("an invalid file = %d %+v", status, got)
	}
	if status, _ := send(root, http.MethodPost, `{"file":1}`); status != http.StatusBadRequest {
		t.Errorf("a malformed request = %d", status)
	}
	status, got := send(root, http.MethodPost, string(body))
	if status != http.StatusOK || got.State != "active" || got.License == nil || got.License.ID != terms.ID || got.License.Source != "upload" {
		t.Errorf("a good file = %d %+v", status, got)
	}
	if len(got.Notices) != 1 || got.Notices[0].Code != "restart_needed" {
		t.Errorf("notices = %+v", got.Notices)
	}
}
