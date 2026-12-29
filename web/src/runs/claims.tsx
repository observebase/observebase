import { useContext, useMemo, useState, type ReactNode } from "react"
import { CheckIcon, EyeIcon } from "lucide-react"

import type { components } from "@/api/schema.gen"
import { useQuery } from "@tanstack/react-query"

import { TruncatedText } from "@/components/data-grid/truncated-text"
import { datasourcesQuery } from "@/datasources/queries"
import { describeRange } from "@/lib/time"
import { citeButtonClass, citeChipClass } from "@/components/cite-chip"
import { FigureText } from "@/answers/figure-text"
import { cn } from "@/lib/utils"
import type { Panel } from "@/spec"

import {
  captionWindow,
  claimEvidenceLabel,
  claimParts,
  datasourceNames,
  evidenceNumeral,
  leadParts,
  notCheckedLine,
  panelDatasource,
  refusedText,
  strengthText,
  type EvidenceItem,
  type TextPart,
} from "./claims-model"
import { EvidenceActions } from "./evidence-actions"
import {
  RunEvidenceContext,
  useEvidenceTarget,
  useEvidenceZone,
  useRailPicked,
} from "./evidence-context"
import { evidenceDataPanel, railFigureId } from "./evidence-rail-model"
import { evidenceElementId } from "./run-record"

type Finding = components["schemas"]["Finding"]

export function revealElement(elementId: string) {
  requestAnimationFrame(() => {
    const element = document.getElementById(elementId)
    if (element === null) return
    element.scrollIntoView({ block: "nearest" })
    element.focus({ preventScroll: true })
  })
}

export function revealEvidence(requestId: string, evidenceId: string) {
  revealElement(evidenceElementId(requestId, evidenceId))
}

export function RichText({ parts }: { parts: readonly TextPart[] }) {
  return parts.map((part, index) =>
    part.kind === "figure" ? (
      <strong key={index} className="font-mono text-13 font-semibold">
        <FigureText text={part.text} />
      </strong>
    ) : part.kind === "code" ? (
      <code
        key={index}
        className="rounded-chip bg-muted px-1 font-mono text-[0.9em]"
      >
        {part.text}
      </code>
    ) : (
      <span key={index}>
        <FigureText text={part.text} />
      </span>
    )
  )
}

function CiteChip({
  id,
  items,
  pressed,
  onPick,
}: {
  id: string
  items: readonly EvidenceItem[]
  pressed?: boolean | undefined
  onPick: (evidenceId: string) => void
}) {
  const label = claimEvidenceLabel(id, items)
  const title = items.find((item) => item.id === id)?.title
  return (
    <button
      type="button"
      aria-pressed={pressed}
      aria-label={
        title === undefined
          ? `Evidence ${label}`
          : `Evidence ${label}: ${title}`
      }
      onClick={() => onPick(id)}
      className={cn(citeButtonClass, "ml-1 align-[0.1em]")}
    >
      {evidenceNumeral(label)}
    </button>
  )
}

export function CiteChips({
  evidence,
  items,
  onPick,
}: {
  evidence: readonly string[]
  items: readonly EvidenceItem[]
  onPick: (evidenceId: string) => void
}) {
  const target = useEvidenceTarget(null, onPick)
  return evidence.map((id) => (
    <CiteChip
      key={id}
      id={id}
      items={items}
      pressed={target.selected === id}
      onPick={target.onPick}
    />
  ))
}

export function LeadSentence({
  lead,
  finding,
}: {
  lead: string
  finding: Pick<Finding, "claims">
}) {
  const parts = useMemo(
    () => leadParts(lead, finding.claims ?? []),
    [lead, finding.claims]
  )
  return (
    <p className="text-[15px] leading-[1.55] wrap-anywhere">
      <RichText parts={parts} />
    </p>
  )
}

