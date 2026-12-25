package provision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/specfiles"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	pollInterval    = 30 * time.Second
	maxMessageBytes = 2048
	summaryPrefix   = "Provisioned from "
	sessionLockName = "provision"
	provisionAction = "provision.apply"
	reasonUnchanged = "unchanged"
)

var (
	ErrOff           = errors.New("provisioning is off: OBSERVEBASE_PROVISION_DIR is not set")
	ErrDirUnreadable = errors.New("the provisioning directory cannot be read")
)

var Principal = auth.Principal{
	Kind: auth.KindServiceAccount,
	ID:   folders.ProvisioningPrincipalID,
	Name: "Provisioning",
	Role: auth.RoleAdmin,
}

type Provisioner struct {
	logger     *slog.Logger
	dashboards *dashboards.Service
	knowledge  *knowledge.Service
	folders    *folders.Access
	store      store
	dir        string
	skip       func() []string
	ownFolder  bool

	mu      sync.Mutex
	logged  map[string]string
	gone    map[string]bool
	failing bool
	saves   int
}

func New(logger *slog.Logger, dash *dashboards.Service, entries *knowledge.Service, access *folders.Access, database *db.DB, dir string) *Provisioner {
	return &Provisioner{
		logger:     logger,
		dashboards: dash,
		knowledge:  entries,
		folders:    access,
		store:      store{db: database},
		dir:        dir,
		logged:     map[string]string{},
		gone:       map[string]bool{},
	}
}

type Report struct {
	Dir        string
	Dashboards []Provisioned
	Errors     []FileError
}

type Provisioned struct {
	Path        string
	DashboardID string
	Folder      string
	UpdatedAt   time.Time
	LastError   string
}

type FileError struct {
	Path    string
	Message string
	SeenAt  time.Time
}

func (p *Provisioner) Report(ctx context.Context) (Report, error) {
	rows, err := p.store.dashboards(ctx)
	if err != nil {
		return Report{}, err
	}
	failed, err := p.store.errors(ctx)
	if err != nil {
		return Report{}, err
	}
	out := Report{Dir: p.dir, Dashboards: make([]Provisioned, 0, len(rows)), Errors: make([]FileError, 0, len(failed))}
	for _, r := range rows {
		out.Dashboards = append(out.Dashboards, Provisioned{Path: r.Path, DashboardID: r.DashboardID.String(), Folder: r.FolderTitle, UpdatedAt: r.UpdatedAt.Time, LastError: r.LastError})
	}
	for _, e := range failed {
		out.Errors = append(out.Errors, FileError{Path: e.Path, Message: e.Message, SeenAt: e.SeenAt.Time})
	}
	return out, nil
}

func (p *Provisioner) Run(ctx context.Context) error {
	return p.run(ctx, true)
}

func (p *Provisioner) run(ctx context.Context, requested bool) error {
	if p.dir == "" {
		return ErrOff
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.store.db.WithSessionLock(datasource.WithAccess(ctx, datasource.Access{System: true}), sessionLockName, func(ctx context.Context) error {
		return p.provisionAll(ctx, requested)
	})
}

func (p *Provisioner) provisionAll(ctx context.Context, requested bool) error {
	files, err := specfiles.Scan(p.dir, p.skipped()...)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDirUnreadable, err)
	}
	rows, err := p.store.dashboards(ctx)
	if err != nil {
		return err
	}
	known := make(map[string]dbsqlc.ListProvisionedDashboardsRow, len(rows))
	for _, r := range rows {
		known[r.Path] = r
	}
	ctx = origin.With(ctx, origin.Origin{Kind: origin.API})
	present := make(map[string]bool, len(files))
	failing := false
	p.saves = 0
	for _, f := range files {
		present[f.Path] = true
		delete(p.gone, f.Path)
		row, found := known[f.Path]
		failed, err := p.provisionFile(ctx, f, row, found)
		if err != nil {
			return err
		}
		failing = failing || failed
	}
	failed, err := p.provisionKnowledge(ctx, present)
	if err != nil {
		return err
	}
	failing = failing || failed
	if err := p.clearRemovedErrors(ctx, present); err != nil {
		return err
	}
	if err := p.noteGone(ctx, rows, present); err != nil {
		return err
	}
	p.failing = failing
	if requested && p.saves == 0 && !failing {
		return p.store.unchanged(ctx)
	}
	return nil
}

