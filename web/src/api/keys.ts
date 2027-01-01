import type { components, paths } from "@/api/schema.gen"
import type { KnowledgeFilter } from "@/knowledge/entry"

export type Selections = Record<string, string[]>

export type PanelDataParams = {
  from?: string
  to?: string
  selections: Selections
  maxDataPoints?: number
  tz?: string
}

export type VariableValuesParams = {
  from?: string
  to?: string
  selections: Selections
  tz?: string
}

export type DashboardListFilters = {
  q?: string
  madeBy?: string
  datasource?: string
  tags?: string[]
  folder?: string
  problem?: NonNullable<
    paths["/dashboards"]["get"]["parameters"]["query"]
  >["problem"]
  order?: "updated" | "name" | "views"
  excludeAudit?: boolean
}

export const dashboardKeys = {
  all: ["dashboards"] as const,
  one: (id: string) => ["dashboards", id] as const,
  list: () => ["dashboards", "list"] as const,
  filtered: (filters: DashboardListFilters, page: number, pageSize: number) =>
    ["dashboards", "list", filters, page, pageSize] as const,
  titles: () => ["dashboards", "titles"] as const,
  tags: () => ["dashboards", "tags"] as const,
  moves: () => ["dashboards", "moves"] as const,
  tagsFor: (excludeAudit: boolean) =>
    ["dashboards", "tags", excludeAudit] as const,
  tagged: (tags: string[]) => ["dashboards", "list", "tagged", tags] as const,
  inFolder: (folderId: string) =>
    ["dashboards", "list", "folder", folderId] as const,
  latest: (id: string) => ["dashboards", id, "latest"] as const,
  version: (id: string, version: number) =>
    ["dashboards", id, "versions", version] as const,
  panels: (id: string, version: number) =>
    ["dashboards", id, "versions", version, "panels"] as const,
  panelData: (
    id: string,
    version: number,
    panelId: string,
    params: PanelDataParams
  ) =>
    ["dashboards", id, "versions", version, "panels", panelId, params] as const,
  variableValues: (
    id: string,
    version: number,
    name: string,
    params: VariableValuesParams
  ) =>
    ["dashboards", id, "versions", version, "variables", name, params] as const,
  history: (id: string) => ["dashboards", id, "history"] as const,
  historyPage: (id: string, page: number, pageSize: number) =>
    ["dashboards", id, "history", "page", page, pageSize] as const,
  diff: (id: string, from: number, to: number) =>
    ["dashboards", id, "diff", from, to] as const,
  viewers: (id: string) => ["dashboards", id, "viewers"] as const,
  revisions: (id: string) => ["dashboards", id, "revisions"] as const,
  revision: (id: string, revisionId: string) =>
    ["dashboards", id, "revision", revisionId] as const,
  saves: (id: string) => ["dashboards", id, "saves"] as const,
  quickSaves: (id: string) => ["dashboards", id, "saves", "quick"] as const,
  deletes: (id: string) => ["dashboards", id, "deletes"] as const,
  posts: (id: string) => ["dashboards", id, "posts"] as const,
  views: (id: string) => ["dashboards", id, "views"] as const,
}

export const folderKeys = {
  all: ["folders"] as const,
  list: () => ["folders", "list"] as const,
  detail: (id: string) => ["folders", id] as const,
  permissions: (id: string) => ["folders", id, "permissions"] as const,
}

export type ChatListFilters = {
  q?: string
  pinned?: boolean
  dashboardId?: string
  observationId?: string
  chatId?: string
  scope?: "all"
  states?: components["schemas"]["RequestSummary"]["state"][]
  anchored?: true
}

export const observebaseKeys = {
  agent: () => ["agent"] as const,
  models: () => ["models"] as const,
  requests: () => ["observebase"] as const,
  request: (id: string) => ["observebase", id] as const,
  mine: (filters: ChatListFilters, limit: number) =>
    ["observebase-mine", filters, limit] as const,
  mineAll: () => ["observebase-mine"] as const,
  create: () => ["observebase-create"] as const,
  build: (id: string, saves: number) =>
    ["observebase-build", id, saves] as const,
  buildPanelData: (
    id: string,
    panelId: string,
    fingerprint: string,
    params: PanelDataParams
  ) =>
    ["observebase-build", id, "panels", panelId, fingerprint, params] as const,
  buildVariableValues: (
    id: string,
    name: string,
    fingerprint: string,
    params: VariableValuesParams
  ) =>
    ["observebase-build", id, "variables", name, fingerprint, params] as const,
}

