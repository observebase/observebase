package activity

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/actor"
)

const (
	TypeDashboardCreated        = "dashboard.created"
	TypeDashboardVersionCreated = "dashboard.version_created"
	TypeDashboardRestored       = "dashboard.restored"
	TypeDashboardMoved          = "dashboard.moved"
	TypeDashboardDeleted        = "dashboard.deleted"
	TypeDashboardUndeleted      = "dashboard.undeleted"

	TypeFolderCreated = "folder.created"
	TypeFolderRenamed = "folder.renamed"

	TypeHomeDashboardSet     = "home_dashboard.set"
	TypeHomeDashboardCleared = "home_dashboard.cleared"

	TypeAnnotationCreated = "annotation.created"
	TypeAnnotationUpdated = "annotation.updated"
	TypeAnnotationDeleted = "annotation.deleted"

	TypeFindingCreated = "finding.created"

	TypeAlertOpened          = "alert.opened"
	TypeAlertResolved        = "alert.resolved"
	TypeAlertVerdictGiven    = "alert.verdict_given"
	TypeAlertRecoveryChecked = "alert.recovery_checked"

	TypeActionRequestOpened        = "action_request.opened"
	TypeActionRequestApproved      = "action_request.approved"
	TypeActionRequestApprovalAdded = "action_request.approval_added"
	TypeActionRequestRejected      = "action_request.rejected"
	TypeActionRequestExpired       = "action_request.expired"
	TypeActionRequestSucceeded     = "action_request.succeeded"
	TypeActionRequestFailed        = "action_request.failed"
	TypeActionRequestUnknown       = "action_request.unknown"

	TypeSavedSearchCreated = "saved_search.created"
	TypeSavedSearchUpdated = "saved_search.updated"
	TypeSavedSearchMoved   = "saved_search.moved"
	TypeSavedSearchDeleted = "saved_search.deleted"

	TypeServiceCreated = "service.created"
	TypeServiceUpdated = "service.updated"
	TypeServiceDeleted = "service.deleted"

	TypeObservationCreated         = "observation.created"
	TypeObservationUpdated         = "observation.updated"
	TypeObservationMoved           = "observation.moved"
	TypeObservationDeleted         = "observation.deleted"
	TypeObservationUndeleted       = "observation.undeleted"
	TypeObservationResolved        = "observation.resolved"
	TypeObservationReopened        = "observation.reopened"
	TypeObservationPublished       = "observation.published"
	TypeObservationRCAWithdrawn    = "observation.rca_withdrawn"
	TypeObservationRCAUndeleted    = "observation.rca_undeleted"
	TypeObservationBlockAdded      = "observation.block_added"
	TypeObservationBlockUpdated    = "observation.block_updated"
	TypeObservationBlockKept       = "observation.block_kept"
	TypeObservationBlockDiscarded  = "observation.block_discarded"
	TypeObservationBlockRemoved    = "observation.block_removed"
	TypeObservationVersionRestored = "observation.version_restored"
	TypeObservationChangeSuggested = "observation.change_suggested"
	TypeObservationChangeRejected  = "observation.change_rejected"
	TypeObservationChangeWithdrawn = "observation.change_withdrawn"
	TypeObservationFollowUp        = "observation.follow_up_changed"

	TypeProposalOpened    = "proposal.opened"
	TypeProposalUpdated   = "proposal.updated"
	TypeProposalMerged    = "proposal.merged"
	TypeProposalDiscarded = "proposal.discarded"

	TypeKnowledgeCreated = "knowledge.created"
	TypeKnowledgeUpdated = "knowledge.updated"
	TypeKnowledgeDeleted = "knowledge.deleted"

	TypeThreadOpened    = "thread.opened"
	TypeThreadReplied   = "thread.replied"
	TypeThreadEdited    = "thread.edited"
	TypeThreadDeleted   = "thread.deleted"
	TypeThreadResolved  = "thread.resolved"
	TypeThreadReopened  = "thread.reopened"
	TypeThreadMentioned = "thread.mentioned"

	TypeRunQueued    = "run.queued"
	TypeRunStarted   = "run.started"
	TypeRunSucceeded = "run.succeeded"
	TypeRunFailed    = "run.failed"
	TypeRunCanceled  = "run.canceled"

	TypeRunCanceling      = "run.canceling"
	TypeRunReleased       = "run.released"
	TypeRunKept           = "run.kept"
	TypeRunInputRequested = "run.input_requested"

	TypePublicLinkCreated = "public_link.created"
	TypePublicLinkUpdated = "public_link.updated"
	TypePublicLinkRevoked = "public_link.revoked"

	TypeAccessRequestOpened  = "access_request.opened"
	TypeAccessRequestGranted = "access_request.granted"

	TypeDatasourceAccessRequested = "datasource_access.requested"
	TypeDatasourceAccessGranted   = "datasource_access.granted"
	TypeDatasourceAccessDeclined  = "datasource_access.declined"
	TypeDatasourceAccessCanceled  = "datasource_access.canceled"

	TypeCustomAgentCreated     = "custom_agent.created"
	TypeCustomAgentUpdated     = "custom_agent.updated"
	TypeCustomAgentPaused      = "custom_agent.paused"
	TypeCustomAgentResumed     = "custom_agent.resumed"
	TypeCustomAgentWoke        = "custom_agent.woke"
	TypeCustomAgentWakeRefused = "custom_agent.wake_refused"
	TypeCustomAgentFound       = "custom_agent.found"

	TypeUserRoleChanged           = "user.role_changed"
	TypeUserSignedOutEverywhere   = "user.signed_out_everywhere"
	TypeUserInvited               = "user.invited"
	TypeUserInviteUpdated         = "user.invite_updated"
	TypeUserInviteWithdrawn       = "user.invite_withdrawn"
	TypeUserProvisioned           = "user.provisioned"
	TypeUserIdentityChanged       = "user.identity_changed"
	TypeUserDeactivated           = "user.deactivated"
	TypeUserReactivated           = "user.reactivated"
	TypeUserRemoved               = "user.removed"
	TypeServiceAccountCreated     = "service_account.created"
	TypeServiceAccountUpdated     = "service_account.updated"
	TypeServiceAccountDeleted     = "service_account.deleted"
	TypeServiceAccountKeyCreated  = "service_account.key_created"
	TypeServiceAccountKeyUpdated  = "service_account.key_updated"
	TypeServiceAccountKeyRevoked  = "service_account.key_revoked"
	TypeWebhookCreated            = "webhook.created"
	TypeWebhookUpdated            = "webhook.updated"
	TypeWebhookSecretRotated      = "webhook.secret_rotated"
	TypeWebhookDeleted            = "webhook.deleted"
	TypeMCPClientConnected        = "mcp_client.connected"
	TypeMCPClientDisconnected     = "mcp_client.disconnected"
	TypeOutboundDomainAdded       = "outbound_domain.added"
	TypeOutboundDomainRemoved     = "outbound_domain.removed"
	TypeGrafanaConnectionCreated  = "grafana_connection.created"
	TypeGrafanaConnectionUpdated  = "grafana_connection.updated"
	TypeGrafanaConnectionDeleted  = "grafana_connection.deleted"
	TypeDatasourceCreated         = "datasource.created"
	TypeDatasourceUpdated         = "datasource.updated"
	TypeDatasourceAudienceChanged = "datasource.audience_changed"
	TypeDatasourceDeleted         = "datasource.deleted"
)

