import { useCallback, useId, useMemo, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"

import type { components } from "@/api/schema.gen"
import { ScrollPane } from "@/components/scroll-pane"
import { Button } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { useLatestPermissions } from "@/dashboards/permissions"
import { latestDashboardQuery } from "@/dashboards/queries"
import { useVersionHistory } from "@/history/use-version-history"
import { importForDashboardQuery } from "@/import/record-queries"
import { annotationActivityQuery } from "@/annotations/queries"
import { useDashboardAnswers } from "@/answers/queries"
import { dashboardProposalsQuery } from "@/proposals/queries"
import { useAgentInfo, useMyRequests } from "@/observebase/queries"
import { useRevisions } from "@/revisions/queries"

import { useThreads } from "@/comments/thread-queries"
import { deliveryGate } from "@/conversation/delivery"

import { cn } from "@/lib/utils"
import { noPanelValue, panelItems, useLatestPanelRefs } from "./panel-refs"
import { AnnotationEntry } from "./annotation-entry"
import { FindingEntry } from "./finding-entry"
import { ProposalEntry } from "./proposal-entry"
import { ImportEntry } from "./import-entry"
import { RequestEntry } from "./request-entry"
import { RunningEntry } from "./running-entry"
import { TimelineFilters, truncatingTriggerClass } from "./show-filter"
import {
  buildTimeline,
  cutAtLoaded,
  filterTimeline,
  latestOf,
  type TimelineEntry,
} from "./timeline-model"
import { TimelineList, useStickToBottom } from "./timeline-list"
import { VersionEntry } from "./version-entry"

type Props = {
  dashboardId: string
  pinned: boolean
  layoutEditing: boolean
  scopePanelId: string | null
  onScopeChange: (panelId: string | null) => void
  onSelectPanel: (panelId: string) => void
  onOpenDiscussion: () => void
  onAskToFix: (panelId: string, title: string) => void
  back: string | undefined
}

type UnverifiedRef = { panelId: string; reason: string }

function useLatestUnverified(dashboardId: string): UnverifiedRef[] | undefined {
  const queryClient = useQueryClient()
  const select = useCallback(
    (envelope: {
      version: { unverified: components["schemas"]["Unverified"] }
    }): UnverifiedRef[] =>
      envelope.version.unverified.panels.map(({ panel_id, issues }) => ({
        panelId: panel_id,
        reason: issues[0]?.message ?? "",
      })),
    []
  )
  return useQuery({
    ...latestDashboardQuery(queryClient, dashboardId),
    staleTime: Infinity,
    select,
  }).data
}

function changeSignature(entry: TimelineEntry | undefined): string {
  if (entry === undefined) return ""
  switch (entry.kind) {
    case "request":
    case "running":
      return `${entry.key}:${entry.request.status}`
    case "version":
      return entry.key
    case "import":
      return `${entry.key}:${entry.unverified.length}`
    case "finding":
    case "proposal":
    case "annotation":
      return entry.key
  }
}

export function ActivityFeed({
  dashboardId,
  pinned,
  layoutEditing,
  scopePanelId,
  onScopeChange,
  onSelectPanel,
  onOpenDiscussion,
  onAskToFix,
  back,
}: Props) {
  const revisions = useRevisions(dashboardId)
  const history = useVersionHistory(dashboardId)
  const agent = useAgentInfo()
  const panels = useLatestPanelRefs(dashboardId)
  const latestUnverified = useLatestUnverified(dashboardId)
  const importRecord = useQuery(importForDashboardQuery(dashboardId)).data
  const {
    answers: findingsData,
    loadedThrough: answersLoadedThrough,
    older: olderAnswers,
  } = useDashboardAnswers(dashboardId)
  const annotationsData = useQuery(annotationActivityQuery(dashboardId)).data
  const openProposals = useQuery(dashboardProposalsQuery(dashboardId)).data
  const mergedProposals = useQuery(
    dashboardProposalsQuery(dashboardId, "merged")
  ).data
  const proposalsData = useMemo(
    () => [
      ...(openProposals?.proposals ?? []),
      ...(mergedProposals?.proposals ?? []),
    ],
    [openProposals, mergedProposals]
  )
  const activeRuns = useMyRequests({
    dashboardId,
    states: ["queued", "running", "canceling"],
  }).requests
  const unreadThreads = useThreads(`dashboard:${dashboardId}`).threads.filter(
    ({ thread }) => thread.unread
  ).length
  const investigations = useMemo(
    () => activeRuns.filter((request) => request.kind === "investigate"),
    [activeRuns]
  )
  const scopeId = useId()

  const panelList = useMemo(() => panels ?? [], [panels])
  const titles = useMemo(
    () => new Map(panelList.map((panel) => [panel.id, panel.title])),
    [panelList]
  )
  const imported = useMemo(
    () =>
      importRecord
        ? {
            record: importRecord,
            unverified: (latestUnverified ?? []).map(({ panelId, reason }) => ({
              panelId,
              title: titles.get(panelId) ?? panelId,
              reason,
            })),
          }
        : null,
    [importRecord, latestUnverified, titles]
  )
  const requests = useMemo(() => revisions.data ?? [], [revisions.data])
  const versions = useMemo(
    () => history.data?.pages.flatMap((page) => page.versions) ?? [],
    [history.data]
  )
  const moreVersions = history.hasNextPage && scopePanelId === null
  const moreAnswers = olderAnswers.available
  const loadedThrough = latestOf([
    moreVersions ? (versions.at(-1)?.created_at ?? null) : null,
    moreAnswers ? answersLoadedThrough : null,
  ])
  const entries = useMemo(
    () =>
      cutAtLoaded(
        filterTimeline(
          buildTimeline({
            requests,
            versions,
            imported,
            investigations,
            findings: findingsData,
            proposals: proposalsData,
            annotations: annotationsData,
          }),
          scopePanelId
        ),
        loadedThrough
      ),
    [
      requests,
      versions,
      imported,
      investigations,
      findingsData,
      proposalsData,
      annotationsData,
      scopePanelId,
      loadedThrough,
    ]
  )

  const older = {
    available: moreVersions || moreAnswers,
    fetching: history.isFetchingNextPage || olderAnswers.fetching,
    error:
      (history.isFetchNextPageError ? history.error.message : null) ??
      olderAnswers.error,
    onLoad: () => {
      if (moreVersions) void history.fetchNextPage()
      if (moreAnswers) olderAnswers.onLoad()
    },
  }

  const permissions = useLatestPermissions(dashboardId)
  const gate = deliveryGate(
    {
      canComment: permissions.comment,
      agentAvailable: agent.data?.available,
      pinned,
      layoutEditing,
    },
    { to: "agent", visibleTo: "everyone" }
  )

  const stickRef = useStickToBottom(
    `${entries.length}:${changeSignature(entries.at(-1))}`
  )

  function renderEntry(entry: TimelineEntry): ReactNode {
    const title =
      entry.panelId === null ? null : (titles.get(entry.panelId) ?? null)
    switch (entry.kind) {
      case "request":
        return (
          <RequestEntry
            dashboardId={dashboardId}
            entry={entry}
            panelTitle={title}
            onSelectPanel={onSelectPanel}
          />
        )
      case "running":
        return <RunningEntry entry={entry} />
      case "version":
        return (
          <VersionEntry dashboardId={dashboardId} entry={entry} back={back} />
        )
      case "import":
        return (
          <ImportEntry
            entry={entry}
            scopePanelId={scopePanelId}
            gate={gate}
            onSelectPanel={onSelectPanel}
            onAskToFix={onAskToFix}
          />
        )
      case "finding":
        return <FindingEntry entry={entry} />
      case "proposal":
        return <ProposalEntry entry={entry} />
      case "annotation":
        return (
          <AnnotationEntry
            entry={entry}
            panelTitle={title}
            onSelectPanel={onSelectPanel}
          />
        )
    }
  }

  const scopeItems = panelItems("All panels", panelList)

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <TimelineFilters>
        <label
          htmlFor={scopeId}
          className="shrink-0 text-xs text-muted-foreground"
        >
          Panel
        </label>
        <Select
          items={scopeItems}
          value={scopePanelId ?? noPanelValue}
          onValueChange={(next) => {
            if (next !== null)
              onScopeChange(next === noPanelValue ? null : next)
          }}
        >
          <SelectTrigger
            id={scopeId}
            size="sm"
            aria-label="Panel"
            className={cn("max-w-[200px]", truncatingTriggerClass)}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} align="start">
            {scopeItems.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </TimelineFilters>
      {unreadThreads === 0 ? null : (
        <div className="border-b px-4 py-2">
          <Button variant="link" size="sm" onClick={onOpenDiscussion}>
            {unreadThreads} new in Discussion
          </Button>
        </div>
      )}
      <ScrollPane ref={stickRef} className="flex-1">
        <TimelineList
          entries={entries}
          loading={history.isPending}
          error={versions.length === 0 && history.isError}
          onRetry={() => void history.refetch()}
          filtered={scopePanelId !== null}
          older={older}
          renderEntry={renderEntry}
        />
      </ScrollPane>
    </div>
  )
}
