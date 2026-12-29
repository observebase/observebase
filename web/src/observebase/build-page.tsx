import { useMemo, useState } from "react"
import {
  keepPreviousData,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"

import { useChatPaneStacked } from "@/activity/activity-store"
import { BuildCard } from "@/chat/build-card"
import { ChatPane } from "@/chat/chat-pane"
import { pageClass } from "@/dashboards/dashboard-page-skeleton"
import { DashboardTopRow } from "@/dashboards/dashboard-top-row"
import type { VariableSource } from "@/dashboards/panel-source"
import { ReadOnlyGrid } from "@/dashboards/read-only-grid"
import { asDashboardSpec, latestDashboardQuery } from "@/dashboards/queries"
import { useDocumentTitle } from "@/lib/document-title"
import { InboxPanel } from "@/inbox/inbox-panel"
import { CommandPalette } from "@/shell/command-palette"
import { PhoneBar } from "@/shell/phone-bar"
import { Sidebar } from "@/shell/sidebar"
import type { Dashboard } from "@/spec"
import { cn } from "@/lib/utils"
import { PanelHostContext } from "@/shell/side-panel"

import { buildQuery, newPanelIds } from "./build"
import {
  buildBodyState,
  buildPageNotice,
  buildPageTitle,
  runStateText,
} from "./build-page-model"
import { BuildWaiting, NothingSaved } from "./build-waiting"
import { observebaseRequestQuery, type ObservebaseRequest } from "./queries"
import { runPage } from "./run-page"
import { useRunEvents } from "./use-run-events"
import { useRunPageMove } from "./use-run-page-move"

const noPanels: ReadonlySet<string> = new Set()

function BuildGrid({
  requestId,
  saves,
  spec,
  fresh,
}: {
  requestId: string
  saves: number
  spec: Dashboard
  fresh: ReadonlySet<string>
}) {
  const source = useMemo<VariableSource>(
    () => ({ kind: "build", requestId, saves }),
    [requestId, saves]
  )
  return (
    <ReadOnlyGrid
      gridId={`build:${requestId}`}
      source={source}
      spec={spec}
      fresh={fresh}
    />
  )
}

function UnfinishedBuild({ request }: { request: ObservebaseRequest }) {
  const navigate = useNavigate()
  if (request.status !== "failed" || request.build === null) return null
  return (
    <div className="pb-2.5">
      <BuildCard
        request={request}
        build={request.build}
        mayReadBuild
        compact
        onContinued={(next) =>
          void navigate({
            to: "/b/$requestId",
            params: { requestId: next.id },
            replace: true,
          })
        }
      />
    </div>
  )
}

function Notice({ children }: { children: string }) {
  return (
    <main className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-center">
      <p className="text-sm text-muted-foreground">{children}</p>
    </main>
  )
}

export function BuildPage({ requestId }: { requestId: string }) {
  const queryClient = useQueryClient()
  const stacked = useChatPaneStacked()
  const [panelHost, setPanelHost] = useState<HTMLDivElement | null>(null)
  const requestQuery = useQuery(observebaseRequestQuery(requestId))
  const request = requestQuery.data
  useRunEvents(request)
  const dashboardId = request?.dashboard_id ?? null
  const dashboard = useQuery({
    ...latestDashboardQuery(queryClient, dashboardId ?? ""),
    enabled: dashboardId !== null,
  })
  const saves = request?.build?.saves
  const buildResult = useQuery({
    ...buildQuery(requestId, saves ?? 0),
    enabled: saves !== undefined,
    placeholderData: keepPreviousData,
  })
  const loaded = buildResult.data
  const spec = useMemo(
    () => (loaded ? asDashboardSpec(loaded.spec) : undefined),
    [loaded]
  )

  const [seen, setSeen] = useState<{
    saves: number | undefined
    spec: Dashboard | undefined
    fresh: ReadonlySet<string>
  }>({ saves: undefined, spec: undefined, fresh: noPanels })
  if (loaded && spec && loaded.saves !== seen.saves) {
    setSeen({
      saves: loaded.saves,
      spec,
      fresh: seen.spec ? newPanelIds(seen.spec, spec) : noPanels,
    })
  }

  useRunPageMove(
    request === undefined
      ? { move: "stay" }
      : runPage(request, {
          place: { kind: "build-page", shownBuild: seen.saves !== undefined },
        })
  )

  const active = request?.status === "queued" || request?.status === "running"
  const knownTitle = buildPageTitle({
    specTitle: spec?.title,
    buildTitle: request?.build?.title,
    dashboardTitle: dashboard.data?.dashboard.title,
  })
  const title = knownTitle ?? "the dashboard"
  useDocumentTitle(
    active ? `Building ${title} - Observebase` : `${title} - Observebase`
  )

  const notice = buildPageNotice({
    requestError: requestQuery.error,
    hasRequest: request !== undefined,
    buildError: buildResult.error,
  })
  const bodyState = buildBodyState({
    failed: request?.status === "failed",
    savedPanels: spec?.panels.length ?? 0,
  })
  const body =
    notice !== undefined ? (
      <Notice>{notice}</Notice>
    ) : (
      <main
        className="min-h-0 flex-1 overflow-auto pt-1 pr-2.5 pb-2.5 pl-4"
        aria-busy={bodyState === "waiting" && active}
      >
        {request === undefined ? null : <UnfinishedBuild request={request} />}
        {bodyState === "grid" && loaded && spec ? (
          <BuildGrid
            requestId={requestId}
            saves={loaded.saves}
            spec={spec}
            fresh={seen.fresh}
          />
        ) : bodyState === "nothing-saved" ? (
          <NothingSaved />
        ) : (
          <BuildWaiting />
        )}
      </main>
    )

  const heading = knownTitle ?? (dashboardId === null ? "New dashboard" : title)
  const chatId = request?.chat_id ?? null
  const topRow = (
    <DashboardTopRow
      title={heading}
      madeBy={null}
      versionControl={
        request === undefined || chatId !== null ? null : (
          <span
            role="status"
            className="shrink-0 text-xs text-muted-foreground"
          >
            {runStateText(request)}
          </span>
        )
      }
      tools={[]}
    />
  )

  return (
    <PanelHostContext value={panelHost}>
      <div className="flex min-h-svh bg-chrome">
        <Sidebar rail />
        <div className="flex min-w-0 flex-1 flex-col">
          <PhoneBar title={heading} />
          <CommandPalette />
          <div className={cn(pageClass(stacked), "min-w-0 narrow:flex-1")}>
            <div className="flex min-h-0 min-w-0 flex-[1_1_560px] flex-col">
              {topRow}
              {body}
            </div>
            {request === undefined || chatId === null ? null : (
              <ChatPane request={request} chatId={chatId} />
            )}
            <InboxPanel />
            <div ref={setPanelHost} data-panel-host="" className="contents" />
          </div>
        </div>
      </div>
    </PanelHostContext>
  )
}