export function Claims({
  claims,
  items,
  selected: ownSelected,
  onPick: ownPick,
}: {
  claims: components["schemas"]["FindingClaim"][]
  items: readonly EvidenceItem[]
  selected: string | null
  onPick: (evidenceId: string) => void
}) {
  const { selected, onPick } = useEvidenceTarget(ownSelected, ownPick)
  const [claimPicked, setClaimPicked] = useState<number | null>(null)
  return (
    <ul
      aria-label="Claims"
      className="flex list-disc flex-col pl-4 text-sm leading-[1.55] marker:text-foreground"
    >
      {claims.map((claim, index) => {
        const tinted =
          claimPicked === index &&
          selected !== null &&
          claim.evidence.includes(selected)
        return (
          <li
            key={index}
            aria-current={tinted || undefined}
            className={cn(
              "-mx-1.5 rounded-control px-1.5 py-[7px] wrap-anywhere",
              tinted && "bg-primary-container"
            )}
          >
            <RichText parts={claimParts(claim)} />
            {claim.inferred || claim.evidence.length === 0 ? (
              <span className="ml-1.5 text-xs text-muted-foreground italic">
                Inferred
              </span>
            ) : (
              claim.evidence.map((id) => (
                <CiteChip
                  key={id}
                  id={id}
                  items={items}
                  pressed={selected === id}
                  onPick={(evidenceId) => {
                    setClaimPicked(index)
                    onPick(evidenceId)
                  }}
                />
              ))
            )}
          </li>
        )
      })}
    </ul>
  )
}

function useDatasourceNames(enabled: boolean): ReadonlyMap<string, string> {
  const datasources = useQuery({
    ...datasourcesQuery(),
    staleTime: 60_000,
    enabled,
  })
  return useMemo(
    () =>
      new Map(
        (datasources.data ?? []).map((datasource) => [
          datasource.uid,
          datasource.name,
        ])
      ),
    [datasources.data]
  )
}

export function useCaptionSource(
  item: EvidenceItem,
  panel: unknown
): string | null {
  const run = useContext(RunEvidenceContext)
  const raw =
    panel ??
    run?.finding.evidence.find((entry) => "id" in entry && entry.id === item.id)
  const uid = panelDatasource(raw)
  const fallback = useDatasourceNames(uid !== null)
  if (uid === null) return null
  const names = datasourceNames(run?.finding ?? {}, fallback)
  return names.get(uid) ?? uid
}

function EvidenceCaption({
  item,
  panel,
  stacked,
  children,
}: {
  item: EvidenceItem
  panel?: Panel | undefined
  stacked: boolean
  children?: ReactNode
}) {
  const source = useCaptionSource(item, panel)
  const zone = useEvidenceZone()
  const window =
    captionWindow(item.from, item.to, zone) ??
    describeRange(item.from, item.to, [], zone)
  const meta = [source, `${window}${item.own ? ", its own window" : ""}`]
    .filter((part) => part !== null)
    .join(" · ")
  return (
    <figcaption className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-13">
      <span className={cn(citeChipClass, "shrink-0")}>{item.label}</span>
      <TruncatedText className="min-w-0 flex-[1_1_0] font-medium narrow:min-w-28">
        {item.title}
      </TruncatedText>
      <TruncatedText
        className={cn(
          "min-w-0 font-mono text-xs text-muted-foreground",
          stacked ? "order-last basis-full" : "max-w-[40%]"
        )}
      >
        {meta}
      </TruncatedText>
      {children}
    </figcaption>
  )
}

const figureClass =
  "flex min-w-0 scroll-mt-4 flex-col gap-1 rounded-card outline-none focus-visible:ring-2 focus-visible:ring-ring"

const selectedClass =
  "ring-2 ring-foreground ring-offset-2 ring-offset-background"

const railSelectedClass =
  "rounded-l-none border-l-2 border-l-selection-strong bg-selection pl-1.5"