export type ChatsFilters = {
  q?: string
  dashboardId?: string
  subject?: string
  visibility?: "private" | "shared"
  scope?: "all"
  archived?: true
  startedAtHome?: true
}

export const chatKeys = {
  list: (filters: ChatsFilters, page: number, pageSize: number) =>
    [...observebaseKeys.mineAll(), "chats", filters, page, pageSize] as const,
  feed: (filters: ChatsFilters) =>
    [...observebaseKeys.mineAll(), "chats", filters, "feed"] as const,
  detail: (id: string) => [...observebaseKeys.mineAll(), "chat", id] as const,
  allTurns: (id: string) =>
    [...observebaseKeys.mineAll(), "chat", id, "all-turns"] as const,
  messages: (id: string) =>
    [...observebaseKeys.mineAll(), "chat", id, "messages"] as const,
  thread: (chatId: string, threadId: string) =>
    [...observebaseKeys.mineAll(), "chat", chatId, "thread", threadId] as const,
  lists: () => [...observebaseKeys.mineAll(), "chats"] as const,
  details: () => [...observebaseKeys.mineAll(), "chat"] as const,
  responder: (id: string) =>
    [...observebaseKeys.mineAll(), "chat-responder", id] as const,
}

export const serviceAccountKeys = {
  all: ["service-accounts"] as const,
  list: () => ["service-accounts", "list"] as const,
  pages: () => ["service-accounts", "page"] as const,
  page: (page: number, pageSize: number) =>
    ["service-accounts", "page", page, pageSize] as const,
  keys: (accountId: string) => ["service-accounts", accountId, "keys"] as const,
}

export type NameListParams = {
  search?: string
  metric?: string
  table?: string
  from?: string
  to?: string
}

export const datasourceKeys = {
  all: ["datasources"] as const,
  list: () => ["datasources", "list"] as const,
  pages: () => ["datasources", "page"] as const,
  page: (page: number, pageSize: number) =>
    ["datasources", "page", page, pageSize] as const,
  config: (uid: string) => ["datasources", uid, "config"] as const,
  accessRequests: (uid: string) =>
    ["datasources", uid, "access-requests"] as const,
  userGroups: (uid: string) => ["datasources", uid, "user-groups"] as const,
  metrics: (uid: string, search: string) =>
    ["datasources", uid, "metrics", search] as const,
  lint: (uid: string, query: string) =>
    ["datasources", uid, "lint", query] as const,
  labels: (uid: string, params: NameListParams) =>
    ["datasources", uid, "labels", params] as const,
  labelValues: (uid: string, label: string, params: NameListParams) =>
    ["datasources", uid, "labels", label, "values", params] as const,
  services: (uid: string, signal: "logs" | "traces") =>
    ["datasources", uid, "services", signal] as const,
}

export type PreviewKeyParams = {
  panel: string
  from?: string
  to?: string
  selections: Selections
  maxDataPoints?: number
}

export const editorKeys = {
  preview: (
    dashboardId: string,
    version: number,
    panelId: string,
    params: PreviewKeyParams
  ) => ["editor-preview", dashboardId, version, panelId, params] as const,
  blockPreview: (
    observationId: string,
    blockId: string | null,
    version: number,
    params: PreviewKeyParams
  ) =>
    [
      "editor-preview",
      "observation",
      observationId,
      blockId,
      version,
      params,
    ] as const,
  suggestion: (dashboardId: string, suggestionId: string) =>
    ["suggestions", dashboardId, suggestionId] as const,
}

export const promptKeys = {
  all: ["prompts"] as const,
  list: () => ["prompts", "list"] as const,
}

export const userKeys = {
  all: ["users"] as const,
  list: () => ["users", "list"] as const,
  page: (page: number, pageSize: number, sort?: string) =>
    ["users", "list", "page", page, pageSize, sort ?? null] as const,
  invites: () => ["users", "invites"] as const,
  invitesPage: (page: number, pageSize: number) =>
    ["users", "invites", "page", page, pageSize] as const,
}

export const teamKeys = {
  all: ["users", "teams"] as const,
  list: () => ["users", "teams", "list"] as const,
  page: (page: number, pageSize: number) =>
    ["users", "teams", "page", page, pageSize] as const,
}

