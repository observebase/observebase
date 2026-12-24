package app

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/pkg/extension"
)

const marker = "hunter2marker"

var archivedFiles = []string{"contents.txt", "version.txt", "settings.txt", "license.txt", "migrations.txt", "health.txt", "logs.txt"}

func unpack(t *testing.T, archive []byte) map[string]string {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	var names []string
	for _, f := range r.File {
		opened, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(opened)
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name], names = string(content), append(names, f.Name)
	}
	if !slices.Equal(names, archivedFiles) {
		t.Fatalf("the archive holds %v, want %v", names, archivedFiles)
	}
	return files
}

func diagnose(t *testing.T, set extension.Set, environ []string) (files map[string]string, report string) {
	t.Helper()
	var out, said bytes.Buffer
	if code := Diagnostics(t.Context(), set, []string{"-"}, environ, &out, &said); code != 0 {
		t.Fatalf("diagnostics = %d, %s", code, said.String())
	}
	return unpack(t, out.Bytes()), said.String()
}

func everySetting(value string) []string {
	environ := []string{"OBSERVEBASE_SOMETHING_NEW=" + value, "OBSERVEBASE_EE_SOMETHING=" + value, "ACME_TOKEN=" + value}
	for _, s := range config.MaskedSettings(nil, lookupIn(nil)) {
		environ = append(environ, s.Name+"="+value)
	}
	return environ
}

func editionThatFailsWith(text string) extension.Set {
	return extension.Set{Name: "ee", License: func(context.Context, extension.ConfigureEnv) ([]string, error) {
		return nil, errors.New(text)
	}}
}