var publicLinkTypes = []string{
	TypePublicLinkCreated,
	TypePublicLinkUpdated,
	TypePublicLinkRevoked,
}

var accessRequestTypes = []string{
	TypeAccessRequestOpened,
	TypeAccessRequestGranted,
}

var datasourceAccessTypes = []string{
	TypeDatasourceAccessRequested,
	TypeDatasourceAccessGranted,
	TypeDatasourceAccessDeclined,
	TypeDatasourceAccessCanceled,
}

var customAgentTypes = []string{
	TypeCustomAgentCreated,
	TypeCustomAgentUpdated,
	TypeCustomAgentPaused,
	TypeCustomAgentResumed,
	TypeCustomAgentWoke,
	TypeCustomAgentWakeRefused,
	TypeCustomAgentFound,
}

var adminTypes = []string{
	TypeUserRoleChanged,
	TypeUserSignedOutEverywhere,
	TypeUserInvited,
	TypeUserInviteUpdated,
	TypeUserInviteWithdrawn,
	TypeUserProvisioned,
	TypeUserIdentityChanged,
	TypeUserDeactivated,
	TypeUserReactivated,
	TypeUserRemoved,
	TypeServiceAccountCreated,
	TypeServiceAccountUpdated,
	TypeServiceAccountDeleted,
	TypeServiceAccountKeyCreated,
	TypeServiceAccountKeyUpdated,
	TypeServiceAccountKeyRevoked,
	TypeWebhookCreated,
	TypeWebhookUpdated,
	TypeWebhookSecretRotated,
	TypeWebhookDeleted,
	TypeMCPClientConnected,
	TypeMCPClientDisconnected,
	TypeOutboundDomainAdded,
	TypeOutboundDomainRemoved,
	TypeGrafanaConnectionCreated,
	TypeGrafanaConnectionUpdated,
	TypeGrafanaConnectionDeleted,
	TypeDatasourceCreated,
	TypeDatasourceUpdated,
	TypeDatasourceAudienceChanged,
	TypeDatasourceDeleted,
}