export const instanceKeys = {
  info: () => ["instance"] as const,
}

export const meKeys = {
  current: () => ["me", "current"] as const,
}

export const myWorkspaceKeys = {
  list: () => ["me", "workspaces"] as const,
}

export const installKeys = {
  all: ["install"] as const,
  workspaces: () => ["install", "workspaces"] as const,
  workspacesPage: (page: number, pageSize: number) =>
    ["install", "workspaces", "page", page, pageSize] as const,
  workspaceChanges: () => ["install", "workspaces", "changes"] as const,
  members: (workspaceId: string) =>
    ["install", "workspaces", workspaceId, "members"] as const,
  membersPage: (workspaceId: string, page: number, pageSize: number) =>
    [
      "install",
      "workspaces",
      workspaceId,
      "members",
      "page",
      page,
      pageSize,
    ] as const,
  users: () => ["install", "users"] as const,
  license: () => ["install", "license"] as const,
  licenseUsage: () => ["install", "license", "usage"] as const,
}

export const importKeys = {
  all: ["imports"] as const,
  preview: (sourceId: number, mapping: Record<string, string>) =>
    ["imports", "preview", sourceId, mapping] as const,
  list: (scope: "mine") => ["imports", "list", scope] as const,
  forDashboard: (id: string) => ["imports", "dashboard", id] as const,
}

export const grafanaKeys = {
  all: ["grafana"] as const,
  connections: () => ["grafana", "connections"] as const,
  connectionsPage: (page: number, pageSize: number) =>
    ["grafana", "connections", page, pageSize] as const,
  folders: (connectionId: string) =>
    ["grafana", connectionId, "folders"] as const,
  datasources: (connectionId: string) =>
    ["grafana", connectionId, "datasources"] as const,
  sync: (connectionId: string, syncId: string) =>
    ["grafana", connectionId, "imports", syncId] as const,
}

export const modelProviderKeys = {
  all: ["model-providers"] as const,
  list: () => ["model-providers", "list"] as const,
}

export const mcpSourceKeys = {
  all: ["mcp-sources"] as const,
  page: (page: number, pageSize: number) =>
    ["mcp-sources", "page", page, pageSize] as const,
  tools: (uid: string) => ["mcp-sources", uid, "tools"] as const,
}

export const webhookKeys = {
  all: ["webhooks"] as const,
  pages: () => ["webhooks", "page"] as const,
  page: (page: number, pageSize: number) =>
    ["webhooks", "page", page, pageSize] as const,
  deliveries: (id: string) => ["webhooks", id, "deliveries"] as const,
  deliveriesPage: (id: string, page: number, pageSize: number) =>
    ["webhooks", id, "deliveries", "page", page, pageSize] as const,
}

export const notificationKeys = {
  all: ["notifications"] as const,
  page: (page: number, pageSize: number) =>
    ["notifications", "page", page, pageSize] as const,
}

export const mailServerKeys = {
  all: ["mail-server"] as const,
}

export const repairKeys = {
  all: ["repairs"] as const,
  list: (folderId: string | null, page: number, pageSize: number) =>
    ["repairs", "list", folderId ?? "all", page, pageSize] as const,
}

export const healthKeys = {
  all: ["health"] as const,
  dashboards: (ids: readonly string[]) =>
    ["health", "dashboards", [...ids].sort()] as const,
  summary: (folderId: string | null) =>
    ["health", "summary", folderId ?? "all"] as const,
}

export const workspaceSettingsKeys = {
  detail: () => ["workspace-settings"] as const,
}

export const outboundDomainKeys = {
  list: () => ["outbound-domains"] as const,
}

export const grantKeys = {
  all: ["grants"] as const,
  scopeAll: (scope: "mine" | "all") => ["grants", scope] as const,
  list: (scope: "mine" | "all", page: number, pageSize: number) =>
    ["grants", scope, page, pageSize] as const,
}

export const signInKeys = {
  all: ["sign-ins"] as const,
  browsers: () => ["sign-ins", "browsers"] as const,
  commandLines: () => ["sign-ins", "command-lines"] as const,
}

export const assetKeys = {
  geojson: (url: string) => ["assets", "geojson", url] as const,
}

export const actionKeys = {
  run: (dashboardId: string) => ["actions", dashboardId] as const,
}