func TestAnArchiveHoldsNoValueOfAnySettingThatCouldBeSecret(t *testing.T) {
	t.Parallel()
	secretFile := filepath.Join(t.TempDir(), marker+".yaml")
	if err := os.WriteFile(secretFile, []byte("datasources:\n  - uid: "+marker+"\n    password: "+marker+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"a bare word":        marker,
		"a database URL":     "postgres://" + marker + ":" + marker + "@127.0.0.1:1/" + marker + "?connect_timeout=2",
		"an address":         marker + ".internal:8080",
		"a list":             "24h," + marker,
		"a file with values": secretFile,
	} {
		files, report := diagnose(t, editionThatFailsWith(marker), everySetting(value))
		for file, content := range files {
			if strings.Contains(content, marker) {
				t.Errorf("%s: %s holds the value: %s", name, file, content)
			}
		}
		if strings.Contains(report, marker) {
			t.Errorf("%s: the report holds the value: %s", name, report)
		}
		for _, want := range []string{"OBSERVEBASE_SECRET_KEY: set, value hidden", "OBSERVEBASE_SOMETHING_NEW: set, value hidden", "The server refuses these settings."} {
			if !strings.Contains(files["settings.txt"], want) {
				t.Errorf("%s: settings.txt misses %q: %s", name, want, files["settings.txt"])
			}
		}
	}
}

func writeSettings(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name+".yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAnArchiveHoldsNoValueOfTheSettingsFile(t *testing.T) {
	t.Parallel()
	accepted := `publicUrl: https://hunter2marker.example.com
http:
  addr: 127.0.0.1:1
database:
  url: postgres://` + marker + ":" + marker + `@127.0.0.1:1/hunter2marker?connect_timeout=2
log:
  level: debug
trustedProxies: [10.1.2.3/32]
llm:
  provider: openai
  model: hunter2marker
  apiKey: hunter2marker
outbound:
  proxy: http://` + marker + ":" + marker + `@proxy.example.com:3128
licenseFile: /etc/hunter2marker.json
provision:
  dir: /etc/hunter2marker
  mcpSources:
    - uid: hunter2marker
      url: https://hunter2marker.example.com/mcp
`
	inUse := []string{"OBSERVEBASE_CONFIG_FILE: set, value hidden\n", "OBSERVEBASE_LOG_LEVEL: debug\n", "OBSERVEBASE_HTTP_ADDR: 127.0.0.1:1\n", "OBSERVEBASE_LLM_API_KEY: set, value hidden\n", "OBSERVEBASE_LICENSE_FILE: set, value hidden\n", "OBSERVEBASE_TRUSTED_PROXIES: set, value hidden\n"}
	unusable := []string{"The server refuses these settings.", "The settings file cannot be used, so this list has only the variables.\n", "OBSERVEBASE_CONFIG_FILE: set, value hidden\n", "OBSERVEBASE_LOG_LEVEL: warn\n", "OBSERVEBASE_LLM_API_KEY: not set\n"}
	for _, tc := range []struct {
		name, content string
		environ       []string
		want          []string
	}{
		{"accepted", accepted, nil, inUse},
		{"refused values", accepted + "secretKey: hunter2marker\nsessionTtl: hunter2marker\n", nil, append([]string{"Settings named in the refusal: OBSERVEBASE_SESSION_TTL, OBSERVEBASE_SECRET_KEY.", "OBSERVEBASE_SESSION_TTL: set, value hidden\n"}, inUse...)},
		{"refused list", "provision:\n  datasources:\n    - uid: hunter2marker\n      type: hunter2marker\n", nil, []string{"The server refuses these settings."}},
		{"unknown key", "hunter2marker: hunter2marker\n", []string{"OBSERVEBASE_LOG_LEVEL=warn"}, unusable},
		{"wrong type", "secretKey: [hunter2marker]\n", []string{"OBSERVEBASE_LOG_LEVEL=warn"}, unusable},
		{"broken text", "secretKey: \"hunter2marker\n", []string{"OBSERVEBASE_LOG_LEVEL=warn"}, unusable},
	} {
		environ := append([]string{"OBSERVEBASE_CONFIG_FILE=" + writeSettings(t, marker, tc.content)}, tc.environ...)
		files, report := diagnose(t, editionThatFailsWith(marker), environ)
		for file, content := range files {
			if strings.Contains(content, marker) {
				t.Errorf("%s: %s holds a value: %s", tc.name, file, content)
			}
		}
		if strings.Contains(report, marker) {
			t.Errorf("%s: the report holds a value: %s", tc.name, report)
		}
		for _, want := range tc.want {
			if !strings.Contains(files["settings.txt"], want) {
				t.Errorf("%s: settings.txt misses %q: %s", tc.name, want, files["settings.txt"])
			}
		}
	}
}

func TestAnArchiveAsksTheDatabaseAndTheServerThatTheSettingsFileNames(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":"ok","phase":"ready"}`)
	}))
	defer srv.Close()
	path := writeSettings(t, "observebase", "http:\n  addr: "+srv.Listener.Addr().String()+"\ndatabase:\n  url: postgres://127.0.0.1:1/none?connect_timeout=2\n")
	files, _ := diagnose(t, extension.Set{}, []string{"OBSERVEBASE_CONFIG_FILE=" + path})
	if !strings.Contains(files["health.txt"], "status: ok") || !strings.Contains(files["migrations.txt"], "The database could not be opened") {
		t.Errorf("health.txt = %q, migrations.txt = %q", files["health.txt"], files["migrations.txt"])
	}
	if code := Healthcheck(lookupIn([]string{"OBSERVEBASE_CONFIG_FILE=" + path})); code != 0 {
		t.Errorf("the health check with the same file = %d", code)
	}
	if _, err := makeSignInLink(t.Context(), nil, lookupIn([]string{"OBSERVEBASE_CONFIG_FILE=" + path})); err == nil {
		t.Error("a sign-in link was made without a database")
	} else if record, _ := exitRecord(t, err); record["error_code"] != "database_unavailable" || record["db_port"] == nil {
		t.Errorf("the sign-in link command did not ask the file's database: %v", record)
	}
}

func TestAnArchiveIsMadeWithoutADatabaseOrARunningServer(t *testing.T) {
	t.Parallel()
	files, report := diagnose(t, extension.Set{}, []string{"OBSERVEBASE_HTTP_ADDR=127.0.0.1:1"})
	for file, want := range map[string]string{
		"version.txt":    "edition: open source\n",
		"settings.txt":   "OBSERVEBASE_DATABASE_URL: not set\n",
		"license.txt":    "open-source edition, which has no license",
		"migrations.txt": "OBSERVEBASE_DATABASE_URL is not set",
		"health.txt":     "connection refused",
		"logs.txt":       "keeps no copy",
	} {
		if !strings.Contains(files[file], want) {
			t.Errorf("%s = %q, want %q in it", file, files[file], want)
		}
	}
	for _, name := range archivedFiles {
		if !strings.Contains(report, name) || name != "contents.txt" && !strings.Contains(files["contents.txt"], name) {
			t.Errorf("%s is missing from the list", name)
		}
	}
	if files, _ := diagnose(t, editionThatFailsWith("x"), nil); !strings.Contains(files["license.txt"], "database was not read") {
		t.Errorf("license.txt = %q", files["license.txt"])
	}
}

