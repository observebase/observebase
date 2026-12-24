package dashboards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/health/healthrule"
	"github.com/observebase/observebase/internal/health/repairprompt"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/placement"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/queryterms"
	"github.com/observebase/observebase/internal/termsindex"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	viaDirect  = "direct"
	viaAgent   = "agent"
	viaStarter = "starter"

	uniqueViolation          = "23505"
	requestVersionConstraint = "dashboard_versions_run_id_key"
	foreignKeyViolation      = "23503"
	dashboardFolderFK        = "dashboards_folder_id_fkey"
)

var (
	errStaleParent  = errors.New("parent version is no longer the latest")
	errRequestSaved = errors.New("a version already exists for the request id")
)

type Author struct {
	Kind  string
	ID    string
	Name  string
	Email string
}

type Creator struct {
	Author       Author
	Origin       string
	OriginClient string
	Via          string
	RunID        string
	Agent        actor.Agent
}

type Dashboard struct {
	ID                  string
	Title               string
	Tags                []string
	LatestVersion       int
	CreatedAt           time.Time
	UpdatedAt           time.Time
	UpdatedBy           Author
	Creator             Creator
	Folder              folders.Folder
	Abilities           folders.Abilities
	Provisioned         bool
	ManagedBy           folders.ManagedBy
	editsBesidesContent bool
}

func (d Dashboard) MayDelete() bool { return d.Abilities.Edit || d.editsBesidesContent }

func (d Dashboard) MayAnnotate() bool { return d.Abilities.Edit || d.editsBesidesContent }

type VersionMeta struct {
	Number         int
	ParentVersion  *int
	RestoredFrom   *int
	Summary        string
	Author         Author
	CreatedAt      time.Time
	Origin         string
	OriginClient   string
	AgentRequestID string
	Agent          actor.Agent

	MergedProposalID string
}

type Version struct {
	VersionMeta
	Spec       *spec.Dashboard
	Unverified Unverified
}

type newVersion struct {
	dashboardID    pgtype.UUID
	parent         int
	restoredFrom   *int
	spec           *spec.Dashboard
	canonical      []byte
	summary        string
	author         Author
	requestID      pgtype.UUID
	starter        bool
	answerOf       pgtype.UUID
	copyOf         placement.Copied
	origin         origin.Origin
	unverified     Unverified
	folder         folders.Folder
	mergedProposal pgtype.UUID
	replaced       int
	terms          *queryterms.Terms
	before         func(ctx context.Context, q *dbsqlc.Queries) (stayedPut bool, err error)
	inTx           func(q *dbsqlc.Queries, dash Dashboard, ver Version) error
}

type store struct {
	db    *db.DB
	guard *placement.Guard
}

func (st store) place(ctx context.Context, q *dbsqlc.Queries, folderID pgtype.UUID, in newVersion) error {
	if err := st.guard.Save(ctx, q, folders.ContentDashboard, folderID, queryproxy.DatasourceRefs(in.spec)); err != nil {
		return err
	}
	return placement.Answer(ctx, q, in.contentRun(), folderID)
}

func (in newVersion) contentRun() pgtype.UUID {
	if in.requestID.Valid {
		return in.requestID
	}
	return in.answerOf
}

func (st store) create(ctx context.Context, in newVersion) (Dashboard, Version, error) {
	return st.createWith(ctx, in, in.inTx)
}

func (st store) createWith(ctx context.Context, in newVersion, inTx func(q *dbsqlc.Queries, dash Dashboard, ver Version) error) (Dashboard, Version, error) {
	var dash Dashboard
	var ver Version
	in = st.indexed(ctx, in)
	err := st.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		if dash, ver, err = st.createIn(ctx, q, in); err != nil {
			return err
		}
		if inTx == nil {
			return nil
		}
		return inTx(q, dash, ver)
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == requestVersionConstraint {
		return Dashboard{}, Version{}, errRequestSaved
	}
	if isFolderGone(err) {
		return Dashboard{}, Version{}, ErrFolderNotFound
	}
	return dash, ver, err
}