var workspaceTypes = []string{
	TypeDashboardCreated,
	TypeDashboardVersionCreated,
	TypeDashboardRestored,
	TypeDashboardMoved,
	TypeDashboardDeleted,
	TypeDashboardUndeleted,
	TypeFolderCreated,
	TypeFolderRenamed,
	TypeHomeDashboardSet,
	TypeHomeDashboardCleared,
	TypeAnnotationCreated,
	TypeAnnotationUpdated,
	TypeAnnotationDeleted,
	TypeFindingCreated,
	TypeAlertOpened,
	TypeAlertResolved,
	TypeAlertVerdictGiven,
	TypeAlertRecoveryChecked,
	TypeActionRequestOpened,
	TypeActionRequestApprovalAdded,
	TypeActionRequestApproved,
	TypeActionRequestRejected,
	TypeActionRequestExpired,
	TypeActionRequestSucceeded,
	TypeActionRequestFailed,
	TypeActionRequestUnknown,
	TypeSavedSearchCreated,
	TypeSavedSearchUpdated,
	TypeSavedSearchMoved,
	TypeSavedSearchDeleted,
	TypeServiceCreated,
	TypeServiceUpdated,
	TypeServiceDeleted,
	TypeObservationCreated,
	TypeObservationUpdated,
	TypeObservationMoved,
	TypeObservationDeleted,
	TypeObservationUndeleted,
	TypeObservationResolved,
	TypeObservationReopened,
	TypeObservationPublished,
	TypeObservationRCAWithdrawn,
	TypeObservationRCAUndeleted,
	TypeObservationBlockAdded,
	TypeObservationBlockUpdated,
	TypeObservationBlockKept,
	TypeObservationBlockDiscarded,
	TypeObservationBlockRemoved,
	TypeObservationVersionRestored,
	TypeObservationChangeSuggested,
	TypeObservationChangeRejected,
	TypeObservationChangeWithdrawn,
	TypeObservationFollowUp,
	TypeProposalOpened,
	TypeProposalUpdated,
	TypeProposalMerged,
	TypeProposalDiscarded,
	TypeKnowledgeCreated,
	TypeKnowledgeUpdated,
	TypeKnowledgeDeleted,
	TypeThreadOpened,
	TypeThreadReplied,
	TypeThreadEdited,
	TypeThreadDeleted,
	TypeThreadResolved,
	TypeThreadReopened,
	TypeThreadMentioned,
	TypeRunQueued,
	TypeRunStarted,
	TypeRunSucceeded,
	TypeRunFailed,
	TypeRunCanceled,
	TypeRunCanceling,
	TypeRunReleased,
	TypeRunKept,
	TypeRunInputRequested,
}

var knownTypes = slices.Concat(workspaceTypes, publicLinkTypes, accessRequestTypes, datasourceAccessTypes, customAgentTypes, adminTypes)

func Types() []string { return slices.Clone(knownTypes) }

func IsAdminType(t string) bool { return slices.Contains(adminTypes, t) }

func WakesAgents(t string) bool {
	return Known(t) && !IsAdminType(t) && !strings.HasPrefix(t, "custom_agent.") && !strings.HasPrefix(t, "home_dashboard.") && !strings.HasPrefix(t, "action_request.")
}

func Known(t string) bool { return slices.Contains(knownTypes, t) }

func targetKind(t string) string {
	if t == TypeFindingCreated {
		return "run"
	}
	kind, _, _ := strings.Cut(t, ".")
	return kind
}

type Event struct {
	Seq         int64
	Type        string
	TargetKind  string
	TargetID    string
	DashboardID string
	FolderID    string
	Actor       actor.Actor
	Data        json.RawMessage
	CreatedAt   time.Time
	Position    Position
}

type Position struct {
	xid uint64
	seq int64
}

func At(xid uint64, seq int64) Position { return Position{xid: xid, seq: seq} }

func (p Position) Xid() uint64 { return p.xid }

func (p Position) Seq() int64 { return p.seq }

func later(a, b Position) Position {
	if b.xid > a.xid || (b.xid == a.xid && b.seq > a.seq) {
		return b
	}
	return a
}