export const newsKeys = {
  feed: (url: string) => ["news", url] as const,
}

export type ExploreParams = {
  query: string
  kind: "range" | "instant"
  from: string
  to: string
  limit?: number
  maxDataPoints?: number
  pageSize?: number
  page?: number
  cursor?: string
  sort?: string
  asWritten?: boolean
}

export type ContextParams = {
  query: string
  anchor: string
  before: number
  after: number
  window_ms: number
}

export type LogFacetsParams = {
  query: string
  from: string
  to: string
  limit: number
  fields?: string[]
}

export type LogPatternsParams = {
  query: string
  from: string
  to: string
  limit: number
}

export type TraceStatsParams = { query: string; from: string; to: string }
export type TraceCompareParams = {
  selected: string[]
  baseline: string[]
  from: string
  to: string
}
export type TraceLogsParams = {
  traceId: string
  spanId?: string
  service?: string
  from: string
  to: string
  limit?: number
}

export const exploreKeys = {
  all: ["explore"] as const,
  source: (uid: string) => ["explore", uid] as const,
  queries: (uid: string) => ["explore", uid, "query"] as const,
  query: (uid: string, params: ExploreParams) =>
    ["explore", uid, "query", params] as const,
  volume: (uid: string, params: { query: string; from: string; to: string }) =>
    ["explore", uid, "volume", params] as const,
  context: (uid: string, params: ContextParams) =>
    ["explore", uid, "context", params] as const,
  trace: (uid: string, id: string, range: { from: string; to: string }) =>
    ["explore", uid, "trace", id, range] as const,
  facets: (uid: string, params: LogFacetsParams) =>
    ["explore", uid, "facets", params] as const,
  patterns: (uid: string, params: LogPatternsParams) =>
    ["explore", uid, "patterns", params] as const,
  traceStats: (uid: string, params: TraceStatsParams) =>
    ["explore", uid, "trace-stats", params] as const,
  traceCompare: (uid: string, params: TraceCompareParams) =>
    ["explore", uid, "trace-compare", params] as const,
  traceLogs: (uid: string, params: TraceLogsParams) =>
    ["explore", uid, "trace-logs", params] as const,
  targets: (search: string) => ["explore", "targets", search] as const,
}

export const threadKeys = {
  all: ["threads"] as const,
  list: (target: string) => ["threads", target] as const,
  chat: (chatId: string) => ["threads", "chat", chatId] as const,
}

export const answerKeys = {
  all: ["answers"] as const,
  one: (id: string) => ["answers", id] as const,
  savedOnDashboard: (dashboardId: string) =>
    ["answers", "dashboard", dashboardId] as const,
  panelData: (
    id: string,
    panelId: string,
    params: { from?: string; to?: string; maxDataPoints?: number }
  ) => ["answers", id, "panels", panelId, params] as const,
}

export type SavedSearchListParams = {
  kind?: "logs" | "traces" | "metrics"
  folderId?: string
}

export const savedSearchKeys = {
  all: ["saved-searches"] as const,
  list: (params: SavedSearchListParams) =>
    ["saved-searches", "list", params] as const,
  page: (params: SavedSearchListParams, page: number, pageSize: number) =>
    ["saved-searches", "list", "page", params, page, pageSize] as const,
}

export const annotationKeys = {
  all: ["annotations"] as const,
  ranges: (dashboardId: string) =>
    ["annotations", dashboardId, "range"] as const,
  range: (dashboardId: string, from: string, to: string) =>
    ["annotations", dashboardId, "range", from, to] as const,
  activity: (dashboardId: string) =>
    ["annotations", dashboardId, "activity"] as const,
}

export type HomeSearch = { q?: string; tag: string[] }

export const knowledgeKeys = {
  all: ["knowledge"] as const,
  list: (filter: KnowledgeFilter) => ["knowledge", "list", filter] as const,
  detail: (id: string) => ["knowledge", "detail", id] as const,
  waiting: (id: string | null) => ["knowledge", "waiting", id] as const,
}

export const searchKeys = {
  all: ["search"] as const,
  results: (q: string) => ["search", "results", q] as const,
  page: (q: string, kind: string | null) =>
    ["search", "page", q, kind] as const,
}

export const pinKeys = {
  all: ["pins"] as const,
  list: () => ["pins", "list"] as const,
}

export const homeDashboardKeys = {
  current: () => ["home-dashboard"] as const,
}

