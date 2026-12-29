import { Link } from "@tanstack/react-router"
import { ChevronRightIcon, CompassIcon } from "lucide-react"
import {
  useCallback,
  useMemo,
  useState,
  type ReactNode,
  type RefObject,
} from "react"

import { citeChipClass } from "@/components/cite-chip"
import { Button, buttonVariants } from "@/components/ui/button"
import { useMeasuredWidth } from "@/lib/use-measured-width"
import { cn } from "@/lib/utils"

import {
  panelBodySize,
  panelBorderWidth,
  panelHeaderHeight,
  PanelChrome,
  type PanelState,
} from "@/dashboards/panel-chrome"
import { exploreTarget, type ExploreOpening } from "@/dashboards/explore-link"
import { useInView } from "@/dashboards/use-in-view"
import { maxDataPointsFor } from "@/dashboards/use-panel-data"
import { datasourceTypeOf, useDatasources } from "@/datasources/queries"
import { isRenderable, isStaticPanel } from "@/panels"
import { createFieldResolver, type FieldResolver } from "@/panels/field-config"
import { PanelBody, StaticPanelBody } from "@/panels/panel-body"
import { panelHasData } from "@/panels/panel-has-data"
import { createSharedCursor } from "@/panels/shared-cursor"
import type { PreparedFrame } from "@/panels/transforms"
import {
  isDataPanel,
  panelTitle,
  isRowPanel,
  resolveDatasourceRef,
  type DataPanel,
  type Panel,
} from "@/spec"

import { useAnswerPanelData } from "./queries"
import { traceColumnOverrides } from "./trace-columns"

const noVars = {}

function ignoreRangeSelect() {}

function noSelections(ref: string) {
  return resolveDatasourceRef(ref, {})
}

type EvidenceFold = { open: boolean; onToggle: () => void }

type Props = {
  answerId: string
  panel: Panel
  from: string
  to: string
  height: number
  header?: boolean | undefined
  numeral?: string | undefined
  source?: string | undefined
  highlighted?: boolean | undefined
  fold?: EvidenceFold | undefined
  actions?: ReactNode
}

type AnswerPanelData = ReturnType<typeof useAnswerPanelData>["data"]

function useExploreOpening(
  dataPanel: DataPanel | undefined,
  data: AnswerPanelData,
  { from, to }: { from: string; to: string }
): ExploreOpening | undefined {
  const datasources = useDatasources().data
  const executed = useCallback(
    (ref: string) =>
      data?.meta.queries.find((entry) => entry.ref === ref)?.executed,
    [data]
  )
  const explore = useMemo(
    () =>
      dataPanel === undefined
        ? undefined
        : exploreTarget(
            dataPanel,
            noSelections,
            datasources === undefined
              ? undefined
              : (uid) => datasourceTypeOf(datasources, uid),
            { from, to },
            executed
          ),
    [dataPanel, datasources, from, to, executed]
  )
  return explore !== undefined && "opening" in explore
    ? explore.opening
    : undefined
}

function useColumnOverrides(dataPanel: DataPanel | undefined) {
  const datasources = useDatasources().data
  return useMemo(
    () =>
      dataPanel && datasources
        ? (frames: readonly PreparedFrame[], resolver: FieldResolver) =>
            traceColumnOverrides(dataPanel, frames, datasources, resolver)
        : undefined,
    [dataPanel, datasources]
  )
}

function usePopulated(
  dataPanel: DataPanel | undefined,
  data: AnswerPanelData
): boolean {
  const fields = useMemo(
    () => (dataPanel ? createFieldResolver(dataPanel, noVars) : undefined),
    [dataPanel]
  )
  return useMemo(
    () =>
      dataPanel !== undefined &&
      fields !== undefined &&
      data !== undefined &&
      panelHasData(dataPanel, data.frames, fields),
    [dataPanel, fields, data]
  )
}

function useWanted(element: RefObject<HTMLElement | null>, open: boolean) {
  const { seen } = useInView(element)
  const [wanted, setWanted] = useState(false)
  if (open && seen && !wanted) setWanted(true)
  return wanted
}

