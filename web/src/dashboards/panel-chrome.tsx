import { useId, type ReactNode } from "react"
import {
  ClockIcon,
  InfoIcon,
  LinkIcon,
  LoaderCircleIcon,
  TriangleAlertIcon,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { withOccurrenceKeys } from "@/lib/occurrence-keys"
import { cn } from "@/lib/utils"
import { useDraftTitle } from "@/panel-editor/draft-title"
import type { ResolvedLink } from "@/panels/field-config"
import { PanelErrorState } from "@/panels/panel-error"
import { PanelSkeleton } from "@/panels/panel-skeleton"
import { isDataPanel, panelTitle, type LayoutPanel } from "@/spec"

import { anchorProps, NewTabMark } from "./dashboard-links"
import { PanelMoveHandle, PanelMoveHint } from "./edit/panel-move-handle"
import { hiddenUnderHoverActions } from "./panel-hover-actions"
import { panelProblem } from "./panel-problem"
import type { SeriesCap } from "./series-cap"
import { timeOverrideLabel } from "./time-override"

export type PanelState = "loading" | "ready" | "empty" | "error" | "unsupported"

export const panelHeaderHeight = 39
export const panelBorderWidth = 1
const noticeRowHeight = 24

export function panelBodySize(
  width: number,
  height: number,
  notice = false,
  header = true
) {
  return {
    width: Math.max(0, width - 2 * panelBorderWidth),
    height: Math.max(
      0,
      height -
        (header ? panelHeaderHeight : 0) -
        2 * panelBorderWidth -
        (notice ? noticeRowHeight : 0)
    ),
  }
}

export function showsNoticeRow(state: PanelState, notice: string | undefined) {
  return notice !== undefined && (state === "ready" || state === "empty")
}

function PanelProblemState({
  error,
  onRetry,
}: {
  error: unknown
  onRetry: (() => void) | undefined
}) {
  const problem = panelProblem(error)
  if (problem.empty) {
    return (
      <div className="flex size-full flex-col items-center justify-center gap-1 p-3 text-center">
        <p className="text-sm text-muted-foreground">{problem.title}</p>
        <p className="line-clamp-3 text-xs text-muted-foreground">
          {problem.message}
        </p>
      </div>
    )
  }
  return (
    <PanelErrorState
      title={problem.title}
      message={problem.message}
      {...(problem.retry && onRetry !== undefined ? { onRetry } : {})}
    />
  )
}

type Props = {
  panel: LayoutPanel
  state: PanelState
  error?: unknown
  refreshing?: boolean | undefined
  notice?: string | undefined
  onRetry?: (() => void) | undefined
  mark?: ReactNode | undefined
  badge?: ReactNode | undefined
  links?: ResolvedLink[] | undefined
  menu?: ReactNode | undefined
  datasourceLabel?: string | undefined
  seriesCap?: SeriesCap | null | undefined
  editing?: boolean | undefined
  highlighted?: boolean | undefined
  selected?: boolean | undefined
  onSelect?: (() => void) | undefined
  dragHandle?: boolean | undefined
  arrangeable?: boolean | undefined
  grabbable?: boolean | undefined
  repeatOf?: string | undefined
  headerHidden?: boolean | undefined
  children?: ReactNode | undefined
}

function PanelTitle({
  id,
  title,
  onSelect,
  selected,
  hidden,
  grabbable,
}: {
  id: string
  title: string
  onSelect: (() => void) | undefined
  selected: boolean
  hidden: boolean
  grabbable: boolean
}) {
  const selectable = onSelect !== undefined && !hidden
  return (
    <h2
      id={id}
      title={title}
      aria-label={selectable ? title : undefined}
      className={cn(
        "min-w-0 text-13 font-semibold",
        !selectable && "truncate",
        hidden && "sr-only"
      )}
    >
      {selectable ? (
        <button
          type="button"
          data-panel-title=""
          aria-pressed={selected}
          aria-label={`Select panel: ${title}`}
          className={cn(
            "block max-w-full truncate rounded-control text-left font-semibold outline-none focus-visible:ring-2 focus-visible:ring-ring",
            grabbable && "cursor-[inherit]"
          )}
          onClick={onSelect}
        >
          {title}
        </button>
      ) : (
        title
      )}
    </h2>
  )
}

function PanelFacts({
  panel,
  datasourceLabel,
  seriesCap,
  editing,
}: Pick<Props, "panel" | "datasourceLabel" | "seriesCap" | "editing">) {
  const timeOverride = isDataPanel(panel) ? timeOverrideLabel(panel) : null
  return (
    <>
      {datasourceLabel ? (
        <span
          className={cn(
            "min-w-0 flex-1 basis-0 truncate text-xs text-muted-foreground @max-[15rem]/panel:hidden",
            hiddenUnderHoverActions
          )}
        >
          {datasourceLabel}
        </span>
      ) : null}
      {timeOverride ? (
        <span
          title={timeOverride.title}
          className="flex min-w-0 items-center gap-1 text-xs text-muted-foreground"
        >
          <ClockIcon aria-hidden="true" className="size-3 shrink-0" />
          <span className="truncate">{timeOverride.text}</span>
        </span>
      ) : null}
      {seriesCap ? (
        <span
          title={seriesCap.title}
          className="min-w-0 truncate text-xs text-muted-foreground"
        >
          {seriesCap.text}
        </span>
      ) : null}
      {editing ? (
        <span className="text-xs font-medium text-foreground">Editing</span>
      ) : null}
    </>
  )
}

function Refreshing() {
  return (
    <span className="flex items-center text-muted-foreground">
      <LoaderCircleIcon className="size-3 motion-safe:animate-spin" />
      <span className="sr-only">Refreshing</span>
    </span>
  )
}

function PanelLinksMenu({
  title,
  links,
}: {
  title: string
  links: readonly ResolvedLink[]
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            size="icon-xs"
            className="text-muted-foreground"
            aria-label={`Panel links: ${title}`}
          />
        }
      >
        <LinkIcon aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-max">
        {withOccurrenceKeys(links, (link) => link.href).map(
          ({ key, item: link }) => (
            <DropdownMenuItem
              key={key}
              render={<a {...anchorProps(link)} />}
              className="justify-between gap-3"
            >
              {link.title}
              {link.newTab ? <NewTabMark /> : null}
            </DropdownMenuItem>
          )
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function PanelDescription({
  title,
  description,
  blankTitle,
}: {
  title: string
  description: string
  blankTitle: "" | undefined
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            size="icon-xs"
            aria-label={`About ${title}`}
            title={blankTitle}
          />
        }
      >
        <InfoIcon />
      </TooltipTrigger>
      <TooltipContent>{description}</TooltipContent>
    </Tooltip>
  )
}

function PanelStateBody({
  panel,
  state,
  error,
  onRetry,
  children,
}: Pick<Props, "panel" | "state" | "error" | "onRetry" | "children">) {
  switch (state) {
    case "loading":
      return <PanelSkeleton />
    case "empty":
      return (
        <div className="flex size-full items-center justify-center text-sm text-muted-foreground">
          {isDataPanel(panel) ? (panel.noValue ?? "No data") : "No data"}
        </div>
      )
    case "error":
      return <PanelProblemState error={error} onRetry={onRetry} />
    case "unsupported":
      return (
        <div className="flex size-full items-center justify-center p-3 text-center text-sm text-muted-foreground">
          This panel type is not shown yet.
        </div>
      )
    case "ready":
      return children
  }
}

function NoticeRow({ notice }: { notice: string | undefined }) {
  return (
    <p
      role="status"
      title={notice}
      style={{ height: noticeRowHeight }}
      className="flex shrink-0 items-center gap-1.5 border-t px-3 text-xs text-muted-foreground"
    >
      <TriangleAlertIcon
        aria-hidden="true"
        className="size-3 shrink-0 text-threshold-warning"
      />
      <span className="truncate">{notice}</span>
    </p>
  )
}

type HeaderProps = Omit<
  Props,
  | "state"
  | "error"
  | "notice"
  | "onRetry"
  | "highlighted"
  | "repeatOf"
  | "children"
> & { titleId: string }

function PanelHeader({
  panel,
  titleId,
  refreshing,
  mark,
  badge,
  links = [],
  menu,
  datasourceLabel,
  seriesCap,
  editing = false,
  selected = false,
  onSelect,
  dragHandle = false,
  arrangeable,
  grabbable = false,
  headerHidden,
}: HeaderProps) {
  const draftTitle = useDraftTitle(editing ? panel.id : null)
  const title = draftTitle ?? panelTitle(panel)
  const titleHidden =
    mark === undefined && isDataPanel(panel) && panel.titleHidden === true
  const blankTitle = grabbable ? "" : undefined
  return (
    <header
      hidden={headerHidden}
      className={cn(
        "relative flex shrink-0 items-center gap-2 pt-[9px] pr-2 pb-1 @max-[15rem]/panel:gap-1",
        dragHandle ? "touch-none pl-1" : "pl-3",
        grabbable &&
          "group/header panel-drag-handle cursor-grab active:cursor-grabbing"
      )}
      style={{ height: panelHeaderHeight }}
    >
      {dragHandle ? (
        <PanelMoveHandle panel={panel} />
      ) : arrangeable ? (
        <PanelMoveHint shown={grabbable} />
      ) : null}
      {mark}
      <PanelTitle
        id={titleId}
        title={title}
        onSelect={onSelect}
        selected={selected}
        hidden={titleHidden}
        grabbable={grabbable}
      />
      <PanelFacts
        panel={panel}
        datasourceLabel={datasourceLabel}
        seriesCap={seriesCap}
        editing={editing}
      />
      <div
        className="relative ml-auto flex items-center gap-0.5"
        title={blankTitle}
      >
        {refreshing ? <Refreshing /> : null}
        {badge}
        {links.length > 0 ? (
          <PanelLinksMenu title={title} links={links} />
        ) : null}
        {panel.description ? (
          <PanelDescription
            title={title}
            description={panel.description}
            blankTitle={blankTitle}
          />
        ) : null}
        {menu}
      </div>
    </header>
  )
}

export function PanelChrome({
  state,
  error,
  notice,
  onRetry,
  highlighted = false,
  repeatOf,
  children,
  ...header
}: Props) {
  const titleId = useId()
  const { panel, editing = false, selected = false } = header
  const emphasized = editing || highlighted
  const transparent = "transparent" in panel && panel.transparent
  return (
    <article
      aria-labelledby={titleId}
      aria-busy={state === "loading"}
      data-panel-id={panel.id}
      data-repeat-of={repeatOf}
      data-state={state}
      data-highlighted={emphasized ? "" : undefined}
      data-selected={selected ? "" : undefined}
      aria-current={selected ? "true" : undefined}
      className={cn(
        "group/panel @container/panel relative flex size-full flex-col overflow-hidden rounded-card border text-card-foreground",
        transparent ? "border-transparent bg-transparent" : "bg-card",
        emphasized &&
          "border-foreground outline outline-1 -outline-offset-1 outline-foreground",
        selected && "ring-2 ring-selection-strong"
      )}
    >
      <PanelHeader {...header} titleId={titleId} />
      <div data-panel-body="" className="min-h-0 flex-1">
        <PanelStateBody
          panel={panel}
          state={state}
          error={error}
          onRetry={onRetry}
        >
          {children}
        </PanelStateBody>
      </div>
      {showsNoticeRow(state, notice) ? <NoticeRow notice={notice} /> : null}
    </article>
  )
}
