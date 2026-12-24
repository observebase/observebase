package dashboards

import (
	"cmp"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/pkg/spec"
)

type authorJSON struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

type creatorJSON struct {
	Author       authorJSON `json:"author"`
	Origin       *string    `json:"origin"`
	OriginClient *string    `json:"origin_client"`
	Via          string     `json:"via"`
	Actor        actor.JSON `json:"actor"`
}

type dashboardFolderJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	General  bool   `json:"general"`
	Personal bool   `json:"personal"`
}

type dashboardJSON struct {
	ID            string              `json:"id"`
	Title         string              `json:"title"`
	Tags          []string            `json:"tags"`
	LatestVersion int                 `json:"latest_version"`
	CreatedAt     string              `json:"created_at"`
	UpdatedAt     string              `json:"updated_at"`
	UpdatedBy     authorJSON          `json:"updated_by"`
	Creator       creatorJSON         `json:"creator"`
	Folder        dashboardFolderJSON `json:"folder"`
	Permissions   folders.Permissions `json:"permissions"`
	CanDelete     bool                `json:"can_delete"`
	CanAnnotate   bool                `json:"can_annotate"`
	Provisioned   bool                `json:"provisioned"`
	ManagedBy     string              `json:"managed_by"`
}

type dashboardListItemJSON struct {
	ID               string              `json:"id"`
	Title            string              `json:"title"`
	Description      *string             `json:"description"`
	Tags             []string            `json:"tags"`
	LatestVersion    int                 `json:"latest_version"`
	CreatedAt        string              `json:"created_at"`
	UpdatedAt        string              `json:"updated_at"`
	UpdatedBy        authorJSON          `json:"updated_by"`
	Creator          creatorJSON         `json:"creator"`
	DatasourceUIDs   []string            `json:"datasource_uids"`
	OpenCommentCount int                 `json:"open_comment_count"`
	ViewCount        int                 `json:"view_count"`
	Folder           dashboardFolderJSON `json:"folder"`
	Permissions      folders.Permissions `json:"permissions"`
	CanDelete        bool                `json:"can_delete"`
	CanAnnotate      bool                `json:"can_annotate"`
	Provisioned      bool                `json:"provisioned"`
	ManagedBy        string              `json:"managed_by"`
}

type versionMetaJSON struct {
	Version        int        `json:"version"`
	ParentVersion  *int       `json:"parent_version"`
	RestoredFrom   *int       `json:"restored_from"`
	Summary        string     `json:"summary"`
	Author         authorJSON `json:"author"`
	CreatedAt      string     `json:"created_at"`
	Origin         *string    `json:"origin"`
	OriginClient   *string    `json:"origin_client"`
	AgentRequestID *string    `json:"agent_request_id"`
	Actor          actor.JSON `json:"actor"`

	MergedProposalID *string `json:"merged_proposal_id"`
}

type versionJSON struct {
	versionMetaJSON
	Spec       *spec.Dashboard `json:"spec"`
	Unverified Unverified      `json:"unverified"`
}

type DashboardVersionJSON struct {
	Dashboard dashboardJSON `json:"dashboard"`
	Version   versionJSON   `json:"version"`
}

type dashboardViewJSON struct {
	DashboardVersionJSON
	Draft *draftJSON `json:"draft"`
}

type draftJSON struct {
	RunID         string   `json:"run_id"`
	Saves         int      `json:"saves"`
	BaseVersion   int      `json:"base_version"`
	Summary       string   `json:"summary"`
	PanelsChanged []string `json:"panels_changed"`
	CanSave       *string  `json:"can_save"`
}

func newDraftJSON(d *Draft) *draftJSON {
	if d == nil {
		return nil
	}
	out := &draftJSON{RunID: d.RunID.String(), Saves: d.Saves, BaseVersion: d.BaseVersion, Summary: d.Summary, PanelsChanged: d.PanelsChanged}
	if d.CanSave != "" {
		out.CanSave = new(string(d.CanSave))
	}
	return out
}

type dashboardListJSON struct {
	Dashboards []dashboardListItemJSON `json:"dashboards"`
	httpapi.Page
}

type versionListJSON struct {
	Versions []versionMetaJSON `json:"versions"`
	httpapi.Page
}

type diffJSON struct {
	From    int           `json:"from"`
	To      int           `json:"to"`
	Changes []spec.Change `json:"changes"`
}

type conflictJSON struct {
	Error         string `json:"error"`
	Code          string `json:"code"`
	LatestVersion int    `json:"latest_version"`

	Conflicts []spec.Conflict `json:"conflicts,omitempty"`
}

type versionSavedJSON struct {
	DashboardVersionJSON
	MergedFrom *MergedFrom `json:"merged_from,omitempty"`
	Warning    string      `json:"warning,omitempty"`
	Outcome    string      `json:"outcome"`
}

type proposalCreatedJSON struct {
	ProposalID string `json:"proposal_id"`
	Revision   int    `json:"revision"`
	Opened     bool   `json:"opened"`
	Outcome    string `json:"outcome"`
}

