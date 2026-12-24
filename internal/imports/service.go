package imports

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/grafana"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	MaxBodyBytes      = 8 << 20
	MaxMappingEntries = 50

	importsPerPrincipal  = 1
	importsPerInstance   = 4
	previewsPerPrincipal = 2
	previewsPerInstance  = 4
	defaultLimit         = 50
	maxLimit             = 200
	maxSummaryBytes      = 500
	sourceGrafana        = "grafana"
)

var (
	ErrNotFound      = errors.New("import not found")
	ErrBusy          = errors.New("too many imports in flight")
	ErrInvalidCursor = errors.New("invalid cursor")
	ErrInvalidFilter = errors.New("invalid filter")
)

type UnresolvedError struct {
	Datasources []grafana.SourceDatasource
}

func (e *UnresolvedError) Error() string {
	return "every datasource needs a match before importing"
}

type Request struct {
	JSON           []byte
	Mapping        map[string]string
	Folder         string
	FolderID       pgtype.UUID
	GrafanaVersion int
	RequestID      pgtype.UUID
	Update         pgtype.UUID
	RefuseExisting bool
}

type Existing struct {
	DashboardID string
	Title       string
	Version     int
	CanUpdate   bool
}

type AlreadyImportedError struct{ Existing Existing }

func (e *AlreadyImportedError) Error() string {
	return fmt.Sprintf("this Grafana dashboard was already imported as %q (dashboard %s, version %d)", e.Existing.Title, e.Existing.DashboardID, e.Existing.Version)
}

type UIDMismatchError struct {
	DashboardID string
	Held        string
	Given       string
}

func (e *UIDMismatchError) Error() string {
	given := "has no uid"
	if e.Given != "" {
		given = fmt.Sprintf("has the uid %q", e.Given)
	}
	return fmt.Sprintf("dashboard %s was imported from the Grafana dashboard with uid %q, but this file %s; import the file as a new dashboard instead", e.DashboardID, e.Held, given)
}

type GrafanaImport struct {
	DashboardID    pgtype.UUID
	GrafanaVersion int
}

type Record struct {
	ID              string
	DashboardID     string
	Version         int
	ImporterVersion int
	Title           string
	Mapping         map[string]string
	Summary         grafana.Summary
	Datasources     []grafana.SourceDatasource
	Report          grafana.Report
	GrafanaUID      string
	CreatedBy       dashboards.Author
	Actor           actor.Actor
	CreatedAt       time.Time
}

type Meta struct {
	ID              string
	DashboardID     string
	Version         int
	ImporterVersion int
	Title           string
	Counts          grafana.Counts
	CreatedBy       dashboards.Author
	CreatedAt       time.Time
}

type Imported struct {
	Record     Record
	Dashboard  dashboards.Dashboard
	Version    dashboards.Version
	Replayed   bool
	Updated    bool
	FolderNote string
}

type Service struct {
	db        *db.DB
	dashboard *dashboards.Service
	access    *folders.Access
	registry  *datasource.Registry
	logger    *slog.Logger

	importSlots  *slots
	previewSlots *slots
}

func New(database *db.DB, dash *dashboards.Service, access *folders.Access, registry *datasource.Registry, logger *slog.Logger) *Service {
	return &Service{
		db: database, dashboard: dash, access: access, registry: registry, logger: logger,
		importSlots:  newSlots(importsPerPrincipal, importsPerInstance),
		previewSlots: newSlots(previewsPerPrincipal, previewsPerInstance),
	}
}

type LoadFunc func() (Request, error)

func loadChecked(load LoadFunc) (Request, error) {
	req, err := load()
	if err != nil {
		return Request{}, err
	}
	return req, checkLimits(req)
}

func fixed(req Request) LoadFunc {
	return func() (Request, error) { return req, nil }
}

func (s *Service) Preview(ctx context.Context, by auth.Principal, req Request) (*grafana.Result, error) {
	return s.PreviewFrom(ctx, by, fixed(req))
}

