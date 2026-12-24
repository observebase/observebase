import { useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import type { components } from "@/api/schema.gen"
import { citeButtonClass } from "@/components/cite-chip"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { cn } from "@/lib/utils"
import {
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { Claims, revealEvidence } from "./claims"
import {
  claimEvidenceLabel,
  evidenceItems,
  evidenceNumeral,
  type EvidenceItem,
} from "./claims-model"
import { useRailRoute } from "./evidence-context"
import {
  clockRange,
  compareClaims,
  dayWord,
  figureParts,
  foldsIntoNewer,
  movedCountText,
  newerVersion,
  newestWindowFirst,
  versionLabel,
} from "./versions"
import { VersionsOverlay } from "./versions-overlay"

type Claim = components["schemas"]["FindingClaim"]
type RunVersion = components["schemas"]["RunVersion"]

const compareView = "compare"

function usePickEvidence() {
  const rail = useRailRoute()
  return (runId: string, evidenceId: string) => {
    if (rail === null) revealEvidence(runId, evidenceId)
    else rail.pick(runId, evidenceId)
  }
}

function ClaimCell({
  claim,
  runId,
  items,
}: {
  claim: Claim | null
  runId: string
  items: readonly EvidenceItem[]
}) {
  const pick = usePickEvidence()
  if (claim === null) {
    return <span className="text-muted-foreground">No matching claim</span>
  }
  return (
    <span className="wrap-anywhere">
      {figureParts(claim.text, claim.figures).map((part, index) =>
        part.figure ? (
          <span key={index} className="font-mono font-semibold">
            {part.text}
          </span>
        ) : (
          <span key={index}>{part.text}</span>
        )
      )}
      {claim.evidence.map((id) => {
        const label = claimEvidenceLabel(id, items)
        return (
          <button
            key={id}
            type="button"
            aria-label={`Evidence ${label}`}
            onClick={() => pick(runId, id)}
            className={cn(citeButtonClass, "ml-1 align-[0.1em]")}
          >
            {evidenceNumeral(label)}
          </button>
        )
      })}
    </span>
  )
}

function ColumnHeading({
  version,
  now,
  zone,
}: {
  version: RunVersion
  now: Date
  zone: string | undefined
}) {
  const end = version.to ?? version.created_at
  return (
    <span role="columnheader" className="px-4 py-2">
      {dayWord(end, now, zone)} ·{" "}
      <span className="font-mono">
        {version.from === null || version.to === null
          ? "no window"
          : clockRange(version.from, version.to, zone)}
      </span>
      {version.as_of === null ? null : ", replayed"}
    </span>
  )
}

type Side = { version: RunVersion; request: ObservebaseRequest }

function CompareTable({
  left,
  right,
  now,
  zone,
}: {
  left: Side
  right: Side
  now: Date
  zone: string | undefined
}) {
  const leftClaims = left.request.finding?.claims ?? []
  const rightClaims = right.request.finding?.claims ?? []
  if (leftClaims.length === 0 && rightClaims.length === 0) {
    return (
      <p className="text-13 text-muted-foreground">
        Neither version listed its answer as claims, so there is nothing to line
        up.
      </p>
    )
  }
  const rows = compareClaims(leftClaims, rightClaims)
  const leftItems =
    left.request.finding == null ? [] : evidenceItems(left.request.finding)
  const rightItems =
    right.request.finding == null ? [] : evidenceItems(right.request.finding)
  return (
    <div className="flex flex-col gap-1.5">
      <div
        role="table"
        aria-label="Claims compared"
        className="-mx-4 border-y text-[13.5px]"
      >
        <div
          role="row"
          className="grid grid-cols-2 bg-canvas text-xs text-muted-foreground [&>*+*]:border-l"
        >
          <ColumnHeading version={left.version} now={now} zone={zone} />
          <ColumnHeading version={right.version} now={now} zone={zone} />
        </div>
        {rows.map((row, index) => (
          <div
            key={index}
            role="row"
            className={cn(
              "grid grid-cols-2 border-t [&>*+*]:border-l",
              row.moved && "bg-status-warning-container"
            )}
          >
            <span role="cell" className="px-4 py-2.5">
              {row.moved ? (
                <span className="sr-only">Numbers moved: </span>
              ) : null}
              <ClaimCell
                claim={row.left}
                runId={left.request.id}
                items={leftItems}
              />
            </span>
            <span role="cell" className="px-4 py-2.5">
              <ClaimCell
                claim={row.right}
                runId={right.request.id}
                items={rightItems}
              />
            </span>
          </div>
        ))}
      </div>
      <p className="text-xs text-muted-foreground">{movedCountText(rows)}</p>
    </div>
  )
}

function Loaded({
  id,
  children,
}: {
  id: string
  children: (request: ObservebaseRequest) => ReactNode
}) {
  const query = useQuery(observebaseRequestQuery(id))
  if (query.data === undefined) {
    return (
      <p className="text-13 text-muted-foreground">
        {query.isError
          ? loadProblemText(query.error)
          : "Loading the other version..."}
      </p>
    )
  }
  return <>{children(query.data)}</>
}

function OtherVersion({
  request,
  version,
  now,
  zone,
}: {
  request: ObservebaseRequest
  version: RunVersion
  now: Date
  zone: string | undefined
}) {
  const pick = usePickEvidence()
  const finding = request.finding
  const end = version.to ?? version.created_at
  return (
    <div className="flex flex-col gap-2">
      <p className="text-xs text-muted-foreground">
        The answer of the run that read {lowerDay(dayWord(end, now, zone))}
        {version.from === null || version.to === null ? null : (
          <>
            {" · "}
            <span className="font-mono">
              {clockRange(version.from, version.to, zone)}
            </span>
          </>
        )}
      </p>
      {finding == null ? (
        <p className="text-13 text-muted-foreground">
          This version saved no answer.
        </p>
      ) : (
        <Claims
          claims={finding.claims ?? []}
          items={evidenceItems(finding)}
          selected={null}
          onPick={(evidenceId) => pick(request.id, evidenceId)}
        />
      )}
    </div>
  )
}

function lowerDay(label: string): string {
  return label === "Today" || label === "Yesterday"
    ? label.toLowerCase()
    : label
}

export function useFoldsIntoNewer(
  id: string,
  versions: readonly RunVersion[] | undefined
): boolean {
  const newer = newerVersion(id, versions)
  const newerRun = useQuery({
    ...observebaseRequestQuery(newer?.id ?? id),
    enabled: false,
  }).data
  if (newer === null) return false
  return foldsIntoNewer(
    newerRun?.id === newer.id ? newerRun.state : newer.state
  )
}

export type VersionsView = {
  request: ObservebaseRequest
  view: string
  againstId: string | null
  choose: (next: string) => void
}

export function useVersionsView(
  request: ObservebaseRequest | null
): VersionsView | null {
  const [view, setView] = useState<string | null>(null)
  const [againstId, setAgainstId] = useState<string | null>(null)
  if (request === null) return null
  const versions = request.versions ?? []
  if (
    versions.length < 2 ||
    !versions.some((version) => version.id === request.id)
  ) {
    return null
  }
  return {
    request,
    view: view ?? request.id,
    againstId,
    choose: (next) => {
      setView(next)
      if (next !== compareView && next !== request.id) setAgainstId(next)
    },
  }
}

export function VersionTabs({ versions }: { versions: VersionsView }) {
  const { request, view, choose } = versions
  const zone = request.scope?.time_zone ?? undefined
  const now = new Date()
  return (
    <Tabs
      value={view}
      onValueChange={(next) => {
        if (typeof next === "string") choose(next)
      }}
    >
      <TabsList
        aria-label="Versions"
        className="max-w-full flex-wrap narrow:h-auto narrow:rounded-card"
      >
        {newestWindowFirst(request.versions ?? []).map((version) => (
          <TabsTrigger
            key={version.id}
            value={version.id}
            className="narrow:min-h-10"
          >
            {versionLabel(version, now, zone)}
          </TabsTrigger>
        ))}
        <TabsTrigger value={compareView} className="narrow:min-h-10">
          Compare
        </TabsTrigger>
      </TabsList>
    </Tabs>
  )
}

export function VersionsStrip({ versions: state }: { versions: VersionsView }) {
  const { request, view, againstId } = state
  const versions = request.versions ?? []
  const others = versions.filter((version) => version.id !== request.id)
  const current = versions.find((version) => version.id === request.id)
  if (current === undefined || others.length === 0) return null
  const zone = request.scope?.time_zone ?? undefined
  const now = new Date()
  const against =
    others.find((version) => version.id === againstId) ?? others.at(-1)
  const shown = others.find((version) => version.id === view)
  return (
    <section
      aria-label="Versions of this question"
      className="flex flex-col gap-3 border-t pt-3"
    >
      <span className="font-mono text-xs text-muted-foreground">
        {versions.length} runs of this question
      </span>
      {view === compareView && against !== undefined ? (
        <Loaded id={against.id}>
          {(other) => {
            const sides = newestWindowFirst([
              { ...current, side: { version: current, request } },
              { ...against, side: { version: against, request: other } },
            ]).map((entry) => entry.side)
            const [left, right] = sides
            if (left === undefined || right === undefined) return null
            const names = sides.map((side) =>
              lowerDay(
                dayWord(side.version.to ?? side.version.created_at, now, zone)
              )
            )
            const distinct = names[0] !== names[1]
            const name = (side: Side, index: number) =>
              distinct
                ? (names[index] ?? "")
                : versionLabel(side.version, now, zone)
            return (
              <div className="flex flex-col gap-3">
                <CompareTable left={left} right={right} now={now} zone={zone} />
                {left.request.finding == null ||
                right.request.finding == null ? null : (
                  <VersionsOverlay
                    left={{
                      finding: left.request.finding,
                      name: name(left, 0),
                    }}
                    right={{
                      finding: right.request.finding,
                      name: name(right, 1),
                    }}
                    zone={zone}
                  />
                )}
              </div>
            )
          }}
        </Loaded>
      ) : null}
      {shown === undefined ? null : (
        <Loaded id={shown.id}>
          {(other) => (
            <OtherVersion
              request={other}
              version={shown}
              now={now}
              zone={zone}
            />
          )}
        </Loaded>
      )}
    </section>
  )
}
