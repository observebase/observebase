import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from "react"
import { SearchIcon, XIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { maxDataPointsFor } from "@/dashboards/use-panel-data"
import { useAnswerPanelData, type Answer } from "@/answers/queries"
import { couldNotLoad } from "@/lib/copy"
import { useMeasuredWidth } from "@/lib/use-measured-width"
import { createFieldResolver } from "@/panels/field-config"
import { PanelBody } from "@/panels/panel-body"
import { panelHasData } from "@/panels/panel-has-data"
import { createSharedCursor } from "@/panels/shared-cursor"
import { useNarrow } from "@/lib/use-narrow"
import { SidePanel } from "@/shell/side-panel"
import type { DataPanel } from "@/spec"

import { EvidenceFigure } from "./claims"
import {
  captionWindow,
  type EvidenceItem,
  type LeadMoment,
} from "./claims-model"
import { useChatPins, useEvidenceZone } from "./evidence-context"
import {
  askAboutEvidence,
  askQuestionLength,
  firstQueryText,
} from "./evidence-rail-model"
import {
  brushAnnotation,
  momentAnnotation,
  type Brush,
} from "./lead-chart-model"
import { useRailStore } from "./rail-store"

const wideChartHeight = 150
const phoneChartHeight = 110
const noVars = {}

function ignoreRangeSelect() {}

function AskAboutRange({
  item,
  query,
  ask,
  onClose,
  onSent,
  trigger,
}: {
  item: EvidenceItem
  query: string | null
  ask: (prompt: string) => Promise<boolean>
  onClose: () => void
  onSent: () => void
  trigger: RefObject<HTMLElement | null>
}) {
  const ids = useId()
  const [question, setQuestion] = useState("")
  const [pending, setPending] = useState(false)
  const hold = useRailStore((state) => state.hold)
  const release = useRailStore((state) => state.release)

  useEffect(() => {
    hold()
    return release
  }, [hold, release])

  async function send() {
    if (pending || question.trim() === "") return
    setPending(true)
    const sent = await ask(askAboutEvidence(item, query, question))
    setPending(false)
    if (sent) onSent()
  }

  const zone = useEvidenceZone()
  const window =
    captionWindow(item.from, item.to, zone) ?? `${item.from} to ${item.to}`
  return (
    <SidePanel
      title={`Ask about ${window}`}
      trigger={trigger}
      closeDisabled={pending}
      onClose={onClose}
      footer={
        <>
          <Button variant="outline" disabled={pending} onClick={onClose}>
            Cancel
          </Button>
          <Button
            type="button"
            focusableWhenDisabled
            disabled={pending || question.trim() === ""}
            aria-busy={pending}
            onClick={() => void send()}
          >
            Ask
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${ids}-question`}>Your question</Label>
        <Textarea
          id={`${ids}-question`}
          value={question}
          maxLength={askQuestionLength}
          rows={4}
          disabled={pending}
          onChange={(event) => setQuestion(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
              event.preventDefault()
              void send()
            }
          }}
        />
      </div>
    </SidePanel>
  )
}

function BrushBar({
  brush,
  askRef,
  onAsk,
  onClear,
}: {
  brush: Brush
  askRef: RefObject<HTMLButtonElement | null>
  onAsk: () => void
  onClear: () => void
}) {
  const zone = useEvidenceZone()
  const window = captionWindow(brush.from, brush.to, zone) ?? ""
  return (
    <div
      role="toolbar"
      aria-label="Selected range"
      className="absolute top-0 left-1/2 z-10 flex -translate-x-1/2 items-center gap-0.5 rounded-control border bg-popover p-0.5 text-13 text-popover-foreground"
    >
      <Button
        ref={askRef}
        type="button"
        variant="ghost"
        size="xs"
        onClick={onAsk}
      >
        <SearchIcon aria-hidden="true" />
        Ask about {window}
      </Button>
      <Button
        type="button"
        size="icon-xs"
        aria-label="Clear the selected range"
        className="text-muted-foreground"
        onClick={onClear}
      >
        <XIcon aria-hidden="true" />
      </Button>
    </div>
  )
}

function ChartBody({
  finding,
  item,
  panel,
  moment,
}: {
  finding: Answer
  item: EvidenceItem
  panel: DataPanel
  moment: LeadMoment | null
}) {
  const { width, mounted, containerRef } = useMeasuredWidth()
  const [cursor] = useState(createSharedCursor)
  const [brush, setBrush] = useState<Brush | null>(null)
  const [asking, setAsking] = useState(false)
  const askRef = useRef<HTMLButtonElement>(null)
  const chat = useChatPins()
  const ask = chat?.ask ?? null
  const chartWidth = Math.floor(width)
  const chartHeight = useNarrow() ? phoneChartHeight : wideChartHeight
  const query = useAnswerPanelData({
    answerId: finding.id,
    panel,
    from: item.from,
    to: item.to,
    maxDataPoints: maxDataPointsFor(panel, chartWidth),
    enabled: mounted,
  })
  const fields = useMemo(() => createFieldResolver(panel, noVars), [panel])
  const populated =
    query.data !== undefined && panelHasData(panel, query.data.frames, fields)
  const annotations = useMemo(
    () =>
      [
        moment === null ? null : momentAnnotation(moment, finding),
        brush === null ? null : brushAnnotation(brush),
      ].filter((entry) => entry !== null),
    [moment, finding, brush]
  )
  const brushable = ask !== null && panel.type === "timeseries"

  return (
    <div
      ref={containerRef}
      className="relative w-full [&_[data-annotation-key]]:hidden"
    >
      {brush === null || ask === null ? null : (
        <BrushBar
          brush={brush}
          askRef={askRef}
          onAsk={() => setAsking(true)}
          onClear={() => setBrush(null)}
        />
      )}
      <div style={{ height: chartHeight }}>
        {!mounted ? null : query.data !== undefined && populated ? (
          <PanelBody
            panel={panel}
            data={query.data}
            width={chartWidth}
            height={chartHeight}
            stateScope={`lead:${finding.id}`}
            cursor={cursor}
            onTimeRangeSelect={
              brushable
                ? (fromMs, toMs) =>
                    setBrush({
                      from: new Date(fromMs).toISOString(),
                      to: new Date(toMs).toISOString(),
                    })
                : ignoreRangeSelect
            }
            vars={noVars}
            timezone={undefined}
            from={item.from}
            to={item.to}
            annotations={annotations}
          />
        ) : (
          <div className="flex h-full items-center justify-center gap-3 text-13 text-muted-foreground">
            {query.data !== undefined ? (
              "No data in this window."
            ) : query.isError ? (
              <>
                <span>{couldNotLoad("the chart")}.</span>
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={() => void query.refetch()}
                >
                  Retry
                </Button>
              </>
            ) : (
              <span role="status">Loading the chart</span>
            )}
          </div>
        )}
      </div>
      {moment === null ? null : (
        <p className="flex items-center gap-1.5 font-mono text-xs text-muted-foreground">
          <span
            aria-hidden="true"
            className="inline-block h-px w-3 bg-threshold-info"
          />
          {moment.label}
        </p>
      )}
      {asking && brush !== null && ask !== null ? (
        <AskAboutRange
          item={{ ...item, from: brush.from, to: brush.to }}
          query={firstQueryText(panel)}
          ask={ask}
          trigger={askRef}
          onClose={() => setAsking(false)}
          onSent={() => {
            setAsking(false)
            setBrush(null)
          }}
        />
      ) : null}
    </div>
  )
}

export function LeadChart({
  finding,
  requestId,
  item,
  panel,
  moment,
  selected,
}: {
  finding: Answer
  requestId: string
  item: EvidenceItem
  panel: DataPanel
  moment: LeadMoment | null
  selected: boolean
}) {
  return (
    <EvidenceFigure
      item={item}
      requestId={requestId}
      selected={selected}
      panel={panel}
      className="gap-2 bg-canvas px-3 py-2.5"
    >
      <ChartBody finding={finding} item={item} panel={panel} moment={moment} />
    </EvidenceFigure>
  )
}
