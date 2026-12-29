import { Link } from "@tanstack/react-router"
import { ChevronRightIcon, CompassIcon } from "lucide-react"
import { useCallback, useMemo, useState, type ReactNode } from "react"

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
import { exploreTarget } from "@/dashboards/explore-link"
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
  const { seen } = useInView(containerRef)
  const [wanted, setWanted] = useState(false)
  if (open && seen && !wanted) setWanted(true)
  const [cursor] = useState(createSharedCursor)
  const dataPanel = isDataPanel(panel) ? panel : undefined
  const supported = !isRowPanel(panel) && isRenderable(panel.type)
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
    enabled: dataPanel !== undefined && supported && mounted && wanted,
  })
  const fields = useMemo(
    () => (dataPanel ? createFieldResolver(dataPanel, noVars) : undefined),
    [dataPanel]
  )
  const datasources = useDatasources().data
  const executed = useCallback(
    (ref: string) =>
      query.data?.meta.queries.find((entry) => entry.ref === ref)?.executed,
    [query.data]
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
  const columnOverrides = useMemo(
    () =>
      dataPanel && datasources
        ? (frames: readonly PreparedFrame[], resolver: FieldResolver) =>
            traceColumnOverrides(dataPanel, frames, datasources, resolver)
        : undefined,
    [dataPanel, datasources]
  )
  const populated = useMemo(
    () =>
      dataPanel !== undefined &&
      fields !== undefined &&
      query.data !== undefined &&
      panelHasData(dataPanel, query.data.frames, fields),
    [dataPanel, fields, query.data]
  )

  if (isRowPanel(panel)) return null

  let state: PanelState = "loading"
  if (!open) state = "ready"
  else if (!supported) state = "unsupported"
  else if (!dataPanel) state = "ready"
  else if (query.data) state = populated ? "ready" : "empty"
  else if (query.isError) state = "error"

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
          state={state}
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
              {explore !== undefined && "opening" in explore ? (
                <Link
                  {...explore.opening.target}
                  title={explore.opening.label}
                  className={cn(
                    buttonVariants({ variant: "ghost", size: "xs" }),
                    "text-muted-foreground"
                  )}
                >
                  <CompassIcon aria-hidden="true" />
                  <span className="@max-[24rem]/panel:sr-only">
                    Open in Explore
                  </span>
                </Link>
              ) : null}
              {actions}
            </>
          }
        >
          {open && dataPanel && query.data ? (
            <PanelBody
              panel={dataPanel}
              data={query.data}
              width={body.width}
              height={body.height}
              stateScope={`answer:${answerId}`}
              cursor={cursor}
              onTimeRangeSelect={ignoreRangeSelect}
              vars={noVars}
              timezone={undefined}
              from={from}
              to={to}
              {...(columnOverrides === undefined ? {} : { columnOverrides })}
            />
          ) : null}
          {open && isStaticPanel(panel) && supported ? (
            <StaticPanelBody
              panel={panel}
              width={body.width}
              height={body.height}
              vars={noVars}
              from={from}
              to={to}
            />
          ) : null}
        </PanelChrome>
      ) : null}
    </div>
  )
}