func (s *Service) PreviewFrom(ctx context.Context, by auth.Principal, load LoadFunc) (*grafana.Result, error) {
	release, ok := s.previewSlots.acquire(principalKey(by))
	if !ok {
		return nil, ErrBusy
	}
	defer release()
	req, err := load()
	if err != nil {
		return nil, err
	}
	if err := checkLimits(req); err != nil {
		return nil, err
	}
	return grafana.Convert(req.JSON, s.options(ctx, req))
}

func (s *Service) ExistingFor(ctx context.Context, by auth.Principal, uid string) (*Existing, error) {
	if uid == "" {
		return nil, nil
	}
	held, found, err := s.DashboardByGrafanaUID(ctx, uid)
	if err != nil || !found {
		return nil, err
	}
	return s.existingOf(ctx, by, held.DashboardID)
}

func (s *Service) existingOf(ctx context.Context, by auth.Principal, dashboardID pgtype.UUID) (*Existing, error) {
	access, err := s.access.Dashboard(ctx, by, dashboardID)
	if errors.Is(err, folders.ErrNotFound) || errors.Is(err, folders.ErrNoAccess) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	dash, ver, err := s.dashboard.Get(ctx, dashboardID)
	if errors.Is(err, dashboards.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Existing{DashboardID: dash.ID, Title: dash.Title, Version: ver.Number, CanUpdate: access.Abilities.Has(folders.NeedEdit) && !access.Refuses(folders.NeedContent)}, nil
}

func (s *Service) Import(ctx context.Context, by auth.Principal, req Request) (Imported, error) {
	imported, err := s.importRequest(ctx, by, req)
	return s.named(ctx, by, imported, err)
}

func (s *Service) named(ctx context.Context, by auth.Principal, imported Imported, err error) (Imported, error) {
	err = cmp.Or(err, actor.Resolve(ctx, s.db.Queries(), s.access.Sight(by), &imported.Record.Actor))
	imported.Dashboard, imported.Version, err = s.dashboard.Named(ctx, by, imported.Dashboard, imported.Version, err)
	return imported, err
}

func (s *Service) importRequest(ctx context.Context, by auth.Principal, req Request) (Imported, error) {
	if req.RequestID.Valid {
		dash, ver, found, err := s.dashboard.CreatedByRequest(ctx, req.RequestID)
		if err != nil {
			return Imported{}, err
		}
		if found {
			return s.replay(ctx, dash, ver)
		}
	}
	return s.importFrom(ctx, by, fixed(req))
}

func (s *Service) ImportFrom(ctx context.Context, by auth.Principal, load LoadFunc) (Imported, error) {
	imported, err := s.importFrom(ctx, by, load)
	return s.named(ctx, by, imported, err)
}

func (s *Service) importFrom(ctx context.Context, by auth.Principal, load LoadFunc) (Imported, error) {
	release, ok := s.importSlots.acquire(principalKey(by))
	if !ok {
		return Imported{}, ErrBusy
	}
	defer release()
	req, err := loadChecked(load)
	if err != nil {
		return Imported{}, err
	}
	if req.Update.Valid {
		return s.update(ctx, by, req.Update, req)
	}

	result, err := grafana.Convert(req.JSON, s.options(ctx, req))
	if err != nil {
		return Imported{}, err
	}
	if !result.Ready() {
		return Imported{}, &UnresolvedError{Datasources: result.Datasources}
	}
	if err := s.refuseExisting(ctx, by, req, result.Summary.UID); err != nil {
		return Imported{}, err
	}
	rawSpec, err := json.Marshal(result.Spec)
	if err != nil {
		return Imported{}, fmt.Errorf("marshal imported spec: %w", err)
	}
	cols, err := encodeColumns(req, result)
	if err != nil {
		return Imported{}, err
	}
	target, err := s.importFolder(ctx, by, req, result.Summary.FolderTitle)
	if err != nil {
		return Imported{}, err
	}

	var inserted dbsqlc.InsertImportRow
	hook := s.insertHook(req, by, cols, result, &inserted)
	dash, ver, _, replayed, err := s.dashboard.CreateImported(ctx, by, target.Folder.ID, rawSpec, versionSummary(importedPrefix, result.Summary.Title), req.RequestID, hook)
	if err != nil {
		return Imported{}, err
	}
	if replayed {
		return s.replay(ctx, dash, ver)
	}
	imported := Imported{
		Dashboard:  dash,
		Version:    ver,
		FolderNote: target.Note,
		Record:     newRecord(ctx, req, by, result, dash, ver, inserted),
	}
	s.logImported(ctx, imported)
	return imported, nil
}

func (s *Service) refuseExisting(ctx context.Context, by auth.Principal, req Request, uid string) error {
	if !req.RefuseExisting {
		return nil
	}
	existing, err := s.ExistingFor(ctx, by, uid)
	if err != nil || existing == nil {
		return err
	}
	return &AlreadyImportedError{Existing: *existing}
}

func (s *Service) insertHook(req Request, by auth.Principal, cols columns, result *grafana.Result, inserted *dbsqlc.InsertImportRow) func(context.Context, *dbsqlc.Queries, dashboards.Dashboard, dashboards.Version, []spec.Issue) error {
	return func(ctx context.Context, q *dbsqlc.Queries, dash dashboards.Dashboard, ver dashboards.Version, issues []spec.Issue) error {
		result.Verify(issues)
		replaceNULInReport(&result.Report)
		params, err := insertParams(cols, result.Report, dash, ver, by)
		if err != nil {
			return err
		}
		params.GrafanaUid = result.Summary.UID
		if params.GrafanaUid != "" {
			if err := q.LockImportGrafanaUID(ctx, workspace.LockKey(ctx, params.GrafanaUid)); err != nil {
				return fmt.Errorf("lock grafana uid: %w", err)
			}
			if req.RefuseExisting {
				if err := s.refuseHeld(ctx, q, by, params.GrafanaUid); err != nil {
					return err
				}
			}
		}
		*inserted, err = q.InsertImport(ctx, params)
		if err != nil {
			return fmt.Errorf("insert import: %w", err)
		}
		return nil
	}
}

func newRecord(ctx context.Context, req Request, by auth.Principal, result *grafana.Result, dash dashboards.Dashboard, ver dashboards.Version, inserted dbsqlc.InsertImportRow) Record {
	return Record{
		ID:              inserted.ID.String(),
		DashboardID:     dash.ID,
		Version:         ver.Number,
		ImporterVersion: grafana.ImporterVersion,
		Title:           dash.Title,
		Mapping:         mappingOf(req),
		Summary:         result.Summary,
		Datasources:     result.Datasources,
		Report:          result.Report,
		GrafanaUID:      inserted.GrafanaUid,
		CreatedBy:       dashboards.Author{Kind: string(by.Kind), ID: by.ID, Name: by.Name, Email: by.Email},
		Actor:           actor.In(ctx, by, req.RequestID.String()),
		CreatedAt:       inserted.CreatedAt.Time.UTC(),
	}
}

func (s *Service) refuseHeld(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, uid string) error {
	held, err := q.DashboardByGrafanaUID(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find import by grafana uid: %w", err)
	}
	existing, err := s.existingOf(ctx, by, held.DashboardID)
	if err != nil || existing == nil {
		return err
	}
	return &AlreadyImportedError{Existing: *existing}
}

func (s *Service) importFolder(ctx context.Context, by auth.Principal, req Request, fromJSON string) (folders.ImportFolder, error) {
	if req.FolderID.Valid {
		folder, err := s.access.CreationFolder(ctx, by, req.FolderID)
		return folders.ImportFolder{Folder: folder}, err
	}
	title := req.Folder
	if title == "" {
		title = fromJSON
	}
	return s.access.ForImport(ctx, by, title)
}

func (s *Service) Reimport(ctx context.Context, by auth.Principal, dashboardID pgtype.UUID, req Request) (Imported, error) {
	release, ok := s.importSlots.acquire(principalKey(by))
	if !ok {
		return Imported{}, ErrBusy
	}
	defer release()
	if err := checkLimits(req); err != nil {
		return Imported{}, err
	}
	return s.reimport(ctx, by, dashboardID, req, "")
}

func (s *Service) update(ctx context.Context, by auth.Principal, dashboardID pgtype.UUID, req Request) (Imported, error) {
	access, err := s.access.Dashboard(ctx, by, dashboardID)
	switch {
	case errors.Is(err, folders.ErrNotFound), errors.Is(err, folders.ErrNoAccess):
		return Imported{}, dashboards.ErrNotFound
	case err != nil:
		return Imported{}, err
	case !access.Abilities.Has(folders.NeedEdit):
		return Imported{}, folders.ErrForbidden
	case access.Refuses(folders.NeedContent):
		return Imported{}, folders.ErrProvisioned
	}
	held, err := s.ForDashboard(ctx, dashboardID)
	if err != nil {
		return Imported{}, err
	}
	return s.reimport(ctx, by, dashboardID, req, held.Summary.UID)
}

func (s *Service) reimport(ctx context.Context, by auth.Principal, dashboardID pgtype.UUID, req Request, wantUID string) (Imported, error) {
	result, err := grafana.Convert(req.JSON, s.options(ctx, req))
	if err != nil {
		return Imported{}, err
	}
	if wantUID != "" && result.Summary.UID != wantUID {
		return Imported{}, &UIDMismatchError{DashboardID: dashboardID.String(), Held: wantUID, Given: result.Summary.UID}
	}
	if !result.Ready() {
		return Imported{}, &UnresolvedError{Datasources: result.Datasources}
	}
	rawSpec, err := json.Marshal(result.Spec)
	if err != nil {
		return Imported{}, fmt.Errorf("marshal imported spec: %w", err)
	}
	cols, err := encodeColumns(req, result)
	if err != nil {
		return Imported{}, err
	}
	latest, err := s.dashboard.LatestVersion(ctx, dashboardID)
	if err != nil {
		return Imported{}, err
	}
	res, err := s.dashboard.Save(ctx, by, dashboards.SaveInput{
		DashboardID: dashboardID,
		Parent:      latest,
		Spec:        rawSpec,
		Summary:     versionSummary(updatedPrefix, result.Summary.Title),
		InTxSaved:   updateHook(cols, result),
	})
	if err != nil {
		return Imported{}, err
	}
	dash, ver := res.Dashboard, res.Version
	record, err := s.ForDashboard(ctx, dashboardID)
	if err != nil {
		return Imported{}, err
	}
	imported := Imported{Record: record, Dashboard: dash, Version: ver, Updated: true}
	s.logImported(ctx, imported)
	return imported, nil
}

func updateHook(cols columns, result *grafana.Result) func(context.Context, *dbsqlc.Queries, dashboards.Dashboard, dashboards.Version) error {
	return func(ctx context.Context, q *dbsqlc.Queries, dash dashboards.Dashboard, ver dashboards.Version) error {
		result.Verify(issuesOf(ver.Unverified))
		replaceNULInReport(&result.Report)
		rawReport, err := json.Marshal(result.Report)
		if err != nil {
			return fmt.Errorf("marshal import report: %w", err)
		}
		dashboardID, err := db.ParseUUID(dash.ID)
		if err != nil {
			return err
		}
		updated, err := q.UpdateImport(ctx, dbsqlc.UpdateImportParams{
			DashboardID:     dashboardID,
			Version:         httpapi.Int32(ver.Number),
			ImporterVersion: httpapi.Int32(grafana.ImporterVersion),
			Mapping:         cols.mapping,
			Summary:         cols.summary,
			Datasources:     cols.datasources,
			Report:          rawReport,
			Title:           dash.Title,
		})
		if err != nil {
			return fmt.Errorf("update import: %w", err)
		}
		if updated == 0 {
			return ErrNotFound
		}
		return nil
	}
}

func issuesOf(u dashboards.Unverified) []spec.Issue {
	var issues []spec.Issue
	for _, p := range u.Panels {
		issues = append(issues, p.Issues...)
	}
	for _, v := range u.Variables {
		issues = append(issues, v.Issues...)
	}
	return issues
}

func (s *Service) DashboardByGrafanaUID(ctx context.Context, uid string) (GrafanaImport, bool, error) {
	row, err := s.db.Queries().DashboardByGrafanaUID(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return GrafanaImport{}, false, nil
	}
	if err != nil {
		return GrafanaImport{}, false, fmt.Errorf("find import by grafana uid: %w", err)
	}
	return GrafanaImport{DashboardID: row.DashboardID, GrafanaVersion: int(row.GrafanaVersion)}, true, nil
}

func (s *Service) replay(ctx context.Context, dash dashboards.Dashboard, ver dashboards.Version) (Imported, error) {
	imported := Imported{Dashboard: dash, Version: ver, Replayed: true}
	id, err := db.ParseUUID(dash.ID)
	if err != nil {
		return Imported{}, fmt.Errorf("dashboard id: %w", err)
	}
	record, err := s.ForDashboard(ctx, id)
	switch {
	case err == nil:
		imported.Record = record
	case !errors.Is(err, ErrNotFound):
		return Imported{}, err
	}
	s.logImported(ctx, imported)
	return imported, nil
}

func (s *Service) logImported(ctx context.Context, imported Imported) {
	s.logger.InfoContext(ctx, "dashboard imported",
		slog.String("dashboard_id", imported.Dashboard.ID),
		slog.String("import_id", imported.Record.ID),
		slog.Bool("replayed", imported.Replayed),
		slog.Int("panels", imported.Record.Report.Counts.Total),
		slog.Int("unverified", imported.Record.Report.Counts.Unverified),
	)
}

type ListParams struct {
	Limit       int
	Cursor      string
	MadeBy      *auth.Principal
	DashboardID pgtype.UUID
}

func (s *Service) List(ctx context.Context, by auth.Principal, p ListParams) ([]Meta, string, error) {
	after, ok := httpapi.DecodeTimeCursor(p.Cursor)
	if !ok {
		return nil, "", ErrInvalidCursor
	}
	levels, err := s.access.Levels(ctx, by)
	if err != nil {
		return nil, "", err
	}
	limit := p.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	params := dbsqlc.ListImportsParams{RowLimit: httpapi.Int32(limit + 1), DashboardID: p.DashboardID, Folders: levels.Visible()}
	if p.MadeBy != nil {
		madeByID, err := db.ParseUUID(p.MadeBy.ID)
		if err != nil {
			return nil, "", fmt.Errorf("parse made_by id: %w", err)
		}
		params.MadeByKind = pgtype.Text{String: string(p.MadeBy.Kind), Valid: true}
		params.MadeByID = madeByID
	}
	if after != nil {
		params.CursorCreatedAt = pgtype.Timestamptz{Time: after.Time, Valid: true}
		params.CursorID = after.ID
	}
	rows, err := s.db.Queries().ListImports(ctx, params)
	if err != nil {
		return nil, "", fmt.Errorf("list imports: %w", err)
	}
	items := make([]Meta, 0, min(len(rows), limit))
	for _, r := range rows {
		var counts grafana.Counts
		if err := json.Unmarshal([]byte(r.Counts), &counts); err != nil {
			return nil, "", fmt.Errorf("decode import counts: %w", err)
		}
		items = append(items, Meta{
			ID:              r.ID.String(),
			DashboardID:     r.DashboardID.String(),
			Version:         int(r.Version),
			ImporterVersion: int(r.ImporterVersion),
			Title:           r.Title,
			Counts:          counts,
			CreatedBy:       author(r.CreatedByKind, r.CreatedByID, r.CreatedByName, r.CreatedByEmail),
			CreatedAt:       r.CreatedAt.Time.UTC(),
		})
	}
	if len(items) <= limit {
		return items, "", nil
	}
	items = items[:limit]
	last := items[len(items)-1]
	return items, httpapi.EncodeTimeCursor(last.CreatedAt, last.ID), nil
}

func (s *Service) ReadForDashboard(ctx context.Context, by auth.Principal, dashboardID pgtype.UUID) (Record, error) {
	record, err := s.ForDashboard(ctx, dashboardID)
	err = cmp.Or(err, actor.Resolve(ctx, s.db.Queries(), s.access.Sight(by), &record.Actor))
	return record, err
}

func (s *Service) ForDashboard(ctx context.Context, dashboardID pgtype.UUID) (Record, error) {
	row, err := s.db.Queries().GetImportByDashboard(ctx, dashboardID)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, _, err := s.dashboard.Get(ctx, dashboardID); err != nil {
			return Record{}, err
		}
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, fmt.Errorf("get import: %w", err)
	}
	record := Record{
		ID:              row.ID.String(),
		DashboardID:     row.DashboardID.String(),
		Version:         int(row.Version),
		ImporterVersion: int(row.ImporterVersion),
		Title:           row.Title,
		GrafanaUID:      row.GrafanaUid,
		CreatedBy:       author(row.CreatedByKind, row.CreatedByID, row.CreatedByName, row.CreatedByEmail),
		Actor: actor.FromColumns(actor.Columns{
			Kind: row.CreatedByKind, ID: row.CreatedByID, Name: cmp.Or(row.CreatedByName, row.CreatedByEmail),
			Origin: row.Origin, Client: row.OriginClient, RunID: row.RunID,
		}),
		CreatedAt: row.CreatedAt.Time.UTC(),
	}
	for _, column := range []struct {
		name string
		raw  []byte
		into any
	}{
		{"mapping", row.Mapping, &record.Mapping},
		{"summary", row.Summary, &record.Summary},
		{"datasources", row.Datasources, &record.Datasources},
		{"report", row.Report, &record.Report},
	} {
		if err := json.Unmarshal(column.raw, column.into); err != nil {
			return Record{}, fmt.Errorf("decode import %s: %w", column.name, err)
		}
	}
	return record, nil
}