func (st store) createIn(ctx context.Context, q *dbsqlc.Queries, in newVersion) (Dashboard, Version, error) {
	authorID, err := db.ParseUUID(in.author.ID)
	if err != nil {
		return Dashboard{}, Version{}, fmt.Errorf("author id: %w", err)
	}
	if err := st.place(ctx, q, in.folder.ID, in); err != nil {
		return Dashboard{}, Version{}, err
	}
	copied, err := placement.Copy(ctx, q, in.copyOf, in.folder.ID)
	if err != nil {
		return Dashboard{}, Version{}, err
	}
	originKind, originClient := in.origin.Columns()
	via := viaDirect
	switch {
	case in.starter:
		via = viaStarter
	case in.requestID.Valid:
		via = viaAgent
	}
	row, err := q.CreateDashboard(ctx, dbsqlc.CreateDashboardParams{
		Title:                  in.spec.Title,
		Description:            in.spec.Description,
		Tags:                   tagsOf(in.spec),
		CreatedByKind:          in.author.Kind,
		CreatedByID:            authorID,
		CreatedByName:          in.author.Name,
		CreatedByEmail:         pgtype.Text{String: in.author.Email, Valid: in.author.Email != ""},
		CreatedOrigin:          originKind,
		CreatedOriginClient:    originClient,
		CreatedVia:             via,
		CreatedRunID:           in.contentRun(),
		FolderID:               in.folder.ID,
		CopiedRestrictedAnswer: copied,
	})
	if err != nil {
		return Dashboard{}, Version{}, fmt.Errorf("create dashboard: %w", err)
	}
	in.dashboardID = row.ID
	meta, err := insertVersion(ctx, q, in, 1)
	if err != nil {
		return Dashboard{}, Version{}, err
	}
	dash, ver := dashboardFromRow(row, in.author), Version{VersionMeta: meta, Spec: in.spec, Unverified: in.unverified}
	dash.Folder = in.folder
	return dash, ver, nil
}

func isFolderGone(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation && pgErr.ConstraintName == dashboardFolderFK
}

func (st store) move(ctx context.Context, id, from, to pgtype.UUID, by actor.Actor) error {
	return st.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		return st.moveIn(ctx, q, id, from, to, by)
	})
}

func (st store) moveIn(ctx context.Context, q *dbsqlc.Queries, id, from, to pgtype.UUID, by actor.Actor) error {
	if err := placement.RunWrite(ctx, q, by, to); err != nil {
		return err
	}
	if err := st.guard.MoveDashboard(ctx, q, id, to); err != nil {
		return err
	}
	moved, err := q.MoveDashboard(ctx, dbsqlc.MoveDashboardParams{ID: id, FolderID: to, FromFolderID: from})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if _, err := q.DashboardFolder(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return fmt.Errorf("read dashboard folder: %w", err)
		}
		return errFolderMoved
	case isFolderGone(err):
		return ErrFolderNotFound
	case err != nil:
		return fmt.Errorf("move dashboard: %w", err)
	}
	if err := activity.Move(ctx, q, activity.OnDashboard(id), to); err != nil {
		return err
	}
	entry := activity.Entry{
		Type:     activity.TypeDashboardMoved,
		TargetID: id,
		Owner:    activity.OnDashboard(id),
		Actor:    by,
		Data:     movedActivityFields{Title: moved.Title, FromFolderID: from.String(), ToFolderID: to.String()},
	}
	ev := movedEvent(id, Author{Kind: string(by.Kind), ID: by.ID, Name: by.Name})
	_, err = activity.Append(ctx, q, entry, &ev)
	return err
}

type movedActivityFields struct {
	Title        string `json:"title"`
	FromFolderID string `json:"from_folder_id"`
	ToFolderID   string `json:"to_folder_id"`
}

func movedEvent(dashboardID pgtype.UUID, by Author) events.Event {
	return events.Event{
		Type:        events.TypeDashboardMoved,
		DashboardID: dashboardID.String(),
		Author:      events.NewAuthor(by.Kind, by.ID, by.Name),
	}
}

func deletedEvent(dashboardID pgtype.UUID, by Author) events.Event {
	return events.Event{
		Type:        events.TypeDashboardDeleted,
		DashboardID: dashboardID.String(),
		Author:      events.NewAuthor(by.Kind, by.ID, by.Name),
	}
}

func (st store) delete(ctx context.Context, id pgtype.UUID, by actor.Actor) error {
	cols, err := by.Columns()
	if err != nil {
		return err
	}
	return st.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		title, err := q.LockDashboardForDelete(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock dashboard: %w", err)
		}
		ev := deletedEvent(id, Author{Kind: string(by.Kind), ID: by.ID, Name: by.Name})
		entry := activity.Entry{
			Type:     activity.TypeDashboardDeleted,
			TargetID: id,
			Owner:    activity.OnDashboard(id),
			Actor:    by,
			Data:     deletedActivityFields{Title: title},
		}
		if _, err := activity.Append(ctx, q, entry, &ev); err != nil {
			return err
		}
		n, err := q.TrashDashboard(ctx, dbsqlc.TrashDashboardParams{ID: id, DeletedByKind: cols.Kind, DeletedByID: cols.ID, DeletedByName: cols.Name})
		if err != nil {
			return fmt.Errorf("move the dashboard to the trash: %w", err)
		}
		if n == 0 {
			return ErrBeingCreated
		}
		if err := q.DeleteDashboardDrafts(ctx, id); err != nil {
			return fmt.Errorf("delete the build drafts of the dashboard: %w", err)
		}
		return nil
	})
}