func (p *Provisioner) noteGone(ctx context.Context, rows []dbsqlc.ListProvisionedDashboardsRow, present map[string]bool) error {
	for _, r := range rows {
		if present[r.Path] {
			continue
		}
		if r.LastError != "" {
			delete(p.logged, r.Path)
			if err := p.store.dashboardFailed(ctx, r.Path, ""); err != nil {
				return err
			}
		}
		if !p.gone[r.Path] {
			p.gone[r.Path] = true
			p.logger.InfoContext(ctx, "a provisioned file is gone; its dashboard stays", slog.String("path", r.Path), slog.String("dashboard_id", r.DashboardID.String()))
		}
	}
	return nil
}

func (p *Provisioner) skipped() []string {
	if p.skip == nil {
		return nil
	}
	return p.skip()
}

func (p *Provisioner) Watch(ctx context.Context) {
	if p.dir == "" {
		return
	}
	p.logger.InfoContext(ctx, "dashboard provisioning configured", slog.String("dir", p.dir))
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	var seen string
	unreadable := false
	for {
		stamp, err := fingerprint(p.dir, p.skipped())
		switch {
		case err != nil:
			if !unreadable && !p.folderNotMadeYet(err) {
				p.logger.ErrorContext(ctx, "the provisioning directory cannot be read", logattrs.Failure("provision_dir_unreadable", err, slog.String("dir", p.dir))...)
			}
			unreadable = true
		case stamp != seen || p.retrying():
			unreadable = false
			if err := p.run(ctx, false); err != nil {
				if ctx.Err() == nil {
					p.logger.ErrorContext(ctx, "provisioning run failed", logattrs.Failure("provision_failed", err, slog.String("dir", p.dir))...)
				}
			} else {
				seen = stamp
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (p *Provisioner) retrying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failing
}

func (p *Provisioner) provisionFile(ctx context.Context, f specfiles.File, row dbsqlc.ListProvisionedDashboardsRow, found bool) (bool, error) {
	raw, err := specfiles.Read(p.dir, f.Path)
	if err != nil {
		return p.fail(ctx, f, found, err)
	}
	digest := sha256.Sum256(raw)
	sum := hex.EncodeToString(digest[:])
	if found && row.ContentSha256 == sum {
		if row.LastError == "" {
			return false, nil
		}
		delete(p.logged, f.Path)
		return false, p.store.dashboardFailed(ctx, f.Path, "")
	}
	summary := summaryPrefix + f.Path
	if found {
		_, latest, err := p.dashboards.Get(ctx, row.DashboardID)
		if err != nil {
			return p.fail(ctx, f, found, err)
		}
		res, err := p.dashboards.Save(ctx, Principal, dashboards.SaveInput{
			DashboardID:     row.DashboardID,
			Parent:          latest.Number,
			Spec:            raw,
			Summary:         summary,
			ReplacedVersion: versionReplaced(latest.VersionMeta),
			InTxSaved:       binding(f.Path, sum, row.FolderTitle),
		})
		if err != nil {
			return p.fail(ctx, f, found, err)
		}
		p.store.recordSaved(ctx, row.DashboardID)
		p.saved(ctx, f, row.DashboardID.String(), res.Version.Number)
		p.saves++
		return false, nil
	}
	target, err := p.folders.ForImport(ctx, Principal, f.Folder)
	if err != nil {
		return p.fail(ctx, f, found, err)
	}
	dash, ver, err := p.dashboards.CreateSaved(ctx, Principal, target.Folder.ID, raw, summary, binding(f.Path, sum, target.Folder.Title))
	if err != nil {
		return p.fail(ctx, f, found, err)
	}
	id, err := db.ParseUUID(dash.ID)
	if err != nil {
		return false, err
	}
	p.store.recordSaved(ctx, id)
	p.saved(ctx, f, dash.ID, ver.Number)
	p.saves++
	return false, nil
}

func versionReplaced(latest dashboards.VersionMeta) int {
	if latest.Author.ID == Principal.ID {
		return 0
	}
	return latest.Number
}

func binding(path, sum, folder string) func(context.Context, *dbsqlc.Queries, dashboards.Dashboard, dashboards.Version) error {
	return func(ctx context.Context, q *dbsqlc.Queries, dash dashboards.Dashboard, _ dashboards.Version) error {
		id, err := db.ParseUUID(dash.ID)
		if err != nil {
			return err
		}
		return bind(ctx, q, path, id, sum, folder)
	}
}

func (p *Provisioner) saved(ctx context.Context, f specfiles.File, dashboardID string, version int) {
	delete(p.logged, f.Path)
	p.logger.InfoContext(ctx, "provisioned a dashboard", slog.String("path", f.Path), slog.String("dashboard_id", dashboardID), slog.Int("version", version))
}

func (p *Provisioner) fail(ctx context.Context, f specfiles.File, found bool, cause error) (bool, error) {
	message, code := describe(cause)
	if p.logged[f.Path] != message {
		p.logged[f.Path] = message
		p.logger.WarnContext(ctx, "provisioning a file failed", logattrs.Failure(code, cause, slog.String("path", f.Path))...)
	}
	if found {
		return true, p.store.dashboardFailed(ctx, f.Path, message)
	}
	return true, p.store.fileFailed(ctx, f.Path, message)
}

func (p *Provisioner) clearRemovedErrors(ctx context.Context, present map[string]bool) error {
	failed, err := p.store.errors(ctx)
	if err != nil {
		return err
	}
	for _, e := range failed {
		if present[e.Path] {
			continue
		}
		delete(p.logged, e.Path)
		if err := p.store.clearError(ctx, e.Path); err != nil {
			return err
		}
	}
	return nil
}

func describe(err error) (message, code string) {
	var invalid *dashboards.InvalidSpecError
	var restricted *folders.RestrictedContentError
	var conflict *dashboards.ConflictError
	var pathErr *fs.PathError
	var invalidEntry *knowledge.InvalidError
	switch {
	case errors.As(err, &invalid):
		return issuesMessage(invalid.Issues), "invalid_spec"
	case errors.As(err, &invalidEntry):
		return truncate(invalidEntry.Error(), maxMessageBytes), "invalid_knowledge"
	case errors.As(err, &conflict):
		return "the dashboard got a newer version while the file was saved; the next run saves it again", "version_conflict"
	case errors.As(err, &restricted):
		return restricted.Error(), CodeRestricted
	case errors.As(err, &pathErr):
		return "the file cannot be read", "file_unreadable"
	case errors.Is(err, folders.ErrForbidden), errors.Is(err, folders.ErrNoAccess), errors.Is(err, dashboards.ErrFolderNotFound), errors.Is(err, dashboards.ErrNotFound):
		return "the provisioning account cannot save into this folder or dashboard", "forbidden"
	}
	return "the save failed; the server log has the cause", "internal"
}

func issuesMessage(issues []spec.Issue) string {
	parts := make([]string, 0, len(issues))
	for _, issue := range issues {
		parts = append(parts, issue.Path+": "+issue.Message)
	}
	return truncate("the spec is invalid: "+strings.Join(parts, "; "), maxMessageBytes)
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func (p *Provisioner) folderNotMadeYet(err error) bool {
	return p.ownFolder && errors.Is(err, fs.ErrNotExist)
}

func fingerprint(dir string, skip []string) (string, error) {
	files, err := specfiles.Scan(dir, skip...)
	if err != nil {
		return "", err
	}
	notes, err := specfiles.ScanMarkdown(dir, skip...)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, f := range append(files, notes...) {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f.Path)))
		if err != nil {
			_, _ = fmt.Fprintf(h, "%s\x00missing\n", f.Path)
			continue
		}
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00%d\n", f.Path, info.Size(), info.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