func (s *Service) options(ctx context.Context, req Request) grafana.Options {
	return grafana.Options{Datasources: s.Datasources(ctx), Mapping: req.Mapping}
}

func (s *Service) Datasources(ctx context.Context) []grafana.Datasource {
	list := s.registry.Visible(ctx)
	ours := make([]grafana.Datasource, len(list))
	for i, in := range list {
		ours[i] = grafana.Datasource{UID: in.UID, Type: in.Datasource.Type(), Aliases: in.GrafanaUIDs}
	}
	return ours
}

func (s *Service) MappingFor(ctx context.Context, raw []byte, shared map[string]string) map[string]string {
	used := map[string]string{}
	if len(shared) == 0 {
		return used
	}
	result, err := grafana.Convert(raw, grafana.Options{Datasources: s.Datasources(ctx)})
	if err != nil {
		return used
	}
	for _, d := range result.Datasources {
		if target, ok := shared[d.Key]; ok && slices.Contains(d.Candidates, target) {
			used[d.Key] = target
		}
	}
	return used
}

func principalKey(by auth.Principal) string {
	return string(by.Kind) + ":" + by.ID
}

type slots struct {
	perPrincipal int
	perInstance  int

	mu       sync.Mutex
	byKey    map[string]int
	inFlight int
}

