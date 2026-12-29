import { useRef, useState, type ReactNode, type Ref } from "react"
import { useQuery } from "@tanstack/react-query"
import {
  ArrowLeftIcon,
  EllipsisIcon,
  Maximize2Icon,
  PanelRightIcon,
  XIcon,
} from "lucide-react"

import { loadProblemText } from "@/api/errors"
import { useRailStore } from "@/runs/rail-store"
import { ComposerDock } from "@/components/composer-dock"
import { LoadProblem } from "@/components/load-problem"
import { Button, buttonVariants } from "@/components/ui/button"
import { Count } from "@/components/ui/count"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { couldNotLoad } from "@/lib/copy"
import { cn } from "@/lib/utils"
import {
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { PhoneHeader } from "@/shell/phone-header"
import { TopRowActions } from "@/shell/top-row-actions"
import { TopRowLead } from "@/shell/top-row-lead"
import {
  TopRowTitle,
  topRowCrumbClass,
  topRowTitleClass,
} from "@/shell/top-row-title"

import { LayoutSwitch } from "./layout-switch"
import { PlaceLink, type ThreadPlace } from "./thread-place"
import { QueuedTurnRow } from "../queued-row"
import type { ReuseText } from "../reuse-text"
import { ThreadFeed } from "./thread-feed"
import { ThreadComposer } from "./thread-composer"
import {
  ResolveButton,
  ThreadActionButtons,
  useThreadControls,
  type ThreadControls,
} from "./thread-controls"
import { ThreadEvidence } from "./thread-evidence"
import { closeThreadList } from "./thread-list-store"
import {
  isPaused,
  tabAriaLabel,
  tabCounts,
  threadStatusLine,
  threadTitle,
  threadWorking,
  type ThreadTab,
} from "./thread-model"
import { ThreadTrace } from "./thread-trace"
import { useThread, type ThreadState } from "./use-thread"

type Placement = "pane" | "centre" | "phone"

export type PanelToggle = {
  label: string
  shown: boolean
  count?: number
  onToggle: () => void
}

type TracePanelToggle = {
  runId: string | undefined
  onOpen: (runId: string) => void
  onClose: () => void
}

type ViewProps = {
  chatId: string
  threadId: string
  placement: Placement
  place: ThreadPlace
  parentLabel: string
  backLabel?: string | undefined
  onClose?: () => void
  back?: { label: string; onBack: () => void } | undefined
  headingId?: string
  headingRef?: Ref<HTMLHeadingElement>
  panel?: PanelToggle | undefined
  split?: boolean | undefined
  tracePanel?: TracePanelToggle | undefined
  quote?: ReactNode
  wake?: ((request: ObservebaseRequest | undefined) => ReactNode) | undefined
  ask?: ((runId: string) => ReactNode) | undefined
  tab?: ThreadTab | undefined
  onTab?: ((tab: ThreadTab) => void) | undefined
}

const tabLabels: Record<ThreadTab, string> = {
  thread: "Thread",
  trace: "Trace",
  evidence: "Evidence",
}

const allTabs: readonly ThreadTab[] = ["thread", "trace", "evidence"]
const tabsBesideTrace: readonly ThreadTab[] = ["thread", "evidence"]

function ThreadMissing({
  state,
  threadId,
}: {
  state: ThreadState
  threadId: string
}) {
  const { query } = state
  if (query.isError && query.data === undefined) {
    return (
      <LoadProblem
        title={couldNotLoad("this thread")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  if (query.isPending || query.hasNextPage) {
    return (
      <div aria-busy="true" className="pt-4">
        <Skeleton className="h-24 w-full rounded-card" />
      </div>
    )
  }
  return (
    <p data-thread={threadId} className="pt-4 text-sm">
      Thread not found
    </p>
  )
}

function ThreadTabsBody({
  chatId,
  threadId,
  placement,
  state,
  controls,
  tab: wantedTab,
  onTab,
  tracePanel,
  wake,
  ask,
  place,
}: {
  wake: ReactNode
  ask: ViewProps["ask"]
  chatId: string
  threadId: string
  placement: Placement
  place: ThreadPlace
  state: ThreadState
  controls: ThreadControls
  tab: ThreadTab
  onTab: (tab: ThreadTab) => void
  tracePanel: TracePanelToggle | undefined
}) {
  const { request } = state
  const takesReply =
    !state.readOnly &&
    (place.kind !== "agent" ||
      state.root?.thread?.question?.agent.kind === "a2a")
  const [tracedId, setTracedId] = useState<string | null>(null)
  const traced = useQuery({
    ...observebaseRequestQuery(tracedId ?? ""),
    enabled: tracedId !== null,
    retry: false,
  }).data
  const counts = tabCounts(
    state.root?.thread?.replies ?? state.posted.length + state.chatPostedTotal,
    request,
    tracedId === null ? request : traced
  )
  const reuse = useRef<ReuseText | null>(null)
  const handBack = (text: string) => reuse.current?.(text)
  const waiting = state.queued
  const pick = useRailStore((store) => store.pick)
  const cite = (run: string, evidenceId: string) => {
    pick(run, evidenceId)
    onTab("evidence")
  }
  const tabs = tracePanel === undefined ? allTabs : tabsBesideTrace
  const tab = tabs.includes(wantedTab) ? wantedTab : "thread"
  const openTrace = (runId: string) => {
    if (tracePanel !== undefined) {
      tracePanel.onOpen(runId)
      return
    }
    setTracedId(runId)
    onTab("trace")
  }
  const centre = placement === "centre"
  const gutter = placement === "pane" ? "overflow-auto px-5" : ""
  return (
    <>
      <Tabs
        value={tab}
        onValueChange={(next) => {
          const found = tabs.find((entry) => entry === next)
          if (found === undefined) return
          setTracedId(null)
          onTab(found)
        }}
        className="min-h-0 flex-1 gap-0"
      >
        <div
          className={cn(
            "flex flex-none items-center justify-between gap-2",
            placement === "pane" && "mx-5 mb-2.5"
          )}
        >
          <TabsList className={placement === "phone" ? "w-full" : undefined}>
            {tabs.map((entry) => (
              <TabsTrigger
                key={entry}
                value={entry}
                aria-label={tabAriaLabel(
                  tabLabels[entry],
                  entry,
                  counts[entry]
                )}
                className={placement === "phone" ? "flex-1" : undefined}
              >
                {tabLabels[entry]}
                {counts[entry] > 0 ? <Count value={counts[entry]} /> : null}
              </TabsTrigger>
            ))}
          </TabsList>
          {tracePanel === undefined || request === undefined ? null : (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              aria-pressed={tracePanel.runId !== undefined}
              className={cn(tracePanel.runId !== undefined && "bg-muted")}
              onClick={() =>
                tracePanel.runId === undefined
                  ? tracePanel.onOpen(request.id)
                  : tracePanel.onClose()
              }
            >
              <PanelRightIcon aria-hidden="true" />
              Trace
              {counts.trace > 0 ? <Count value={counts.trace} /> : null}
            </Button>
          )}
        </div>
        <TabsContent
          value="thread"
          className={cn("min-h-0 flex-1 py-2", gutter)}
        >
          {wake}
          <ThreadFeed
            chatId={chatId}
            threadId={threadId}
            layout={placement}
            state={state}
            queued={waiting}
            onHandBack={handBack}
            onCite={cite}
            onOpenTrace={openTrace}
            onRerun={controls.afterRerun}
          />
        </TabsContent>
        <TabsContent
          value="trace"
          className={cn("min-h-0 flex-1 overflow-auto py-2", gutter)}
        >
          <ThreadTrace latest={request} runId={tracedId} onCite={cite} />
          {waiting === null ? null : (
            <QueuedTurnRow
              chatId={chatId}
              queued={waiting}
              onHandBack={handBack}
            />
          )}
        </TabsContent>
        <TabsContent
          value="evidence"
          className={cn("min-h-0 flex-1 overflow-auto py-2", gutter)}
        >
          <ThreadEvidence request={request} answered={state.answered} />
        </TabsContent>
      </Tabs>
      {!takesReply ? (
        ask === undefined || request === undefined ? null : (
          <ComposerDock inPane={placement === "pane"}>
            {ask(request.id)}
          </ComposerDock>
        )
      ) : (
        <ComposerDock inPane={placement === "pane"}>
          <ThreadComposer
            chatId={chatId}
            threadId={threadId}
            place={place}
            state={state}
            reuse={reuse}
            size={centre ? "full" : "line"}
            placeholder={
              centre
                ? threadWorking(request)
                  ? "Reply, or add something for the agent to check"
                  : "Reply in this thread"
                : "Reply in this thread"
            }
          />
        </ComposerDock>
      )}
    </>
  )
}

function PaneHeader({
  headingId,
  headingRef,
  title,
  controls,
  place,
  back,
  split,
  onClose,
}: {
  headingId: string | undefined
  headingRef: Ref<HTMLHeadingElement> | undefined
  title: string
  back: ViewProps["back"]
  split: boolean | undefined
  controls: ThreadControls
  place: ThreadPlace
  onClose: (() => void) | undefined
}) {
  return (
    <header
      className={cn(
        "mb-2.5 flex min-h-[50px] flex-none items-center gap-2 border-b pr-3",
        back === undefined ? "pl-5" : "pl-3"
      )}
    >
      {back === undefined ? null : (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={back.label}
          title={back.label}
          onClick={back.onBack}
        >
          <ArrowLeftIcon aria-hidden="true" />
        </Button>
      )}
      <h2
        id={headingId}
        ref={headingRef}
        tabIndex={-1}
        title={title}
        className="min-w-0 flex-1 truncate text-sm font-semibold outline-none"
      >
        {title}
      </h2>
      <ResolveButton controls={controls} size="sm" />
      {split === undefined ? null : <LayoutSwitch split={split} />}
      <PlaceLink
        place={place}
        to="expand"
        aria-label="Open as a page"
        title="Open as a page"
        className={cn(buttonVariants({ variant: "ghost", size: "icon-sm" }))}
      >
        <Maximize2Icon aria-hidden="true" />
      </PlaceLink>
      {onClose === undefined ? null : (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label="Close thread"
          title="Close thread"
          onClick={onClose}
        >
          <XIcon aria-hidden="true" />
        </Button>
      )}
    </header>
  )
}

function CentreHeader({
  state,
  place,
  parentLabel,
  backLabel,
  controls,
  panel,
  split,
}: {
  state: ThreadState
  place: ThreadPlace
  parentLabel: string
  backLabel: string
  controls: ThreadControls
  panel: PanelToggle | undefined
  split: boolean | undefined
}) {
  const { root, request, rootRequest } = state
  const title = root === undefined ? "" : threadTitle(root, rootRequest)
  return (
    <>
      <TopRowLead>
        <PlaceLink
          place={place}
          to="back"
          aria-label={backLabel}
          className={cn(
            buttonVariants({ variant: "ghost", size: "icon-xs" }),
            "mr-1 -ml-1.5"
          )}
        >
          <ArrowLeftIcon aria-hidden="true" />
        </PlaceLink>
      </TopRowLead>
      <TopRowTitle>
        <PlaceLink
          place={place}
          to="parent"
          onClick={closeThreadList}
          className={cn(
            topRowCrumbClass,
            "rounded-control text-13 text-muted-foreground no-underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
          )}
        >
          {parentLabel}
        </PlaceLink>
        <span aria-hidden="true" className="shrink-0 text-muted-foreground">
          /
        </span>
        <span aria-current="page" className={topRowTitleClass}>
          {title}
        </span>
      </TopRowTitle>
      <TopRowActions>
        <ThreadActionButtons request={request} controls={controls} />
        {split === undefined ? null : <LayoutSwitch split={split} />}
        {panel === undefined ? null : (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            aria-pressed={panel.shown}
            aria-label={`${panel.label} panel, ${panel.shown ? "shown" : "hidden"}`}
            className={cn(panel.shown && "bg-muted")}
            onClick={panel.onToggle}
          >
            <PanelRightIcon aria-hidden="true" />
            {panel.label}
            {panel.count ? <Count value={panel.count} /> : null}
          </Button>
        )}
      </TopRowActions>
    </>
  )
}

function PhoneBar({
  place,
  parentLabel,
  backLabel,
  controls,
}: {
  place: ThreadPlace
  parentLabel: string
  backLabel: string
  controls: ThreadControls
}) {
  const { actions } = controls
  return (
    <PhoneHeader>
      <header className="sticky top-0 z-10 hidden h-[52px] flex-none items-center gap-1 border-b bg-background px-2 narrow:flex">
        <PlaceLink
          place={place}
          to="back"
          aria-label={backLabel}
          className={cn(
            buttonVariants({ variant: "ghost", size: "icon-touch" })
          )}
        >
          <ArrowLeftIcon aria-hidden="true" className="size-5" />
        </PlaceLink>
        <div className="min-w-0 flex-1">
          <div className="text-[15px] font-semibold">Thread</div>
          <div className="truncate text-xs text-muted-foreground">
            in {parentLabel}
          </div>
        </div>
        {actions.resolve || actions.reopen ? (
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button variant="ghost" size="icon-touch" aria-label="More" />
              }
            >
              <EllipsisIcon aria-hidden="true" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-max">
              <DropdownMenuItem
                onClick={actions.resolve ? controls.resolve : controls.reopen}
              >
                {actions.resolve ? "Resolve" : "Reopen"}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        ) : null}
      </header>
    </PhoneHeader>
  )
}

const frameClass: Record<Placement, string> = {
  pane: "contents",
  centre: "mx-auto flex min-h-full w-full max-w-[820px] flex-col",
  phone: "flex min-h-full flex-col",
}

export function ThreadView({
  chatId,
  threadId,
  placement,
  place,
  parentLabel,
  backLabel = `Back to ${parentLabel}`,
  onClose,
  back,
  headingId,
  headingRef,
  panel,
  split,
  tracePanel,
  quote,
  wake,
  ask,
  tab: shownTab,
  onTab,
}: ViewProps) {
  const state = useThread(chatId, threadId)
  const controls = useThreadControls(chatId, threadId, state)
  const [ownTab, setOwnTab] = useState<ThreadTab>("thread")
  const tab = shownTab ?? ownTab
  const setTab = onTab ?? setOwnTab
  const { root, request } = state
  const body: ReactNode =
    root === undefined ? (
      <ThreadMissing state={state} threadId={threadId} />
    ) : (
      <ThreadTabsBody
        chatId={chatId}
        threadId={threadId}
        placement={placement}
        place={place}
        state={state}
        controls={controls}
        tab={tab}
        onTab={setTab}
        tracePanel={tracePanel}
        wake={placement === "centre" ? wake?.(request) : null}
        ask={ask}
      />
    )
  const centre = placement === "centre"
  const title = root === undefined ? "" : threadTitle(root, state.rootRequest)
  return (
    <div data-shown-thread={threadId} className={frameClass[placement]}>
      {placement === "pane" ? (
        <PaneHeader
          headingId={headingId}
          headingRef={headingRef}
          title={title || "Thread"}
          back={back}
          split={split}
          controls={controls}
          place={place}
          onClose={onClose}
        />
      ) : centre ? (
        <CentreHeader
          state={state}
          place={place}
          parentLabel={parentLabel}
          backLabel={backLabel}
          controls={controls}
          panel={panel}
          split={split}
        />
      ) : (
        <PhoneBar
          place={place}
          parentLabel={parentLabel}
          backLabel={backLabel}
          controls={controls}
        />
      )}
      {!centre || root === undefined ? null : (
        <div className="py-1 pb-2">
          <p className="flex items-center gap-2 text-xs text-muted-foreground">
            {threadWorking(request) && !isPaused(request) ? (
              <span
                aria-hidden="true"
                className="size-2 flex-none rounded-full bg-primary motion-safe:animate-pulse"
              />
            ) : null}
            {threadStatusLine(root, request)}
          </p>
          <h1 className="mt-1 mb-3 text-xl leading-[1.3] font-semibold">
            {title}
          </h1>
        </div>
      )}
      {quote === undefined || quote === null ? null : (
        <div className={cn("flex-none", placement === "pane" && "px-5")}>
          {quote}
        </div>
      )}
      {body}
    </div>
  )
}