func newAuthorJSON(a Author) authorJSON {
	return authorJSON(a)
}

func newDashboardJSON(d Dashboard) dashboardJSON {
	return dashboardJSON{
		ID:            d.ID,
		Title:         d.Title,
		Tags:          d.Tags,
		LatestVersion: d.LatestVersion,
		CreatedAt:     httpapi.FormatTime(d.CreatedAt),
		UpdatedAt:     httpapi.FormatTime(d.UpdatedAt),
		UpdatedBy:     newAuthorJSON(d.UpdatedBy),
		Creator:       newCreatorJSON(d.Creator),
		Folder:        newDashboardFolderJSON(d.Folder),
		Permissions:   folders.PermissionsJSON(d.Abilities),
		CanDelete:     d.MayDelete(),
		CanAnnotate:   d.MayAnnotate(),
		Provisioned:   d.Provisioned,
		ManagedBy:     d.ManagedBy.String(),
	}
}

func newDashboardFolderJSON(f folders.Folder) dashboardFolderJSON {
	return dashboardFolderJSON{ID: f.ID.String(), Title: f.Title, General: f.General, Personal: f.Personal}
}

func newCreatorJSON(c Creator) creatorJSON {
	return creatorJSON{
		Author:       newAuthorJSON(c.Author),
		Origin:       httpapi.OptionalString(c.Origin),
		OriginClient: httpapi.OptionalString(c.OriginClient),
		Via:          c.Via,
		Actor:        creatorActor(c).JSON(),
	}
}

func creatorActor(c Creator) actor.Actor {
	return actor.Actor{
		Kind:   auth.PrincipalKind(c.Author.Kind),
		ID:     c.Author.ID,
		Name:   cmp.Or(c.Author.Name, c.Author.Email),
		Origin: origin.Origin{Kind: origin.Kind(c.Origin), Client: c.OriginClient},
		RunID:  c.RunID,
		Agent:  c.Agent,
	}
}

func versionActor(v VersionMeta) actor.Actor {
	return actor.Actor{
		Kind:   auth.PrincipalKind(v.Author.Kind),
		ID:     v.Author.ID,
		Name:   cmp.Or(v.Author.Name, v.Author.Email),
		Origin: origin.Origin{Kind: origin.Kind(v.Origin), Client: v.OriginClient},
		RunID:  v.AgentRequestID,
		Agent:  v.Agent,
	}
}

func newDashboardListItemJSON(item ListItem) dashboardListItemJSON {
	d := item.Dashboard
	return dashboardListItemJSON{
		ID:               d.ID,
		Title:            d.Title,
		Description:      httpapi.OptionalString(item.Description),
		Tags:             d.Tags,
		LatestVersion:    d.LatestVersion,
		CreatedAt:        httpapi.FormatTime(d.CreatedAt),
		UpdatedAt:        httpapi.FormatTime(d.UpdatedAt),
		UpdatedBy:        newAuthorJSON(d.UpdatedBy),
		Creator:          newCreatorJSON(d.Creator),
		DatasourceUIDs:   item.DatasourceUIDs,
		OpenCommentCount: item.OpenComments,
		ViewCount:        item.ViewCount,
		Folder:           newDashboardFolderJSON(d.Folder),
		Permissions:      folders.PermissionsJSON(d.Abilities),
		CanDelete:        d.MayDelete(),
		CanAnnotate:      d.MayAnnotate(),
		Provisioned:      d.Provisioned,
		ManagedBy:        d.ManagedBy.String(),
	}
}

func newVersionMetaJSON(v VersionMeta) versionMetaJSON {
	return versionMetaJSON{
		Version:        v.Number,
		ParentVersion:  v.ParentVersion,
		RestoredFrom:   v.RestoredFrom,
		Summary:        v.Summary,
		Author:         newAuthorJSON(v.Author),
		CreatedAt:      httpapi.FormatTime(v.CreatedAt),
		Origin:         httpapi.OptionalString(v.Origin),
		OriginClient:   httpapi.OptionalString(v.OriginClient),
		AgentRequestID: httpapi.OptionalString(v.AgentRequestID),
		Actor:          versionActor(v).JSON(),

		MergedProposalID: httpapi.OptionalString(v.MergedProposalID),
	}
}

func editedJSON(d Dashboard, v Version, outcome string) versionSavedJSON {
	return versionSavedJSON{DashboardVersionJSON: NewDashboardVersionJSON(d, v), Warning: d.ManagedBy.EditWarning(), Outcome: outcome}
}

func NewDashboardVersionJSON(d Dashboard, v Version) DashboardVersionJSON {
	return DashboardVersionJSON{
		Dashboard: newDashboardJSON(d),
		Version:   versionJSON{versionMetaJSON: newVersionMetaJSON(v.VersionMeta), Spec: v.Spec, Unverified: v.Unverified.Shown(d.Provisioned).withEmptyLists()},
	}
}
