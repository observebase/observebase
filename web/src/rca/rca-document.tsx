import { useMemo, useState, type ReactNode } from "react"
import { type UseQueryResult } from "@tanstack/react-query"

import type { components } from "@/api/schema.gen"
import {
  panelBodySize,
  PanelChrome,
  type PanelState,
} from "@/dashboards/panel-chrome"
import {
  type DatasourceRef,
  DatasourceListProvider,
} from "@/datasources/queries"
import { AnswerMarkdown } from "@/answers/answer-markdown"
import { zoneLabel } from "@/lib/date-format"
import { formatDateTime } from "@/lib/time"
import { useMeasuredWidth } from "@/lib/use-measured-width"
import { frozenCaption } from "@/observations/blocks/block-data"
import {
  blockHeight,
  packRows,
  rowGridClass,
  spanClass,
} from "@/observations/block-rows"
import { isRenderable } from "@/panels"
import { createFieldResolver } from "@/panels/field-config"
import { PanelBody } from "@/panels/panel-body"
import { panelHasData } from "@/panels/panel-has-data"
import { createSharedCursor } from "@/panels/shared-cursor"
import { availableOnPublicLink } from "@/public/supported"
import { isDataPanel, isLayoutPanelShape } from "@/spec"

import type { RcaBlock } from "./queries"

const noDatasources: readonly DatasourceRef[] = []
const noVars = {}
const panelId = "block"

type Snapshot = Extract<RcaBlock, { kind: "snapshot" }>

function ignoreRangeSelect() {}

export type RcaView = {
  title: string
  revision: number
  summary: string | null
  observation_state: components["schemas"]["ObservationState"]
  from: string | null
  to: string | null
  blocks: RcaBlock[]
  publishedBy: string
  created_at: string
  supersededBy: number | null
}

export type UseSnapshot = (
  snapshotId: string
) => UseQueryResult<components["schemas"]["PanelData"], unknown>

function rangeCaption(rca: RcaView): string {
  return rca.from !== null && rca.to !== null
    ? frozenCaption(rca.from, rca.to)
    : "Frozen when published"
}

function FrozenPanel({
  useSnapshot,
  item,
  caption,
}: {
  useSnapshot: UseSnapshot
  item: Snapshot
  caption: string
}) {
  const height = blockHeight(item)
  const { width, mounted, containerRef } = useMeasuredWidth()
  const [cursor] = useState(createSharedCursor)
  const query = useSnapshot(item.snapshot_id)
  const frozen = query.data
  const panel = useMemo(() => {
    const raw = { ...item.panel, id: panelId, title: item.title, queries: [] }
    if (!isLayoutPanelShape(raw)) {
      throw new Error("Server returned an invalid panel")
    }
    return raw
  }, [item.panel, item.title])
  const dataPanel = isDataPanel(panel) ? panel : undefined
  const supported =
    availableOnPublicLink(panel.type) && isRenderable(panel.type)
  const size = panelBodySize(Math.floor(width), Math.floor(height))
  const fields = useMemo(
    () => (dataPanel ? createFieldResolver(dataPanel, noVars) : undefined),
    [dataPanel]
  )
  const populated =
    dataPanel !== undefined &&
    fields !== undefined &&
    frozen !== undefined &&
    panelHasData(dataPanel, frozen.frames, fields)

  let state: PanelState = "loading"
  if (!supported || !dataPanel) state = "unsupported"
  else if (query.isError) state = "error"
  else if (frozen !== undefined) state = populated ? "ready" : "empty"

  return (
    <div className="flex w-full flex-col gap-2">
      <div ref={containerRef} style={{ height }} className="w-full">
        {mounted ? (
          <PanelChrome
            panel={panel}
            state={state}
            error={query.error}
            onRetry={() => void query.refetch()}
          >
            {supported && dataPanel && frozen ? (
              <PanelBody
                panel={dataPanel}
                data={frozen}
                width={size.width}
                height={size.height}
                stateScope={`rca:${item.snapshot_id}`}
                cursor={cursor}
                onTimeRangeSelect={ignoreRangeSelect}
                vars={noVars}
                timezone={undefined}
                from={frozen.meta.from}
                to={frozen.meta.to}
              />
            ) : null}
          </PanelChrome>
        ) : null}
      </div>
      <p className="px-0.5 text-xs text-muted-foreground">{caption}</p>
    </div>
  )
}

function RcaItem({
  useSnapshot,
  item,
  caption,
}: {
  useSnapshot: UseSnapshot
  item: RcaBlock
  caption: string
}) {
  if (item.kind === "text")
    return (
      <AnswerMarkdown
        markdown={item.markdown}
        agent={item.agent_text === true}
      />
    )
  return <FrozenPanel useSnapshot={useSnapshot} item={item} caption={caption} />
}

export function RcaDocument({
  rca,
  useSnapshot,
  newerLink,
}: {
  rca: RcaView
  useSnapshot: UseSnapshot
  newerLink?: ReactNode
}) {
  const caption = rangeCaption(rca)
  const rows = packRows(rca.blocks)
  return (
    <DatasourceListProvider value={noDatasources}>
      <div className="flex flex-col gap-8">
        <div className="flex flex-col gap-3">
          <h1 className="text-[28px] leading-9 font-semibold tracking-[-0.01em]">
            {rca.title}
          </h1>
          <p className="text-13 text-muted-foreground">
            Revision {rca.revision}, published by {rca.publishedBy},{" "}
            {formatDateTime(rca.created_at)}{" "}
            {zoneLabel(Date.parse(rca.created_at))}
          </p>
          {rca.supersededBy === null ? null : (
            <p role="note" className="text-13 font-medium">
              Revision {rca.supersededBy} is newer, so this one may be out of
              date. {newerLink}
            </p>
          )}
          <p className="text-13 font-medium">
            {rca.observation_state === "resolved"
              ? "Resolved"
              : "Open at publish time"}
          </p>
          {rca.summary === null || rca.summary.trim() === "" ? null : (
            <p className="text-[15px]">{rca.summary}</p>
          )}
        </div>
        <ol className="flex flex-col gap-6">
          {rows.map((row, index) => (
            <li key={index} className="@container">
              <div className={rowGridClass}>
                {row.map((item, column) => (
                  <div
                    key={column}
                    className={`min-w-0 ${spanClass[item.width]}`}
                  >
                    <RcaItem
                      useSnapshot={useSnapshot}
                      item={item}
                      caption={caption}
                    />
                  </div>
                ))}
              </div>
            </li>
          ))}
        </ol>
      </div>
    </DatasourceListProvider>
  )
}