func newSlots(perPrincipal, perInstance int) *slots {
	return &slots{perPrincipal: perPrincipal, perInstance: perInstance, byKey: map[string]int{}}
}

func (s *slots) acquire(key string) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byKey[key] >= s.perPrincipal || s.inFlight >= s.perInstance {
		return nil, false
	}
	s.byKey[key]++
	s.inFlight++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.byKey[key]--; s.byKey[key] == 0 {
			delete(s.byKey, key)
		}
		s.inFlight--
	}, true
}

type storedSummary struct {
	grafana.Summary
	GrafanaVersion int `json:"grafana_version,omitempty"`
}

type columns struct {
	mapping, summary, datasources []byte
}

func encodeColumns(req Request, result *grafana.Result) (columns, error) {
	var cols columns
	var report []byte
	var issues []spec.Issue
	for _, column := range []struct {
		name string
		from any
		into *[]byte
	}{
		{"mapping", mappingOf(req), &cols.mapping},
		{"summary", storedSummary{Summary: result.Summary, GrafanaVersion: req.GrafanaVersion}, &cols.summary},
		{"datasources", result.Datasources, &cols.datasources},
		{"report", result.Report, &report},
	} {
		raw, err := json.Marshal(column.from)
		if err != nil {
			return columns{}, fmt.Errorf("marshal import %s: %w", column.name, err)
		}
		*column.into = raw
		for _, issue := range spec.NULIssues(raw) {
			issue.Path = "/" + column.name + issue.Path
			issues = append(issues, issue)
		}
	}
	if len(issues) > 0 {
		return columns{}, &dashboards.InvalidSpecError{Issues: issues}
	}
	return cols, nil
}