function EvidenceMenu({
  panel,
  fold,
  opening,
  actions,
}: Pick<Props, "panel" | "fold" | "actions"> & {
  opening: ExploreOpening | undefined
}) {
  return (
    <>
      {fold === undefined ? null : (
        <Button
          type="button"
          size="icon-xs"
          aria-label={panelTitle(panel)}
          aria-expanded={fold.open}
          className="relative text-muted-foreground after:absolute after:-inset-1 not-hover:aria-expanded:bg-transparent narrow:after:-inset-2.5"
          onClick={fold.onToggle}
        >
          <ChevronRightIcon
            aria-hidden="true"
            className={cn(
              "motion-safe:transition-transform motion-safe:duration-(--duration-fast)",
              fold.open && "rotate-90"
            )}
          />
        </Button>
      )}
      {opening === undefined ? null : (
        <Link
          {...opening.target}
          title={opening.label}
          className={cn(
            buttonVariants({ variant: "ghost", size: "xs" }),
            "text-muted-foreground"
          )}
        >
          <CompassIcon aria-hidden="true" />
          <span className="@max-[24rem]/panel:sr-only">Open in Explore</span>
        </Link>
      )}
      {actions}
    </>
  )
}

function EvidenceBody({
  answerId,
  panel,
  data,
  size,
  from,
  to,
}: Pick<Props, "answerId" | "panel" | "from" | "to"> & {
  data: AnswerPanelData
  size: { width: number; height: number }
}) {
  const [cursor] = useState(createSharedCursor)
  const dataPanel = isDataPanel(panel) ? panel : undefined
  const columnOverrides = useColumnOverrides(dataPanel)
  if (dataPanel !== undefined) {
    if (data === undefined) return null
    return (
      <PanelBody
        panel={dataPanel}
        data={data}
        width={size.width}
        height={size.height}
        stateScope={`answer:${answerId}`}
        cursor={cursor}
        onTimeRangeSelect={ignoreRangeSelect}
        vars={noVars}
        timezone={undefined}
        from={from}
        to={to}
        {...(columnOverrides === undefined ? {} : { columnOverrides })}
      />
    )
  }
  if (!isStaticPanel(panel)) return null
  return (
    <StaticPanelBody
      panel={panel}
      width={size.width}
      height={size.height}
      vars={noVars}
      from={from}
      to={to}
    />
  )
}

function evidenceState(
  panel: Panel,
  open: boolean,
  query: ReturnType<typeof useAnswerPanelData>,
  populated: boolean
): PanelState {
  if (!open) return "ready"
  if (!isRenderable(panel.type)) return "unsupported"
  if (!isDataPanel(panel)) return "ready"
  if (query.data) return populated ? "ready" : "empty"
  return query.isError ? "error" : "loading"
}

export function EvidencePanel({
  answerId,
  panel,
  from,
  to,
  height,
  header = true,
  numeral,
  source,
  highlighted,
  fold,
  actions,
}: Props) {
  const open = fold?.open ?? true
  const { width, mounted, containerRef } = useMeasuredWidth()
  const wanted = useWanted(containerRef, open)
  const dataPanel = isDataPanel(panel) ? panel : undefined
  const body = panelBodySize(
    Math.floor(width),
    Math.floor(height),
    false,
    header
  )
  const query = useAnswerPanelData({
    answerId,
    panel,
    maxDataPoints: maxDataPointsFor(panel, body.width),
    enabled:
      dataPanel !== undefined && isRenderable(panel.type) && mounted && wanted,
  })
  const opening = useExploreOpening(dataPanel, query.data, { from, to })
  const populated = usePopulated(dataPanel, query.data)

  if (isRowPanel(panel)) return null

  return (
    <div
      ref={containerRef}
      style={{
        height: open ? height : panelHeaderHeight + 2 * panelBorderWidth,
      }}
      className="w-full"
    >
      {mounted ? (
        <PanelChrome
          panel={panel}
          state={evidenceState(panel, open, query, populated)}
          error={query.error}
          refreshing={open && query.isFetching && query.data !== undefined}
          onRetry={() => void query.refetch()}
          headerHidden={!header}
          highlighted={highlighted}
          datasourceLabel={source}
          mark={
            numeral === undefined ? undefined : (
              <span
                aria-hidden="true"
                className={cn(citeChipClass, "shrink-0")}
              >
                {numeral}
              </span>
            )
          }
          menu={
            <EvidenceMenu
              panel={panel}
              fold={fold}
              opening={opening}
              actions={actions}
            />
          }
        >
          {open ? (
            <EvidenceBody
              answerId={answerId}
              panel={panel}
              data={query.data}
              size={body}
              from={from}
              to={to}
            />
          ) : null}
        </PanelChrome>
      ) : null}
    </div>
  )
}
