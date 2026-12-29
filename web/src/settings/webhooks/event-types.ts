import type { components } from "@/api/schema.gen"

export type ActivityType = components["schemas"]["ActivityType"]

export type WakingEventType = components["schemas"]["WakingActivityType"]

const wakingLabels = {
  "dashboard.created": "Dashboard created",
  "dashboard.version_created": "Version saved",
  "dashboard.restored": "Version restored",
  "dashboard.moved": "Dashboard moved",
  "dashboard.deleted": "Dashboard deleted",
  "dashboard.undeleted": "Dashboard restored from the trash",
  "folder.created": "Folder created",
  "folder.renamed": "Folder renamed",
  "annotation.created": "Annotation added",
  "annotation.updated": "Annotation edited",
  "annotation.deleted": "Annotation removed",
  "finding.created": "Finding saved",
  "alert.opened": "Alert opened",
  "alert.resolved": "Alert resolved",
  "alert.verdict_given": "Alert verdict given",
  "alert.recovery_checked": "Alert recovery checked",
  "saved_search.created": "Saved search created",
  "saved_search.updated": "Saved search updated",
  "saved_search.moved": "Saved search moved",
  "saved_search.deleted": "Saved search deleted",
  "service.created": "Service added",
  "service.updated": "Service updated",
  "service.deleted": "Service deleted",
  "observation.created": "Observation created",
  "observation.updated": "Observation updated",
  "observation.moved": "Observation moved",
  "observation.deleted": "Observation deleted",
  "observation.undeleted": "Observation restored from the trash",
  "observation.resolved": "Observation resolved",
  "observation.reopened": "Observation reopened",
  "observation.published": "RCA published",
  "observation.rca_withdrawn": "RCA revision withdrawn",
  "observation.rca_undeleted": "RCA revision restored from the trash",
  "observation.block_added": "Block added",
  "observation.block_updated": "Block updated",
  "observation.block_kept": "Block kept",
  "observation.block_discarded": "Block discarded",
  "observation.block_removed": "Block removed",
  "observation.version_restored": "Earlier version restored",
  "observation.change_suggested": "Change suggested",
  "observation.change_rejected": "Suggested change rejected",
  "observation.change_withdrawn": "Suggested change withdrawn",
  "observation.follow_up_changed": "Follow-up changed",
  "knowledge.created": "Runbook or lesson added",
  "knowledge.updated": "Runbook or lesson changed",
  "knowledge.deleted": "Runbook or lesson deleted",
  "proposal.opened": "Proposal opened",
  "proposal.updated": "Proposal updated",
  "proposal.merged": "Proposal merged",
  "proposal.discarded": "Proposal discarded",
  "thread.opened": "Thread opened",
  "thread.replied": "Thread replied to",
  "thread.edited": "Message edited",
  "thread.deleted": "Message deleted",
  "thread.resolved": "Thread resolved",
  "thread.reopened": "Thread reopened",
  "thread.mentioned": "Mention",
  "run.queued": "Run queued",
  "run.started": "Run started",
  "run.succeeded": "Run succeeded",
  "run.failed": "Run failed",
  "run.canceled": "Run canceled",
  "run.canceling": "Run canceling",
  "run.released": "Run released",
  "run.kept": "Build kept",
  "run.input_requested": "Run waiting for input",
  "public_link.created": "Public link created",
  "public_link.updated": "Public link expiry changed",
  "public_link.revoked": "Public link revoked",
  "access_request.opened": "Comment access requested",
  "access_request.granted": "Comment access granted",
  "datasource_access.requested": "Datasource access requested",
  "datasource_access.granted": "Datasource access granted",
  "datasource_access.declined": "Datasource access declined",
  "datasource_access.canceled": "Datasource access request canceled",
} satisfies Record<WakingEventType, string>