func (st store) undelete(ctx context.Context, id pgtype.UUID, by actor.Actor) error {
	return st.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		title, err := q.LockTrashedDashboard(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock the trashed dashboard: %w", err)
		}
		if _, err := q.RestoreDashboard(ctx, id); err != nil {
			return fmt.Errorf("restore the dashboard from the trash: %w", err)
		}
		_, err = activity.Append(ctx, q, activity.Entry{
			Type:     activity.TypeDashboardUndeleted,
			TargetID: id,
			Owner:    activity.OnDashboard(id),
			Actor:    by,
			Data:     deletedActivityFields{Title: title},
		}, nil)
		return err
	})
}

func (st store) purge(ctx context.Context, id pgtype.UUID) error {
	return st.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := q.LockTrashedDashboard(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return fmt.Errorf("lock the trashed dashboard: %w", err)
		}
		if err := subject.Deleting(ctx, q, subject.Dashboard, id); err != nil {
			return err
		}
		n, err := q.DeleteDashboard(ctx, id)
		if err != nil {
			return fmt.Errorf("delete dashboard: %w", err)
		}
		if n == 0 {
			return ErrBeingCreated
		}
		return nil
	})
}

func (st store) expiredTrash(ctx context.Context, cutoff time.Time, limit int32) ([]pgtype.UUID, error) {
	ids, err := st.db.Queries().ExpiredTrashedDashboards(ctx, dbsqlc.ExpiredTrashedDashboardsParams{Cutoff: pgtype.Timestamptz{Time: cutoff, Valid: true}, RowLimit: limit})
	if err != nil {
		return nil, fmt.Errorf("list expired trashed dashboards: %w", err)
	}
	return ids, nil
}

type deletedActivityFields struct {
	Title string `json:"title"`
}

func (st store) addVersion(ctx context.Context, in newVersion) (Dashboard, Version, error) {
	return st.addVersionWith(ctx, in, nil)
}

