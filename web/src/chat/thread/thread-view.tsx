import { useEffect, useRef, type ReactNode, type Ref } from "react"
import {
  ArrowLeftIcon,
  EllipsisIcon,
  Maximize2Icon,
  PanelRightIcon,
  XIcon,
} from "lucide-react"

import { loadProblemText } from "@/api/errors"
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
import { couldNotLoad } from "@/lib/copy"
import { cn } from "@/lib/utils"
import type { ObservebaseRequest } from "@/observebase/queries"
import { evidenceItems } from "@/runs/claims-model"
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
import type { ReuseText } from "../reuse-text"
import { aimRun } from "../run-panel/run-target"
import { ThreadFeed } from "./thread-feed"
import { ThreadComposer } from "./thread-composer"
import {
  ResolveButton,
  ThreadActionButtons,
  useThreadControls,
  type ThreadControls,
} from "./thread-controls"
import { closeThreadList } from "./thread-list-store"
import {
  isPaused,
  threadStatusLine,
  threadTitle,
  threadWorking,
} from "./thread-model"
import { useThread, type ThreadState } from "./use-thread"

type Placement = "pane" | "centre" | "phone"

export type TraceOpening = "trace" | "evidence"

export type PanelToggle = {
  label: string
  shown: boolean
  count?: number
  onToggle: () => void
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
  onOpenTrace: (runId: string) => void
  opensAt?: TraceOpening | undefined
  quote?: ReactNode
  wake?: ((request: ObservebaseRequest | undefined) => ReactNode) | undefined
  ask?: ((runId: string) => ReactNode) | undefined
}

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

function useOpenAtOnce(
  opensAt: ViewProps["opensAt"],
  request: ObservebaseRequest | undefined,
  onOpenTrace: (runId: string) => void
) {
  const opened = useRef(false)
  useEffect(() => {
    if (opensAt === undefined || request === undefined || opened.current) return
    opened.current = true
    const evidence =
      request.finding === null ? [] : evidenceItems(request.finding)
    aimRun(
      request.id,
      opensAt === "evidence" ? (evidence[0]?.id ?? null) : null
    )
    onOpenTrace(request.id)
  }, [opensAt, request, onOpenTrace])
}

function ThreadBody({
  chatId,
  threadId,
  placement,
  state,
  controls,
  onOpenTrace,
  opensAt,
  wake,
  ask,
  place,
}: Pick<
  ViewProps,
  | "ask"
  | "chatId"
  | "threadId"
  | "placement"
  | "place"
  | "onOpenTrace"
  | "opensAt"
> & {
  wake: ReactNode
  state: ThreadState
  controls: ThreadControls
}) {
  const { request } = state
  const takesReply =
    !state.readOnly &&
    (place.kind !== "agent" ||
      state.root?.thread?.question?.agent.kind === "a2a")
  const reuse = useRef<ReuseText | null>(null)
  useOpenAtOnce(opensAt, request, onOpenTrace)
  const centre = placement === "centre"
  return (
    <>
      <div
        className={cn(
          "min-h-0 flex-1 py-2",
          placement === "pane" && "overflow-auto px-5"
        )}
      >
        {wake}
        <ThreadFeed
          chatId={chatId}
          threadId={threadId}
          layout={placement}
          state={state}
          queued={state.queued}
          onHandBack={(text) => reuse.current?.(text)}
          onOpenTrace={onOpenTrace}
          onRerun={controls.afterRerun}
        />
      </div>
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
        "mb-2.5 flex h-header flex-none items-center gap-2 pr-3 narrow:h-header-phone",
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
      <header className="sticky top-0 z-10 hidden h-header-phone flex-none items-center gap-1 bg-background px-2 narrow:flex">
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
  onOpenTrace,
  opensAt,
  quote,
  wake,
  ask,
}: ViewProps) {
  const state = useThread(chatId, threadId)
  const controls = useThreadControls(chatId, threadId, state)
  const { root, request } = state
  const body: ReactNode =
    root === undefined ? (
      <ThreadMissing state={state} threadId={threadId} />
    ) : (
      <ThreadBody
        chatId={chatId}
        threadId={threadId}
        placement={placement}
        place={place}
        state={state}
        controls={controls}
        onOpenTrace={onOpenTrace}
        opensAt={opensAt}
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