func replaceNULInReport(report *grafana.Report) {
	clean := func(s string) string { return strings.ReplaceAll(s, "\x00", "\uFFFD") }
	for i := range report.Panels {
		for j, reason := range report.Panels[i].Reasons {
			report.Panels[i].Reasons[j] = clean(reason)
		}
	}
	for i := range report.Notes {
		report.Notes[i].Reason = clean(report.Notes[i].Reason)
	}
	cleanBlocks(report.Blocks, clean)
}

func cleanOptional(s *string, clean func(string) string) {
	if s != nil {
		*s = clean(*s)
	}
}

func cleanBlocks(blocks []grafana.Block, clean func(string) string) {
	for i := range blocks {
		b := &blocks[i]
		b.Title, b.Path = clean(b.Title), clean(b.Path)
		cleanOptional(b.Reason, clean)
		for j := range b.Options {
			line := &b.Options[j]
			line.Path = clean(line.Path)
			cleanOptional(line.Reason, clean)
		}
		cleanBlocks(b.Blocks, clean)
	}
}

func insertParams(cols columns, report grafana.Report, dash dashboards.Dashboard, ver dashboards.Version, by auth.Principal) (dbsqlc.InsertImportParams, error) {
	dashboardID, err := db.ParseUUID(dash.ID)
	if err != nil {
		return dbsqlc.InsertImportParams{}, fmt.Errorf("dashboard id: %w", err)
	}
	authorID, err := db.ParseUUID(by.ID)
	if err != nil {
		return dbsqlc.InsertImportParams{}, fmt.Errorf("author id: %w", err)
	}
	rawReport, err := json.Marshal(report)
	if err != nil {
		return dbsqlc.InsertImportParams{}, fmt.Errorf("marshal import report: %w", err)
	}
	return dbsqlc.InsertImportParams{
		DashboardID:     dashboardID,
		Version:         httpapi.Int32(ver.Number),
		Source:          sourceGrafana,
		ImporterVersion: httpapi.Int32(grafana.ImporterVersion),
		Mapping:         cols.mapping,
		Summary:         cols.summary,
		Datasources:     cols.datasources,
		Report:          rawReport,
		Title:           dash.Title,
		CreatedByKind:   string(by.Kind),
		CreatedByID:     authorID,
		CreatedByName:   by.Name,
		CreatedByEmail:  pgtype.Text{String: by.Email, Valid: by.Email != ""},
	}, nil
}