func (st store) addVersionWith(ctx context.Context, in newVersion, inTx func(q *dbsqlc.Queries, dash Dashboard, ver Version) error) (Dashboard, Version, error) {
	var dash Dashboard
	var ver Version
	in = st.indexed(ctx, in)
	err := st.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		stayedPut := false
		if in.before != nil {
			var err error
			if stayedPut, err = in.before(ctx, q); err != nil {
				return err
			}
		}
		row, err := q.BumpDashboardVersion(ctx, dbsqlc.BumpDashboardVersionParams{
			ID:              in.dashboardID,
			Title:           in.spec.Title,
			Description:     in.spec.Description,
			Tags:            tagsOf(in.spec),
			ExpectedVersion: httpapi.Int32(in.parent),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return errStaleParent
		}
		if err != nil {
			return fmt.Errorf("bump dashboard version: %w", err)
		}
		if !stayedPut {
			if err := st.guard.Save(ctx, q, folders.ContentDashboard, row.FolderID, queryproxy.DatasourceRefs(in.spec)); err != nil {
				return err
			}
		}
		if err := placement.Answer(ctx, q, in.contentRun(), row.FolderID); err != nil {
			return err
		}
		meta, err := insertVersion(ctx, q, in, int(row.LatestVersion))
		if err != nil {
			return err
		}
		dash, ver = dashboardFromRow(row, in.author), Version{VersionMeta: meta, Spec: in.spec, Unverified: in.unverified}
		if inTx == nil {
			return nil
		}
		return inTx(q, dash, ver)
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == requestVersionConstraint {
		return Dashboard{}, Version{}, errRequestSaved
	}
	return dash, ver, err
}

func (st store) savedByRequest(ctx context.Context, requestID, dashboardID pgtype.UUID) (Dashboard, Version, bool, error) {
	row, err := st.db.Queries().GetRunSavedVersion(ctx, dbsqlc.GetRunSavedVersionParams{RunID: requestID, DashboardID: dashboardID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Dashboard{}, Version{}, false, nil
	}
	if err != nil {
		return Dashboard{}, Version{}, false, fmt.Errorf("get version of request: %w", err)
	}
	dash, ver, err := st.version(ctx, row.DashboardID, int(row.Version))
	return dash, ver, err == nil, err
}

func insertVersion(ctx context.Context, q *dbsqlc.Queries, in newVersion, number int) (VersionMeta, error) {
	authorID, err := db.ParseUUID(in.author.ID)
	if err != nil {
		return VersionMeta{}, fmt.Errorf("author id: %w", err)
	}
	originKind, originClient := in.origin.Columns()
	params := dbsqlc.InsertDashboardVersionParams{
		DashboardID:      in.dashboardID,
		Version:          httpapi.Int32(number),
		Spec:             in.canonical,
		Summary:          in.summary,
		AuthorKind:       in.author.Kind,
		AuthorID:         authorID,
		AuthorName:       in.author.Name,
		AuthorEmail:      pgtype.Text{String: in.author.Email, Valid: in.author.Email != ""},
		RunID:            in.requestID,
		Origin:           originKind,
		OriginClient:     originClient,
		MergedProposalID: in.mergedProposal,
	}
	if !in.unverified.Empty() {
		params.Unverified, err = json.Marshal(in.unverified)
		if err != nil {
			return VersionMeta{}, fmt.Errorf("marshal unverified: %w", err)
		}
	}
	if number > 1 {
		params.ParentVersion = pgtype.Int4{Int32: httpapi.Int32(in.parent), Valid: true}
	}
	if in.restoredFrom != nil {
		params.RestoredFrom = pgtype.Int4{Int32: httpapi.Int32(*in.restoredFrom), Valid: true}
	}
	row, err := q.InsertDashboardVersion(ctx, params)
	if err != nil {
		return VersionMeta{}, fmt.Errorf("insert dashboard version: %w", err)
	}
	if in.terms == nil {
		return VersionMeta{}, errors.New("new version without query terms")
	}
	if err := termsindex.Write(ctx, q, termsindex.Subject{Dashboard: in.dashboardID}, number, *in.terms); err != nil {
		return VersionMeta{}, err
	}
	meta := metaFromRow(row.Version, row.ParentVersion, row.RestoredFrom, row.Summary, authorFromRow(row.AuthorKind, row.AuthorID, row.AuthorName, row.AuthorEmail), row.CreatedAt, row.Origin, row.OriginClient, row.RunID, row.MergedProposalID)
	ev := versionEvent(in.dashboardID, meta)
	entry := activity.Entry{
		Type:     versionActivityType(meta),
		TargetID: in.dashboardID,
		Owner:    activity.OnDashboard(in.dashboardID),
		Actor:    versionActor(meta),
		Data:     versionActivityData(in.spec.Title, meta, in.replaced),
	}
	if _, err := activity.Append(ctx, q, entry, &ev); err != nil {
		return VersionMeta{}, err
	}
	return meta, nil
}

func versionActivityType(meta VersionMeta) string {
	switch {
	case meta.RestoredFrom != nil:
		return activity.TypeDashboardRestored
	case meta.Number == 1:
		return activity.TypeDashboardCreated
	default:
		return activity.TypeDashboardVersionCreated
	}
}

type versionActivityFields struct {
	Version         int    `json:"version"`
	ParentVersion   *int   `json:"parent_version,omitempty"`
	RestoredFrom    *int   `json:"restored_from,omitempty"`
	ReplacedVersion int    `json:"replaced_version,omitempty"`
	Title           string `json:"title"`
	Summary         string `json:"summary"`
}

func versionActivityData(title string, meta VersionMeta, replaced int) versionActivityFields {
	return versionActivityFields{
		Version:         meta.Number,
		ParentVersion:   meta.ParentVersion,
		RestoredFrom:    meta.RestoredFrom,
		ReplacedVersion: replaced,
		Title:           title,
		Summary:         meta.Summary,
	}
}

func versionEvent(dashboardID pgtype.UUID, meta VersionMeta) events.Event {
	return events.Event{
		Type:          events.TypeVersionCreated,
		DashboardID:   dashboardID.String(),
		Version:       meta.Number,
		ParentVersion: meta.ParentVersion,
		RestoredFrom:  meta.RestoredFrom,
		Summary:       meta.Summary,
		Author:        events.NewAuthor(meta.Author.Kind, meta.Author.ID, meta.Author.Name),
		CreatedAt:     httpapi.FormatTime(meta.CreatedAt),
	}
}

func (st store) latestVersion(ctx context.Context, id pgtype.UUID) (int, error) {
	n, err := st.db.Queries().GetDashboardLatestVersion(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("get latest version: %w", err)
	}
	return int(n), nil
}

func (st store) latest(ctx context.Context, id pgtype.UUID) (Dashboard, Version, error) {
	row, err := st.db.Queries().GetDashboard(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Dashboard{}, Version{}, ErrNotFound
	}
	if err != nil {
		return Dashboard{}, Version{}, fmt.Errorf("get dashboard: %w", err)
	}
	v := row.DashboardVersion
	dash := dashboardFromRow(row.Dashboard, authorFromRow(v.AuthorKind, v.AuthorID, v.AuthorName, v.AuthorEmail))
	dash.Folder = folderOf(row.Dashboard.FolderID, row.FolderTitle, row.FolderGeneral, row.FolderPersonal)
	ver, err := versionFromRow(v)
	return dash, ver, err
}

func (st store) version(ctx context.Context, id pgtype.UUID, number int) (Dashboard, Version, error) {
	row, err := st.db.Queries().GetDashboardVersion(ctx, dbsqlc.GetDashboardVersionParams{ID: id, Version: httpapi.Int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Dashboard{}, Version{}, ErrNotFound
	}
	if err != nil {
		return Dashboard{}, Version{}, fmt.Errorf("get dashboard version: %w", err)
	}
	dash := dashboardFromRow(row.Dashboard, authorFromRow(row.UpdatedByKind, row.UpdatedByID, row.UpdatedByName, row.UpdatedByEmail))
	dash.Folder = folderOf(row.Dashboard.FolderID, row.FolderTitle, row.FolderGeneral, row.FolderPersonal)
	ver, err := versionFromRow(row.DashboardVersion)
	return dash, ver, err
}

func (st store) versionWithoutSpec(ctx context.Context, id pgtype.UUID, number int) (Dashboard, Version, error) {
	row, err := st.db.Queries().GetDashboardVersionWithoutSpec(ctx, dbsqlc.GetDashboardVersionWithoutSpecParams{ID: id, Version: httpapi.Int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Dashboard{}, Version{}, ErrNotFound
	}
	if err != nil {
		return Dashboard{}, Version{}, fmt.Errorf("get dashboard version without its spec: %w", err)
	}
	dash := dashboardFromRow(row.Dashboard, authorFromRow(row.UpdatedByKind, row.UpdatedByID, row.UpdatedByName, row.UpdatedByEmail))
	dash.Folder = folderOf(row.Dashboard.FolderID, row.FolderTitle, row.FolderGeneral, row.FolderPersonal)
	meta := metaFromRow(row.Version, row.ParentVersion, row.RestoredFrom, row.Summary, authorFromRow(row.AuthorKind, row.AuthorID, row.AuthorName, row.AuthorEmail), row.CreatedAt, row.Origin, row.OriginClient, row.RunID, row.MergedProposalID)
	unverified, err := decodeUnverified(row.Unverified)
	return dash, Version{VersionMeta: meta, Unverified: unverified}, err
}

func (st store) specBytes(ctx context.Context, id pgtype.UUID, number int) ([]byte, error) {
	raw, err := st.db.Queries().GetDashboardVersionSpec(ctx, dbsqlc.GetDashboardVersionSpecParams{ID: id, Version: httpapi.Int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get version spec: %w", err)
	}
	return raw, nil
}

func (st store) unverified(ctx context.Context, id pgtype.UUID, number int) (Unverified, error) {
	raw, err := st.db.Queries().GetDashboardVersionUnverified(ctx, dbsqlc.GetDashboardVersionUnverifiedParams{ID: id, Version: httpapi.Int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Unverified{}, ErrNotFound
	}
	if err != nil {
		return Unverified{}, fmt.Errorf("get version unverified: %w", err)
	}
	return decodeUnverified(raw)
}

func (st store) list(ctx context.Context, after *httpapi.TimeCursor, limit, offset int, f dbsqlc.CountDashboardsParams) ([]ListItem, error) {
	params := dbsqlc.ListDashboardsParams{
		Folders:        f.Folders,
		Folder:         f.Folder,
		CreatorKind:    f.CreatorKind,
		CreatorID:      f.CreatorID,
		OnlyAgent:      f.OnlyAgent,
		OnlyMcp:        f.OnlyMcp,
		McpClient:      f.McpClient,
		Datasource:     f.Datasource,
		Q:              f.Q,
		Tags:           f.Tags,
		Problem:        f.Problem,
		RepairPrefix:   f.RepairPrefix,
		UnopenedBefore: f.UnopenedBefore,
		ViewsSince:     viewsSince(),
		RowLimit:       httpapi.Int32(limit),
		RowOffset:      httpapi.Int32(offset),
	}
	if after != nil {
		params.CursorUpdatedAt = pgtype.Timestamptz{Time: after.Time, Valid: true}
		params.CursorID = after.ID
	}
	rows, err := st.db.Queries().ListDashboards(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list dashboards: %w", err)
	}
	return listItemsOf(rows), nil
}

func (st store) listByFolder(ctx context.Context, ownFolder pgtype.UUID, after *folderCursor, limit, offset int, f dbsqlc.CountDashboardsParams) ([]ListItem, error) {
	params := dbsqlc.ListDashboardsByFolderParams{
		OwnFolder:      ownFolder,
		Folders:        f.Folders,
		Folder:         f.Folder,
		CreatorKind:    f.CreatorKind,
		CreatorID:      f.CreatorID,
		OnlyAgent:      f.OnlyAgent,
		OnlyMcp:        f.OnlyMcp,
		McpClient:      f.McpClient,
		Datasource:     f.Datasource,
		Q:              f.Q,
		Tags:           f.Tags,
		Problem:        f.Problem,
		RepairPrefix:   f.RepairPrefix,
		UnopenedBefore: f.UnopenedBefore,
		ViewsSince:     viewsSince(),
		RowLimit:       httpapi.Int32(limit),
		RowOffset:      httpapi.Int32(offset),
	}
	if after != nil {
		params.CFolder = after.FolderID
		params.CPersonal = pgtype.Bool{Bool: after.Personal, Valid: true}
		params.COwn = pgtype.Bool{Bool: after.Own, Valid: true}
		params.CGeneral = pgtype.Bool{Bool: after.General, Valid: true}
		params.CTitle = pgtype.Text{String: after.Title, Valid: true}
		params.CUpdatedAt = pgtype.Timestamptz{Time: after.UpdatedAt, Valid: true}
		params.CID = after.ID
	}
	rows, err := st.db.Queries().ListDashboardsByFolder(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list dashboards by folder: %w", err)
	}
	same := make([]dbsqlc.ListDashboardsRow, len(rows))
	for i, r := range rows {
		same[i] = dbsqlc.ListDashboardsRow(r)
	}
	items := listItemsOf(same)
	for i := range items {
		items[i].folderOwn = ownFolder.Valid && items[i].Folder.ID == ownFolder
	}
	return items, nil
}

func (st store) listByViews(ctx context.Context, after *viewsCursor, limit, offset int, f dbsqlc.CountDashboardsParams) ([]ListItem, error) {
	params := dbsqlc.ListDashboardsByViewsParams{
		Folders:        f.Folders,
		Folder:         f.Folder,
		CreatorKind:    f.CreatorKind,
		CreatorID:      f.CreatorID,
		OnlyAgent:      f.OnlyAgent,
		OnlyMcp:        f.OnlyMcp,
		McpClient:      f.McpClient,
		Datasource:     f.Datasource,
		Q:              f.Q,
		Tags:           f.Tags,
		Problem:        f.Problem,
		RepairPrefix:   f.RepairPrefix,
		UnopenedBefore: f.UnopenedBefore,
		ViewsSince:     viewsSince(),
		RowLimit:       httpapi.Int32(limit),
		RowOffset:      httpapi.Int32(offset),
	}
	if after != nil {
		params.CursorViews = pgtype.Int4{Int32: after.Views, Valid: true}
		params.CursorUpdatedAt = pgtype.Timestamptz{Time: after.UpdatedAt, Valid: true}
		params.CursorID = after.ID
	}
	rows, err := st.db.Queries().ListDashboardsByViews(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list dashboards by views: %w", err)
	}
	same := make([]dbsqlc.ListDashboardsRow, len(rows))
	for i, r := range rows {
		same[i] = dbsqlc.ListDashboardsRow(r)
	}
	return listItemsOf(same), nil
}

func (st store) listByName(ctx context.Context, after *nameCursor, limit, offset int, f dbsqlc.CountDashboardsParams) ([]ListItem, error) {
	params := dbsqlc.ListDashboardsByNameParams{
		Folders:        f.Folders,
		Folder:         f.Folder,
		CreatorKind:    f.CreatorKind,
		CreatorID:      f.CreatorID,
		OnlyAgent:      f.OnlyAgent,
		OnlyMcp:        f.OnlyMcp,
		McpClient:      f.McpClient,
		Datasource:     f.Datasource,
		Q:              f.Q,
		Tags:           f.Tags,
		Problem:        f.Problem,
		RepairPrefix:   f.RepairPrefix,
		UnopenedBefore: f.UnopenedBefore,
		ViewsSince:     viewsSince(),
		RowLimit:       httpapi.Int32(limit),
		RowOffset:      httpapi.Int32(offset),
	}
	if after != nil {
		params.CursorTitle = pgtype.Text{String: after.Title, Valid: true}
		params.CursorID = after.ID
	}
	rows, err := st.db.Queries().ListDashboardsByName(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list dashboards by name: %w", err)
	}
	same := make([]dbsqlc.ListDashboardsRow, len(rows))
	for i, r := range rows {
		same[i] = dbsqlc.ListDashboardsRow(r)
	}
	return listItemsOf(same), nil
}

func viewsSince() pgtype.Date {
	return pgtype.Date{Time: healthrule.ViewsSince(time.Now()), Valid: true}
}

func listItemsOf(rows []dbsqlc.ListDashboardsRow) []ListItem {
	items := make([]ListItem, 0, len(rows))
	for _, r := range rows {
		uids := r.DatasourceUids
		if uids == nil {
			uids = []string{}
		}
		dash := dashboardFromRow(r.Dashboard, authorFromRow(r.UpdatedByKind, r.UpdatedByID, r.UpdatedByName, r.UpdatedByEmail))
		dash.Folder = folderOf(r.Dashboard.FolderID, r.FolderTitle, r.FolderGeneral, r.FolderPersonal)
		items = append(items, ListItem{
			Dashboard:      dash,
			Description:    r.Dashboard.Description,
			DatasourceUIDs: uids,
			OpenComments:   int(r.OpenCommentCount),
			ViewCount:      int(r.ViewCount),
			sortTitle:      r.FolderSortTitle,
			titleSort:      r.TitleSort,
		})
	}
	return items
}

func (st store) managersAmong(ctx context.Context, ids []string) (map[string]folders.DashboardAccess, error) {
	parsed := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		uuid, err := db.ParseUUID(id)
		if err != nil {
			return nil, fmt.Errorf("parse dashboard id %q: %w", id, err)
		}
		parsed = append(parsed, uuid)
	}
	rows, err := st.db.Queries().DashboardManagersAmong(ctx, parsed)
	if err != nil {
		return nil, fmt.Errorf("find what manages the dashboards: %w", err)
	}
	found := make(map[string]folders.DashboardAccess, len(rows))
	for _, row := range rows {
		found[row.ID.String()] = folders.DashboardAccess{DashboardID: row.ID, Provisioned: row.Provisioned, FromFile: row.FromFile, Applied: row.Applied}
	}
	return found, nil
}

func folderOf(id pgtype.UUID, title string, general, personal bool) folders.Folder {
	return folders.Folder{ID: id, Title: title, General: general, Personal: personal}
}

func (st store) count(ctx context.Context, f dbsqlc.CountDashboardsParams) (int, error) {
	n, err := st.db.Queries().CountDashboards(ctx, f)
	if err != nil {
		return 0, fmt.Errorf("count dashboards: %w", err)
	}
	return int(n), nil
}

func filterOf(p ListParams, visible []pgtype.UUID) (dbsqlc.CountDashboardsParams, error) {
	f := dbsqlc.CountDashboardsParams{
		Folders:        visible,
		Folder:         p.Folder,
		OnlyAgent:      p.MadeBy.AgentOnly,
		OnlyMcp:        p.MadeBy.MCPOnly,
		McpClient:      optionalText(p.MadeBy.MCPClient),
		Datasource:     optionalText(p.Datasource),
		Q:              optionalText(p.Query),
		Tags:           p.Tags,
		Problem:        optionalText(p.Problem),
		RepairPrefix:   repairprompt.Prefix,
		UnopenedBefore: pgtype.Timestamptz{Time: healthrule.UnopenedBefore(time.Now()), Valid: true},
	}
	if p.MadeBy.CreatorKind != "" {
		id, err := db.ParseUUID(p.MadeBy.CreatorID)
		if err != nil {
			return f, fmt.Errorf("creator id: %w", err)
		}
		f.CreatorKind = pgtype.Text{String: p.MadeBy.CreatorKind, Valid: true}
		f.CreatorID = id
	}
	return f, nil
}

func optionalText(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}

func (st store) countVersions(ctx context.Context, id pgtype.UUID) (int, error) {
	n, err := st.db.Queries().CountDashboardVersions(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("count dashboard versions: %w", err)
	}
	return int(n), nil
}

func (st store) listVersions(ctx context.Context, id pgtype.UUID, before, limit, offset int) ([]VersionMeta, error) {
	params := dbsqlc.ListDashboardVersionsParams{ID: id, RowLimit: httpapi.Int32(limit), RowOffset: httpapi.Int32(offset)}
	if before > 0 {
		params.Before = pgtype.Int4{Int32: httpapi.Int32(before), Valid: true}
	}
	rows, err := st.db.Queries().ListDashboardVersions(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list dashboard versions: %w", err)
	}
	items := make([]VersionMeta, 0, len(rows))
	for _, r := range rows {
		items = append(items, metaFromRow(r.Version, r.ParentVersion, r.RestoredFrom, r.Summary, authorFromRow(r.AuthorKind, r.AuthorID, r.AuthorName, r.AuthorEmail), r.CreatedAt, r.Origin, r.OriginClient, r.RunID, r.MergedProposalID))
	}
	return items, nil
}

func dashboardFromRow(row dbsqlc.Dashboard, updatedBy Author) Dashboard {
	tags := row.Tags
	if tags == nil {
		tags = []string{}
	}
	return Dashboard{
		ID:            row.ID.String(),
		Title:         row.Title,
		Tags:          tags,
		Folder:        folders.Folder{ID: row.FolderID},
		LatestVersion: int(row.LatestVersion),
		CreatedAt:     row.CreatedAt.Time.UTC(),
		UpdatedAt:     row.UpdatedAt.Time.UTC(),
		UpdatedBy:     updatedBy,
		Creator: Creator{
			Author:       authorFromRow(row.CreatedByKind, row.CreatedByID, row.CreatedByName, row.CreatedByEmail),
			Origin:       row.CreatedOrigin.String,
			OriginClient: row.CreatedOriginClient.String,
			Via:          creatorVia(row.CreatedVia),
			RunID:        row.CreatedRunID.String(),
		},
	}
}

func creatorVia(createdVia string) string {
	if createdVia == viaStarter {
		return viaDirect
	}
	return createdVia
}

func versionFromRow(row dbsqlc.DashboardVersion) (Version, error) {
	d, err := decodeSpec(row.Spec)
	if err != nil {
		return Version{}, err
	}
	meta := metaFromRow(row.Version, row.ParentVersion, row.RestoredFrom, row.Summary, authorFromRow(row.AuthorKind, row.AuthorID, row.AuthorName, row.AuthorEmail), row.CreatedAt, row.Origin, row.OriginClient, row.RunID, row.MergedProposalID)
	unverified, err := decodeUnverified(row.Unverified)
	if err != nil {
		return Version{}, err
	}
	return Version{VersionMeta: meta, Spec: d, Unverified: unverified}, nil
}

func decodeUnverified(raw []byte) (Unverified, error) {
	var u Unverified
	if raw == nil {
		return u, nil
	}
	if err := json.Unmarshal(raw, &u); err != nil {
		return Unverified{}, fmt.Errorf("decode stored unverified: %w", err)
	}
	return u, nil
}

func metaFromRow(number int32, parent, restored pgtype.Int4, summary string, author Author, createdAt pgtype.Timestamptz, originKind, originClient pgtype.Text, agentRequestID, mergedProposalID pgtype.UUID) VersionMeta {
	return VersionMeta{
		Number:         int(number),
		ParentVersion:  optionalInt(parent),
		RestoredFrom:   optionalInt(restored),
		Summary:        summary,
		Author:         author,
		CreatedAt:      createdAt.Time.UTC(),
		Origin:         originKind.String,
		OriginClient:   originClient.String,
		AgentRequestID: agentRequestID.String(),

		MergedProposalID: mergedProposalID.String(),
	}
}

func authorFromRow(kind string, id pgtype.UUID, name string, email pgtype.Text) Author {
	return Author{Kind: kind, ID: id.String(), Name: name, Email: email.String}
}

func optionalInt(v pgtype.Int4) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int32)
	return &n
}

func tagsOf(d *spec.Dashboard) []string {
	if d.Tags == nil {
		return []string{}
	}
	return d.Tags
}

func decodeSpec(raw []byte) (*spec.Dashboard, error) {
	var d spec.Dashboard
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("decode stored spec: %w", err)
	}
	return &d, nil
}