func TestAnArchiveHoldsOnlyPlainWordsOfTheReadinessAnswer(t *testing.T) {
	t.Parallel()
	for answer, want := range map[string]string{
		`{"status":"unavailable","phase":"ready","checks":{"database":"error","Bad Name":"x y"},"details":{"row_security":"enforced"}}`: "/healthz: 503\n/readyz: 503\nstatus: unavailable\nphase: ready\ncheck left out: left out\ncheck database: error\nrow_security: enforced\n",
		"<p>" + marker + "</p>": "/healthz: 503\n/readyz: 503\nThe answer is not the one an Observebase server gives, so it was left out.\n",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, answer)
		}))
		files, _ := diagnose(t, extension.Set{}, []string{"OBSERVEBASE_HTTP_ADDR=" + srv.Listener.Addr().String()})
		srv.Close()
		if files["health.txt"] != want {
			t.Errorf("health.txt = %q, want %q", files["health.txt"], want)
		}
	}
}

func TestAnArchiveIsAPrivateFileThatReplacesNothing(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "support.zip")
	var out, said bytes.Buffer
	if code := Diagnostics(t.Context(), extension.Set{}, []string{path}, nil, &out, &said); code != 0 || !strings.Contains(out.String(), "Nothing was sent anywhere") {
		t.Fatalf("diagnostics = %d, %q, %q", code, out.String(), said.String())
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the archive is %v, %v", info, err)
	}
	content, err := os.ReadFile(path) //nolint:gosec // the test made this path
	if err != nil {
		t.Fatal(err)
	}
	unpack(t, content)
	if code := Diagnostics(t.Context(), extension.Set{}, []string{path}, nil, &out, &said); code != 1 || !strings.Contains(said.String(), "already exists") {
		t.Errorf("a second archive at the same path = %d, %q", code, said.String())
	}
	if code := Diagnostics(t.Context(), extension.Set{}, []string{filepath.Join(path, "x.zip")}, nil, &out, &said); code != 1 {
		t.Errorf("an archive at an impossible path = %d", code)
	}
	for _, args := range [][]string{{"--help"}, {"a.zip", "b.zip"}} {
		said.Reset()
		if code := Diagnostics(t.Context(), extension.Set{}, args, nil, &out, &said); code != 2 || !strings.Contains(said.String(), diagnosticsUsage) {
			t.Errorf("diagnostics %v = %d, %q", args, code, said.String())
		}
	}
}

func TestAnArchiveReadsTheMigrationsAndTheLicenseWithoutChangingTheDatabase(t *testing.T) {
	t.Parallel()
	d := dbtest.NewUnmigrated(t)
	set := extension.Set{Name: "ee", Migrations: testEditionMigrations(), License: func(_ context.Context, env extension.ConfigureEnv) ([]string, error) {
		if _, ok := env.Lookup("OBSERVEBASE_DATABASE_URL"); ok || env.DB == nil {
			t.Error("the edition reads more than its own settings")
		}
		return []string{"state: active"}, nil
	}}
	files, _ := diagnose(t, set, []string{"OBSERVEBASE_DATABASE_URL=" + d.URL()})
	if files["license.txt"] != "state: active\n" {
		t.Errorf("license.txt = %q", files["license.txt"])
	}
	if got := files["migrations.txt"]; !strings.Contains(got, "observebase_migrations: at version 0, ") || !strings.Contains(got, "te_migrations: at version 0, this build has 1, 1 waiting") {
		t.Errorf("migrations.txt = %q", got)
	}
	if n := countRows(t, d, "pg_tables", "schemaname = 'public'"); n != 0 {
		t.Errorf("the command created %d tables", n)
	}
}