func checkLimits(req Request) error {
	if len(req.JSON) > MaxBodyBytes {
		return &grafana.InputError{Code: "too_large", Message: fmt.Sprintf("the dashboard JSON is %d bytes; the limit is %d", len(req.JSON), MaxBodyBytes)}
	}
	if len(req.Mapping) > MaxMappingEntries {
		return &grafana.InputError{Code: "invalid_mapping", Message: fmt.Sprintf("the mapping has %d entries; the limit is %d", len(req.Mapping), MaxMappingEntries)}
	}
	return nil
}

func mappingOf(req Request) map[string]string {
	if req.Mapping == nil {
		return map[string]string{}
	}
	return req.Mapping
}

const (
	importedPrefix = "Imported"
	updatedPrefix  = "Updated"
)

func versionSummary(verb, title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return verb + " from Grafana"
	}
	prefix, suffix := verb+` "`, `" from Grafana`
	if room := maxSummaryBytes - len(prefix) - len(suffix); len(title) > room {
		cut := room
		for cut > 0 && !utf8.RuneStart(title[cut]) {
			cut--
		}
		title = title[:cut]
	}
	return prefix + title + suffix
}

func author(kind string, id pgtype.UUID, name, email string) dashboards.Author {
	return dashboards.Author{Kind: kind, ID: id.String(), Name: name, Email: email}
}
