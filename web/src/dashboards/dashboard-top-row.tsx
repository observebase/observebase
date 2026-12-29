import {
  Fragment,
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react"
import { flushSync } from "react-dom"
import { Link } from "@tanstack/react-router"
import { SlidersHorizontalIcon } from "lucide-react"

import { useNarrow } from "@/lib/use-narrow"
import { pendingPaneHeading } from "@/components/dock/dock-focus"
import { Button } from "@/components/ui/button"
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet"
import { cn } from "@/lib/utils"
import { TopRowInboxBell } from "@/shell/inbox-bell"

import { CloseControlsProvider } from "./controls-sheet"
import { MovedToolsProvider, type MovedTool } from "./moved-tools"
import { controlsButtonId } from "./pane-openers"
import {
  inMenuOrder,
  nextStep,
  remeasured,
  stepAt,
  stepCount,
  topRowGroup,
  type FitWidths,
  type Movable,
} from "./top-row-fit"

export type Tool =
  | { key: string; row: ReactNode }
  | { key: Movable; row: ReactNode; menu: ReactNode }

type Props = {
  title: string
  folder?: { id: string; title: string } | null
  madeBy: string | null
  views?: string | null
  versionControl: ReactNode
  presence?: ReactNode
  tools: readonly Tool[]
}

function Separator() {
  return (
    <span aria-hidden="true" className="shrink-0 text-muted-foreground">
      /
    </span>
  )
}

function spread(row: Element, widths: readonly number[]): number {
  const shown = widths.filter((width) => width > 0)
  const gap = parseFloat(getComputedStyle(row).columnGap) || 0
  return (
    shown.reduce((sum, width) => sum + width, 0) +
    gap * Math.max(0, shown.length - 1)
  )
}

function inFlow(item: Element): boolean {
  const { position } = getComputedStyle(item)
  return position !== "absolute" && position !== "fixed"
}

function flowWidths(parent: Element, widthOf: (item: Element) => number) {
  return [...parent.children].filter(inFlow).map(widthOf)
}

const givesWay = "data-gives-way"

const truncates = "data-truncates"

function titleItemWidth(item: Element, truncating: boolean): number {
  if (item.hasAttribute(givesWay)) return 0
  const shown = item.getBoundingClientRect().width
  if (!truncating || !item.hasAttribute(truncates)) return shown
  return parseFloat(getComputedStyle(item).minWidth) || shown
}

function naturalWidth(
  header: Element,
  title: Element,
  outer: Element,
  tools: Element,
  truncating: boolean
): number {
  const width = (parent: Element, measure: (item: Element) => number) =>
    spread(parent, flowWidths(parent, measure))
  const titleWidth = width(title, (item) => titleItemWidth(item, truncating))
  const toolsWidth = width(tools, (item) => item.getBoundingClientRect().width)
  const outerWidth = width(outer, (item) =>
    item === tools ? toolsWidth : item.getBoundingClientRect().width
  )
  return width(header, (item) =>
    item === title
      ? titleWidth
      : item === outer
        ? outerWidth
        : item.getBoundingClientRect().width
  )
}

function contentWidth(element: Element): number {
  const style = getComputedStyle(element)
  return (
    element.clientWidth -
    (parseFloat(style.paddingLeft) || 0) -
    (parseFloat(style.paddingRight) || 0)
  )
}

function shownStep(row: HTMLElement, steps: number): number {
  const shown = Number(row.dataset["step"])
  return Number.isInteger(shown) && shown >= 0 && shown < steps ? shown : 0
}

function useToolsStep(
  header: RefObject<HTMLElement | null>,
  title: RefObject<HTMLElement | null>,
  outer: RefObject<HTMLDivElement | null>,
  tools: RefObject<HTMLDivElement | null>,
  measuring: boolean,
  movable: readonly Movable[]
): number {
  const [step, setStep] = useState(0)
  const steps = stepCount(movable)
  const signature = movable.join()
  const shape = useRef({ steps, signature })
  const observeNewItems = useRef(() => {})
  useLayoutEffect(() => {
    shape.current = { steps, signature }
    observeNewItems.current()
  })
  useLayoutEffect(() => {
    const row = header.current
    const crumbs = title.current
    const group = outer.current
    const items = tools.current
    if (
      !measuring ||
      row === null ||
      crumbs === null ||
      group === null ||
      items === null
    )
      return
    let needed: FitWidths = {}
    let neededFor: string | null = null
    const settle = () => {
      const { steps, signature } = shape.current
      if (neededFor !== signature) {
        neededFor = signature
        needed = {}
        if (shownStep(row, steps) !== 0) flushSync(() => setStep(0))
      }
      for (let pass = 0; pass < steps * 2; pass++) {
        const current = shownStep(row, steps)
        const truncating = stepAt(current, []).shortVersion
        needed = remeasured(
          needed,
          current,
          naturalWidth(row, crumbs, group, items, truncating)
        )
        const next = nextStep(current, steps, contentWidth(row), needed)
        if (next === current) return
        flushSync(() => setStep(next))
      }
    }
    const observer = new ResizeObserver(settle)
    const observed = new Set<Element>()
    observeNewItems.current = () => {
      const present = new Set<Element>([
        row,
        ...crumbs.children,
        ...group.children,
        ...items.children,
      ])
      for (const item of observed) {
        if (present.has(item)) continue
        observer.unobserve(item)
        observed.delete(item)
      }
      for (const item of present) {
        if (observed.has(item)) continue
        observed.add(item)
        observer.observe(item)
      }
    }
    observeNewItems.current()
    return () => {
      observer.disconnect()
      observeNewItems.current = () => {}
    }
  }, [header, title, outer, tools, measuring])
  return measuring ? Math.min(step, steps - 1) : 0
}

function ToolDivider() {
  return (
    <span
      aria-hidden="true"
      className="h-[18px] w-px shrink-0 bg-border narrow:hidden"
    />
  )
}

const crumbLinkClass =
  "shrink-0 rounded-sm text-muted-foreground no-underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"

function ParentCrumbs({
  folder,
  collapsed,
}: {
  folder: { id: string; title: string } | null | undefined
  collapsed: boolean
}) {
  if (collapsed) {
    const path = folder ? `Dashboards / ${folder.title}` : "Dashboards"
    return (
      <>
        <Link
          to="/dashboards"
          search={folder ? { folder: folder.id } : {}}
          aria-label={path}
          title={path}
          className={crumbLinkClass}
        >
          …
        </Link>
        <Separator />
      </>
    )
  }
  return (
    <>
      <Link to="/dashboards" className={crumbLinkClass}>
        Dashboards
      </Link>
      <Separator />
      {folder ? (
        <>
          <Link
            to="/dashboards"
            search={{ folder: folder.id }}
            title={folder.title}
            className={cn(crumbLinkClass, "max-w-[24ch] truncate")}
          >
            {folder.title}
          </Link>
          <Separator />
        </>
      ) : null}
    </>
  )
}

export function DashboardTopRow({
  title,
  folder,
  madeBy,
  views,
  versionControl,
  presence,
  tools,
}: Props) {
  const narrow = useNarrow()
  const [controlsOpen, setControlsOpen] = useState(false)
  const closeControls = useCallback(() => setControlsOpen(false), [])
  const headerRef = useRef<HTMLElement>(null)
  const titleRef = useRef<HTMLElement>(null)
  const outerRef = useRef<HTMLDivElement>(null)
  const toolsRef = useRef<HTMLDivElement>(null)
  const movable = inMenuOrder(
    tools.filter((tool) => "menu" in tool).map((tool) => tool.key)
  )
  const step = useToolsStep(
    headerRef,
    titleRef,
    outerRef,
    toolsRef,
    !narrow,
    movable
  )
  const { fit, moved, hideViews, collapseCrumbs, shortVersion } = stepAt(
    step,
    movable
  )
  const lastStep = step === stepCount(movable) - 1
  const wraps = lastStep && !narrow
  const movedKeys = new Set(moved)
  const movedTools: MovedTool[] = tools.flatMap((tool) =>
    "menu" in tool && movedKeys.has(tool.key)
      ? [{ key: tool.key, item: tool.menu }]
      : []
  )
  const shown = tools
    .filter((tool) => !movedTools.some((each) => each.key === tool.key))
    .map((tool) => <Fragment key={tool.key}>{tool.row}</Fragment>)
  return (
    <header
      ref={headerRef}
      data-fit={fit}
      data-version={shortVersion ? "short" : "long"}
      data-step={step}
      className={cn(
        "relative flex min-h-header items-center justify-between gap-x-4 py-[9px] pr-2.5 pl-4 beside-toggle:pl-[52px]",
        wraps && "flex-wrap gap-y-2",
        topRowGroup
      )}
    >
      <nav
        ref={titleRef}
        aria-label="Breadcrumb"
        className={cn(
          "flex min-w-0 flex-nowrap items-center gap-2 text-13",
          wraps ? "flex-[1_1_auto]" : "flex-1"
        )}
      >
        {narrow ? null : (
          <ParentCrumbs folder={folder} collapsed={collapseCrumbs} />
        )}
        <h1
          aria-current="page"
          title={title}
          data-truncates=""
          className={cn(
            "max-w-[40ch] min-w-[8ch] truncate text-13 font-medium",
            !shortVersion && "shrink-0",
            narrow && "sr-only"
          )}
        >
          {title}
        </h1>
        {madeBy && !narrow ? (
          <span
            title={madeBy}
            data-gives-way=""
            className="min-w-0 shrink-[1000] truncate text-xs text-muted-foreground"
          >
            {madeBy}
          </span>
        ) : null}
        {views && !hideViews ? (
          <span
            title={views}
            className="shrink-0 text-xs text-muted-foreground"
          >
            {views}
          </span>
        ) : null}
        {versionControl}
        {presence}
      </nav>
      {narrow ? (
        <Sheet open={controlsOpen} onOpenChange={setControlsOpen}>
          <SheetTrigger
            id={controlsButtonId}
            render={<Button variant="outline" size="sm" />}
          >
            <SlidersHorizontalIcon aria-hidden="true" />
            Controls
          </SheetTrigger>
          <SheetContent
            side="bottom"
            className="max-h-[85svh] overflow-auto"
            finalFocus={() => pendingPaneHeading() ?? true}
          >
            <SheetHeader className="pb-0">
              <SheetTitle>Controls</SheetTitle>
            </SheetHeader>
            <CloseControlsProvider value={closeControls}>
              <div className="flex flex-wrap items-center gap-1.5 px-4 pb-4">
                {shown}
              </div>
            </CloseControlsProvider>
          </SheetContent>
        </Sheet>
      ) : (
        <div
          ref={outerRef}
          className="ml-auto flex max-w-full flex-none items-center gap-1.5"
        >
          <div
            ref={toolsRef}
            className={cn(
              "flex min-w-0 flex-wrap items-center gap-1.5",
              !lastStep && "h-8"
            )}
          >
            <MovedToolsProvider value={movedTools}>{shown}</MovedToolsProvider>
          </div>
          <ToolDivider />
          <TopRowInboxBell />
        </div>
      )}
    </header>
  )
}