export function EvidenceFigure({
  item,
  requestId,
  selected,
  placement = "inline",
  panel,
  id,
  className,
  children,
}: {
  item: EvidenceItem
  requestId: string
  selected: boolean
  placement?: "inline" | "rail"
  panel?: Panel | undefined
  id?: string | undefined
  className?: string | undefined
  children: ReactNode
}) {
  const run = useContext(RunEvidenceContext)
  const railPicked = useRailPicked(requestId) === item.id
  const inRail = placement === "rail"
  const dataPanel =
    run === null
      ? null
      : evidenceDataPanel(panel === undefined ? run.panels : [panel], item.id)
  const shown = inRail ? railPicked : selected
  return (
    <figure
      id={
        id ??
        (inRail
          ? railFigureId(requestId, item.id)
          : evidenceElementId(requestId, item.id))
      }
      tabIndex={-1}
      aria-current={shown || undefined}
      className={cn(
        figureClass,
        inRail ? "-mx-2 p-2" : null,
        shown && (inRail ? railSelectedClass : selectedClass),
        className
      )}
    >
      <EvidenceCaption item={item} panel={panel} stacked={inRail}>
        {run === null || dataPanel === null ? null : (
          <EvidenceActions
            panel={dataPanel}
            item={item}
            finding={run.finding}
          />
        )}
      </EvidenceCaption>
      {children}
    </figure>
  )
}

export function Coverage({
  finding,
  withChecked = true,
  band = false,
}: {
  finding: Pick<
    Finding,
    | "checked"
    | "checked_datasources"
    | "not_checked"
    | "reads_refused"
    | "strength"
    | "confidence"
  >
  withChecked?: boolean
  band?: boolean
}) {
  const checked = withChecked ? (finding.checked ?? []) : []
  const notChecked = finding.not_checked ?? []
  const fallback = useDatasourceNames(checked.length + notChecked.length > 0)
  const names = useMemo(
    () => datasourceNames(finding, fallback),
    [finding, fallback]
  )
  const refused = refusedText(finding.reads_refused ?? 0)
  const strength = withChecked ? strengthText(finding) : null
  if (
    checked.length === 0 &&
    notChecked.length === 0 &&
    refused === null &&
    strength === null
  )
    return null
  return (
    <div
      role="group"
      aria-label="Coverage"
      className={cn(
        "flex flex-col gap-1 bg-canvas",
        band
          ? "-mx-4 border-t px-4 py-2.5 text-xs"
          : "rounded-control px-2.5 py-1.5 text-13"
      )}
    >
      <p className="flex flex-wrap items-baseline gap-x-4 gap-y-1 narrow:flex-nowrap narrow:gap-x-3">
        {strength === null ? null : <span>{strength}</span>}
        {checked.length === 0 ? null : (
          <span className="min-w-0 wrap-anywhere narrow:shrink-0 narrow:whitespace-nowrap">
            <CheckIcon
              aria-hidden="true"
              className="mr-1 inline size-3.5 align-[-0.15em] text-status-ok"
            />
            <span className="text-muted-foreground">Checked </span>
            <span className="font-mono text-xs">
              {checked.map((uid) => names.get(uid) ?? uid).join(", ")}
            </span>
          </span>
        )}
        {notChecked.length === 0 ? null : (
          <span className="min-w-0 wrap-anywhere narrow:truncate">
            <EyeIcon
              aria-hidden="true"
              className="mr-1 inline size-3.5 align-[-0.15em] text-status-warning"
            />
            <span className="text-muted-foreground">Not checked </span>
            {notChecked.map((item, index) => {
              const line = notCheckedLine(item, names)
              return (
                <span key={index}>
                  {index === 0 ? null : (
                    <span className="text-muted-foreground"> · </span>
                  )}
                  <span className="font-medium">{line.name}</span>
                  <span className="text-muted-foreground narrow:hidden">
                    {" "}
                    ({line.why})
                  </span>
                </span>
              )
            })}
          </span>
        )}
      </p>
      {refused === null ? null : (
        <p className="text-xs text-muted-foreground">{refused}</p>
      )}
    </div>
  )
}