export const homeKeys = {
  firstDashboards: () => ["dashboards", "list", "home-first"] as const,
  search: (search: HomeSearch) =>
    ["dashboards", "list", "home-search", search] as const,
  working: () => [...observebaseKeys.mineAll(), "working"] as const,
  latestChange: (observationId: string) =>
    [...observationKeys.one(observationId), "latest-change"] as const,
}

export const connectKeys = {
  request: (id: string, workspace: string | null) =>
    ["connect", "requests", id, workspace] as const,
  mode: () => ["connect", "mode"] as const,
  workspaces: () => ["connect", "workspaces"] as const,
}

export const cliLoginKeys = {
  request: (id: string) => ["cli-login", "requests", id] as const,
}

export const publicKeys = {
  links: (dashboardId: string) => ["public-links", dashboardId] as const,
  dashboard: (token: string) => ["public", token] as const,
  panelData: (
    token: string,
    version: number,
    panelId: string,
    params: PanelDataParams
  ) =>
    ["public", token, "versions", version, "panels", panelId, params] as const,
  variableValues: (
    token: string,
    version: number,
    name: string,
    params: VariableValuesParams
  ) =>
    ["public", token, "versions", version, "variables", name, params] as const,
}

export type ObservationListFilters = {
  state?: "open" | "resolved"
  folderId?: string
}

export type ObservationPageParams = {
  state?: "open" | "resolved"
  q?: string
  mine?: boolean
  sort: "updated" | "created" | "title"
  order: "asc" | "desc"
  page: number
  size: number
}

export const observationKeys = {
  all: ["observations"] as const,
  lists: () => ["observations", "list"] as const,
  page: (params: ObservationPageParams) =>
    ["observations", "list", "page", params] as const,
  list: (filters: ObservationListFilters, limit: number) =>
    ["observations", "list", filters, limit] as const,
  folderPage: (folderId: string, page: number, pageSize: number) =>
    ["observations", "list", "folder", folderId, page, pageSize] as const,
  one: (id: string) => ["observations", id] as const,
  blockData: (blockId: string, version: number, params: PanelDataParams) =>
    ["observations", "blocks", blockId, version, "data", params] as const,
  snapshot: (snapshotId: string) =>
    ["observations", "snapshots", snapshotId] as const,
  changes: (id: string, updatedAt: string) =>
    ["observations", id, "changes", updatedAt] as const,
  allChanges: (id: string) => ["observations", id, "changes"] as const,
  timeline: (id: string) => ["observations", id, "timeline"] as const,
  history: (id: string) => ["observations", id, "history"] as const,
  suggestions: (id: string) => ["observations", id, "suggestions"] as const,
  rcas: (id: string) => ["observations", id, "rcas"] as const,
  rca: (id: string, revision: number) =>
    ["observations", id, "rcas", revision] as const,
  rcaLinks: (id: string, revision: number) =>
    ["observations", id, "rcas", revision, "links"] as const,
}

export const alertKeys = {
  all: ["alerts"] as const,
  rules: ["alerts", "rules"] as const,
  list: (state: string, page: number, pageSize: number) =>
    ["alerts", "list", state, page, pageSize] as const,
  detail: (id: string) => ["alerts", "detail", id] as const,
  verdicts: (id: string) => ["alerts", "verdicts", id] as const,
}

export const trashKeys = {
  all: ["trash"] as const,
  page: (kind: string | undefined, page: number, pageSize: number) =>
    ["trash", kind ?? "all", page, pageSize] as const,
}

export type ServiceListParams = { q?: string; owner?: string }

export const serviceKeys = {
  all: ["services"] as const,
  page: (params: ServiceListParams, page: number, pageSize: number) =>
    ["services", "list", params, page, pageSize] as const,
  map: () => ["services", "map"] as const,
  owners: (search: string) => ["services", "owners", search] as const,
  detail: (id: string) => ["services", "detail", id] as const,
}

export const rcaKeys = {
  publicView: (token: string) => ["rca-public", token] as const,
  publicSnapshot: (token: string, snapshotId: string) =>
    ["rca-public", token, "snapshots", snapshotId] as const,
}

export type ProposalState = "open" | "merged" | "discarded" | "all"

