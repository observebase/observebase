package app

import (
	"archive/zip"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/pkg/extension"
)

const (
	diagnosticsUsage   = "usage: observebase-server diagnostics [file.zip | -]"
	diagnosticsTimeout = 30 * time.Second
	toStandardOutput   = "-"
	databaseURLSetting = "OBSERVEBASE_DATABASE_URL"
	directURLSetting   = "OBSERVEBASE_DATABASE_DIRECT_URL"
)

type diagnosticsFile struct {
	name  string
	about string
	lines []string
}

type diagnosis struct {
	set         extension.Set
	environ     []string
	lookup      func(string) (string, bool)
	refusal     error
	fileRefused bool
	now         time.Time
}

func newDiagnosis(set extension.Set, environ []string, now time.Time) diagnosis {
	d := diagnosis{set: set, environ: environ, lookup: lookupIn(environ), now: now}
	cfg, err := config.Load(d.lookup)
	d.refusal, d.fileRefused = err, cfg.Lookup == nil
	if cfg.Lookup != nil {
		d.lookup = cfg.Lookup
	}
	return d
}

func Diagnostics(ctx context.Context, set extension.Set, args, environ []string, stdout, stderr io.Writer) int {
	now := time.Now().UTC()
	target := "observebase-diagnostics-" + now.Format("20060102T150405Z") + ".zip"
	switch {
	case len(args) > 1 || len(args) == 1 && args[0] != toStandardOutput && strings.HasPrefix(args[0], "-"):
		_, _ = fmt.Fprintln(stderr, diagnosticsUsage)
		return 2
	case len(args) == 1:
		target = args[0]
	}
	ctx, cancel := context.WithTimeout(ctx, diagnosticsTimeout)
	defer cancel()
	files := newDiagnosis(set, environ, now).files(ctx)

	report, written := stdout, "Wrote "+target
	var err error
	if target == toStandardOutput {
		report, written = stderr, "Wrote the archive to standard output"
		err = writeArchive(stdout, files, now)
	} else {
		err = createArchive(target, files, now)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "The diagnostics archive was not written: %v\nName a file in a folder this user can write to, or use - to write to standard output.\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(report, "%s. Nothing was sent anywhere.\n\nIt holds these text files. Read them before you share the archive:\n\n", written)
	for _, line := range contentsOf(files) {
		_, _ = fmt.Fprintln(report, line)
	}
	return 0
}

func lookupIn(environ []string) func(string) (string, bool) {
	values := make(map[string]string, len(environ))
	for _, entry := range environ {
		name, value, _ := strings.Cut(entry, "=")
		values[name] = value
	}
	return func(name string) (string, bool) {
		value, ok := values[name]
		return value, ok
	}
}

func (d diagnosis) files(ctx context.Context) []diagnosticsFile {
	migrations, license := d.database(ctx)
	files := []diagnosticsFile{
		{"version.txt", "the version, the edition and the platform", d.version()},
		{"settings.txt", "which settings are set, with a value only where it can hold nothing private", d.settings()},
		{"license.txt", "the license state, without the customer's name", license},
		{"migrations.txt", "which database migrations ran and how many wait", migrations},
		{"health.txt", "what the running server answers on /healthz and /readyz", d.health(ctx)},
		{"logs.txt", "why the server's log is not in this archive", []string{
			"The server writes its log to standard error and keeps no copy, so this command cannot read it.",
			"Your container runtime or service manager holds the log. If support asks for it, read it before you share it.",
		}},
	}
	about := append([]string{"Observebase diagnostics, made " + d.now.Format(time.RFC3339) + ".", ""}, contentsOf(files)...)
	return append([]diagnosticsFile{{"contents.txt", "this list", about}}, files...)
}

func contentsOf(files []diagnosticsFile) []string {
	lines := make([]string, len(files))
	for i, f := range files {
		lines[i] = fmt.Sprintf("  %-15s %s", f.name, f.about)
	}
	return lines
}

func (d diagnosis) version() []string {
	return []string{
		"version: " + Version,
		"commit: " + Commit,
		"edition: " + cmp.Or(d.set.Name, "open source"),
		"platform: " + runtime.GOOS + "/" + runtime.GOARCH,
		"go: " + runtime.Version(),
	}
}

func (d diagnosis) settings() []string {
	var lines []string
	if d.refusal != nil {
		lines = append(lines, "The server refuses these settings. Settings named in the refusal: "+cmp.Or(strings.Join(config.SettingsNamedIn(d.refusal), ", "), "none")+".",
			"The server's log has the full message.", "")
	}
	if d.fileRefused {
		lines = append(lines, "The settings file cannot be used, so this list has only the variables.", "")
	}
	for _, s := range config.MaskedSettings(d.environ, d.lookup) {
		lines = append(lines, s.Name+": "+s.State)
	}
	return lines
}

func (d diagnosis) database(ctx context.Context) (migrations, license []string) {
	license = []string{"This is the open-source edition, which has no license."}
	url, _ := d.lookup(databaseURLSetting)
	direct, _ := d.lookup(directURLSetting)
	if strings.TrimSpace(url) == "" {
		migrations = []string{databaseURLSetting + " is not set, so the database was not read."}
		if d.set.License != nil {
			license = migrations
		}
		return migrations, license
	}
	quiet := slog.New(slog.DiscardHandler)
	database, err := db.Open(ctx, db.Config{URL: strings.TrimSpace(url), DirectURL: strings.TrimSpace(direct), MigrationSets: d.set.Migrations}, quiet)
	if err != nil {
		migrations = []string{failureLine("The database could not be opened", err)}
		if d.set.License != nil {
			license = migrations
		}
		return migrations, license
	}
	defer database.Close()
	if d.set.License != nil {
		license, err = d.set.License(ctx, extension.ConfigureEnv{Lookup: config.EditionLookup(d.lookup), DB: database, Logger: quiet})
		if err != nil {
			license = []string{failureLine("The license could not be read", err)}
		}
	}
	return migrationLines(ctx, database), license
}

func migrationLines(ctx context.Context, database *db.DB) []string {
	states, err := database.MigrationStates(ctx)
	if err != nil {
		return []string{failureLine("The migration history could not be read", err)}
	}
	lines := make([]string, len(states))
	for i, s := range states {
		lines[i] = fmt.Sprintf("%s: at version %d, this build has %d, %d waiting", s.Table, s.Applied, s.Latest, s.Pending)
	}
	return lines
}

func (d diagnosis) health(ctx context.Context) []string {
	status, _, err := askServer(ctx, d.lookup, "/healthz")
	if err != nil {
		return []string{failureLine("The server did not answer on its own address. Run this command where the server runs, with the same settings", err)}
	}
	lines := []string{fmt.Sprintf("/healthz: %d", status)}
	status, body, err := askServer(ctx, d.lookup, "/readyz")
	if err != nil {
		return append(lines, failureLine("/readyz did not answer", err))
	}
	return append(append(lines, fmt.Sprintf("/readyz: %d", status)), readinessLines(body)...)
}

var plainWord = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

func readinessLines(body []byte) []string {
	var ready struct {
		Status  string            `json:"status"`
		Phase   string            `json:"phase"`
		Checks  map[string]string `json:"checks"`
		Details map[string]string `json:"details"`
	}
	if err := json.Unmarshal(body, &ready); err != nil {
		return []string{"The answer is not the one an Observebase server gives, so it was left out."}
	}
	lines := []string{"status: " + wordOnly(ready.Status), "phase: " + wordOnly(ready.Phase)}
	for _, name := range slices.Sorted(maps.Keys(ready.Checks)) {
		lines = append(lines, "check "+wordOnly(name)+": "+wordOnly(ready.Checks[name]))
	}
	for _, name := range slices.Sorted(maps.Keys(ready.Details)) {
		lines = append(lines, wordOnly(name)+": "+wordOnly(ready.Details[name]))
	}
	return lines
}

func wordOnly(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "left out"
}

func failureLine(what string, err error) string {
	attrs := logattrs.Safe(err)
	facts := make([]string, len(attrs))
	for i, attr := range attrs {
		facts[i] = fmt.Sprint(attr)
	}
	return what + " (" + strings.Join(facts, ", ") + ")."
}

func createArchive(path string, files []diagnosticsFile, now time.Time) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the admin names this path on the command line
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s already exists", path)
	}
	if err != nil {
		return err
	}
	return errors.Join(writeArchive(f, files, now), f.Close())
}

func writeArchive(w io.Writer, files []diagnosticsFile, now time.Time) error {
	archive := zip.NewWriter(w)
	for _, f := range files {
		entry, err := archive.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: now})
		if err != nil {
			return err
		}
		if _, err := io.WriteString(entry, strings.Join(f.lines, "\n")+"\n"); err != nil {
			return err
		}
	}
	return archive.Close()
}