const neverWakingLabels = {
  "action_request.opened": "Action request opened",
  "action_request.approval_added": "Action request got one of its approvals",
  "action_request.approved": "Action request approved",
  "action_request.rejected": "Action request rejected",
  "action_request.expired": "Action request expired",
  "action_request.succeeded": "Action request succeeded",
  "action_request.failed": "Action request failed",
  "action_request.unknown": "Action request left without an answer",
  "home_dashboard.set": "Home dashboard set by an agent",
  "home_dashboard.cleared": "Home dashboard cleared by an agent",
  "custom_agent.created": "Custom agent created",
  "custom_agent.updated": "Custom agent updated",
  "custom_agent.paused": "Custom agent paused",
  "custom_agent.resumed": "Custom agent resumed",
  "custom_agent.woke": "Custom agent woke",
  "custom_agent.wake_refused": "Custom agent not woken",
  "custom_agent.found": "Custom agent finding",
  "user.role_changed": "Role changed",
  "user.signed_out_everywhere": "Signed out everywhere",
  "user.invited": "User invited",
  "user.invite_updated": "Invite changed",
  "user.invite_withdrawn": "Invite withdrawn",
  "user.provisioned": "User added by the identity provider",
  "user.identity_changed": "User changed by the identity provider",
  "user.deactivated": "User deactivated",
  "user.reactivated": "User reactivated",
  "user.removed": "User removed",
  "service_account.created": "Service account created",
  "service_account.updated": "Service account updated",
  "service_account.deleted": "Service account deleted",
  "service_account.key_created": "Service account key created",
  "service_account.key_updated": "Service account key updated",
  "service_account.key_revoked": "Service account key revoked",
  "webhook.created": "Webhook created",
  "webhook.updated": "Webhook updated",
  "webhook.secret_rotated": "Webhook secret rotated",
  "webhook.deleted": "Webhook deleted",
  "mcp_client.connected": "Agent connected",
  "mcp_client.disconnected": "Agent disconnected",
  "outbound_domain.added": "Outbound domain added",
  "outbound_domain.removed": "Outbound domain removed",
  "grafana_connection.created": "Grafana connection created",
  "grafana_connection.updated": "Grafana connection updated",
  "grafana_connection.deleted": "Grafana connection deleted",
  "datasource.created": "Datasource added",
  "datasource.updated": "Datasource changed",
  "datasource.audience_changed": "Datasource audience changed",
  "datasource.deleted": "Datasource deleted",
} satisfies Record<Exclude<ActivityType, WakingEventType>, string>

export const eventTypeLabels: Record<ActivityType, string> = {
  ...wakingLabels,
  ...neverWakingLabels,
}

const groupLabels: Record<string, string> = {
  alert: "Alerts",
  action_request: "Action requests",
  dashboard: "Dashboards",
  folder: "Folders",
  home_dashboard: "Home dashboards",
  annotation: "Annotations",
  finding: "Findings",
  saved_search: "Saved searches",
  service: "Services",
  observation: "Observations",
  knowledge: "Knowledge",
  proposal: "Proposals",
  thread: "Comment threads",
  run: "Agent runs",
  public_link: "Public links",
  access_request: "Access requests",
  datasource_access: "Datasource access requests",
  custom_agent: "Custom agents",
  user: "Users",
  service_account: "Service accounts",
  webhook: "Webhooks",
  mcp_client: "Connected agents",
  outbound_domain: "Outbound access",
  grafana_connection: "Grafana connections",
  datasource: "Datasources",
}

function isActivityType(type: string): type is ActivityType {
  return Object.hasOwn(eventTypeLabels, type)
}

export const allEventTypes: ActivityType[] =
  Object.keys(eventTypeLabels).filter(isActivityType)

export function wakesAgents(type: ActivityType): type is WakingEventType {
  return Object.hasOwn(wakingLabels, type)
}

export function eventTypeLabel(type: string): string {
  return isActivityType(type) ? eventTypeLabels[type] : type
}

export type EventTypeGroup = {
  prefix: string
  label: string
  types: ActivityType[]
}

function groupByPrefix(types: readonly ActivityType[]): EventTypeGroup[] {
  const groups: EventTypeGroup[] = []
  for (const type of types) {
    const prefix = type.slice(0, type.indexOf("."))
    const group = groups.find((existing) => existing.prefix === prefix)
    if (group === undefined) {
      groups.push({
        prefix,
        label: groupLabels[prefix] ?? prefix,
        types: [type],
      })
    } else {
      group.types.push(type)
    }
  }
  return groups
}

export const eventTypeGroups = groupByPrefix(allEventTypes)

export function toggleEventType<T extends ActivityType>(
  selected: readonly T[],
  type: T,
  on: boolean
): T[] {
  const next = new Set<ActivityType>(selected)
  if (on) next.add(type)
  else next.delete(type)
  return allEventTypes.filter((candidate): candidate is T =>
    next.has(candidate)
  )
}

export function toggleGroup(
  selected: readonly ActivityType[],
  group: EventTypeGroup,
  on: boolean
): ActivityType[] {
  const next = new Set(selected)
  for (const type of group.types) {
    if (on) next.add(type)
    else next.delete(type)
  }
  return allEventTypes.filter((candidate) => next.has(candidate))
}

export function groupCountText(
  selected: readonly ActivityType[],
  group: EventTypeGroup
): string {
  const picked = new Set(selected)
  const chosen = group.types.filter((type) => picked.has(type)).length
  return `${chosen} of ${group.types.length}`
}

export function openGroupPrefixes(selected: readonly ActivityType[]): string[] {
  const picked = new Set(selected)
  return eventTypeGroups
    .filter((group) => group.types.some((type) => picked.has(type)))
    .map((group) => group.prefix)
}

export function eventTypeSummary(types: readonly ActivityType[]): string {
  if (types.length === allEventTypes.length) return "All events"
  if (types.length <= 2) {
    return types.map((type) => eventTypeLabels[type]).join(", ")
  }
  return `${types.length} event types`
}