export const proposalKeys = {
  all: ["proposals"] as const,
  list: (dashboardId: string, state: ProposalState) =>
    ["proposals", "list", dashboardId, state] as const,
  detail: (id: string) => ["proposals", "detail", id] as const,
  previewPanelData: (
    id: string,
    revision: number,
    panelId: string,
    params: PanelDataParams
  ) => ["proposal-preview", id, revision, "panels", panelId, params] as const,
  previewVariableValues: (
    id: string,
    revision: number,
    name: string,
    params: VariableValuesParams
  ) => ["proposal-preview", id, revision, "variables", name, params] as const,
  run: (dashboardId: string, runId: string) =>
    ["proposals", "run", dashboardId, runId] as const,
}

export type ActionRequestFilter = "waiting" | "all"

export const actionRequestKeys = {
  all: ["action-requests"] as const,
  list: (filter: ActionRequestFilter, page: number, pageSize: number) =>
    ["action-requests", "list", filter, page, pageSize] as const,
  ofRun: (runId: string) => ["action-requests", "run", runId] as const,
  detail: (id: string) => ["action-requests", "detail", id] as const,
  approvalRules: () => ["action-requests", "approval-rules"] as const,
}

export type InboxView = "for_you" | "everything" | "proposals" | "mentions"

export type InboxFilter = "open" | "unread" | "done"

export const inboxKeys = {
  all: ["inbox"] as const,
  list: (view: InboxView, filter: InboxFilter = "open") =>
    ["inbox", "list", view, filter] as const,
}

export const agentKeys = {
  all: ["agents"] as const,
  list: () => ["agents", "list"] as const,
  listPage: (
    filters: Readonly<Record<string, string>>,
    page: number,
    pageSize: number
  ) => ["agents", "list", "page", filters, page, pageSize] as const,
  connectedEvery: () => ["agents", "connected", "every"] as const,
  serviceAccountsEvery: () => ["agents", "service-accounts", "every"] as const,
  responders: (subject: string) => ["agents", "responders", subject] as const,
  commentAgents: (subject: string) =>
    ["agents", "comment-agents", subject] as const,
}

export const customAgentKeys = {
  all: ["custom-agents"] as const,
  list: () => ["custom-agents", "list"] as const,
  every: () => ["custom-agents", "list", "every"] as const,
  detail: (id: string) => ["custom-agents", "detail", id] as const,
  tools: () => ["custom-agents", "tools"] as const,
  triggers: (id: string) => ["custom-agents", "triggers", id] as const,
  versions: (id: string) => ["custom-agents", "versions", id] as const,
  threads: (id: string, show: string) =>
    ["custom-agents", "threads", id, show] as const,
  draftBacktests: ["custom-agents", "draft-backtest"] as const,
  draftBacktest: (body: object, windowSeconds: number) =>
    ["custom-agents", "draft-backtest", body, windowSeconds] as const,
  requestHandoff: ["custom-agents", "request-handoff"] as const,
  ownChat: (id: string) => ["custom-agent-chat", id] as const,
}

export type AuditWindowKey = { q: string; since: string; until: string }

export const auditKeys = {
  all: ["audit"] as const,
  events: (window: AuditWindowKey, page: number, pageSize: number) =>
    ["audit", "events", window, page, pageSize] as const,
  facets: (window: AuditWindowKey, field: string) =>
    ["audit", "facets", window, field] as const,
  histogram: (window: AuditWindowKey) =>
    ["audit", "histogram", window] as const,
  fields: () => ["audit", "fields"] as const,
  event: (id: string) => ["audit", "event", id] as const,
  checkpoints: () => ["audit", "checkpoints"] as const,
}

export type SignalName = "logs" | "traces" | "metrics"

export type SignalParams = {
  signal?: SignalName
  window?: string
  services?: string[]
  datasources?: string[]
  tz?: string
  asOf?: string
}

export const signalKeys = {
  services: (window: string | undefined, signal: SignalName | undefined) =>
    ["signals", "services", window ?? "", signal ?? ""] as const,
  suggestions: (params: SignalParams) =>
    ["signals", "suggestions", params] as const,
}

export const evidencePinKeys = {
  chat: (chatId: string) => ["evidence-pins", chatId] as const,
}

export type ObjectCardKind =
  paths["/objects/{kind}/card"]["get"]["parameters"]["path"]["kind"]

export const objectKeys = {
  card: (kind: ObjectCardKind, id: string) =>
    ["objects", kind, id, "card"] as const,
}
