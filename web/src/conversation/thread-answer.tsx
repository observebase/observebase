import { useId, useMemo, useState, type ReactNode } from "react"
import { useNavigate } from "@tanstack/react-router"

import { AgentAnswerText } from "@/answers/agent-answer-text"
import type { components } from "@/api/schema.gen"
import { citeButtonClass } from "@/components/cite-chip"
import { Button } from "@/components/ui/button"
import { DuplicateAction } from "@/dashboards/duplicate-action"
import { useLatestChange } from "@/dashboards/permissions"
import { EvidenceList, useEvidenceFolds } from "@/answers/evidence-list"
import { evidencePanels, type Answer } from "@/answers/queries"
import { type ObservebaseRequest } from "@/observebase/queries"
import { cn } from "@/lib/utils"

import { evidenceItems, type EvidenceItem } from "@/runs/claims-model"
import { windowText } from "@/runs/run-record"
import { RunLine } from "@/chat/run-line"
import { runLink } from "@/lib/links"

import {
  CreateObservation,
  starterCardNote,
  type RevisionAsked,
} from "./answer-card"
import { useRevisionsAsked } from "./revisions-asked"
import {
  coverageLineText,
  evidenceNumeral,
  runSummaryText,
  runToolsText,
} from "./thread-answer-model"

type Claim = components["schemas"]["FindingClaim"]
type RunSummary = components["schemas"]["AnswerRunSummary"]

export type ThreadRevise = {
  onRevise: () => Promise<RevisionAsked>
  pending: boolean
  blocked: string | null
  dashboardId: string
}

const chipClass = cn(citeButtonClass, "mx-0.5 align-[1px]")

function ThreadClaims({
  claims,
  items,
  picked,
  onPick,
}: {
  claims: readonly Claim[]
  items: readonly EvidenceItem[]
  picked: string | null
  onPick: (evidenceId: string) => void
}) {
  return (
    <ul
      aria-label="Claims"
      className="flex list-disc flex-col gap-0.5 pl-4 text-13 leading-normal"
    >
      {claims.map((claim, index) => (
        <li key={index} className="wrap-anywhere">
          {claim.text}
          {claim.inferred || claim.evidence.length === 0 ? (
            <span className="ml-1.5 rounded-chip border border-dashed px-1.5 text-xs text-muted-foreground">
              Inferred
            </span>
          ) : (
            claim.evidence.map((id) => {
              const item = items.find((entry) => entry.id === id)
              const label = item?.label ?? id
              return (
                <button
                  key={id}
                  type="button"
                  aria-pressed={picked === id}
                  aria-label={
                    item === undefined
                      ? `Evidence ${evidenceNumeral(label)}`
                      : `Evidence ${evidenceNumeral(label)}: ${item.title}`
                  }
                  onClick={() => onPick(id)}
                  className={cn(chipClass, "first-of-type:ml-1.5")}
                >
                  {evidenceNumeral(label)}
                </button>
              )
            })
          )}
        </li>
      ))}
    </ul>
  )
}

function ReviseAction({
  finding,
  revise,
}: {
  finding: Answer
  revise: ThreadRevise
}) {
  const [refusal, setRefusal] = useState<string | null>(null)
  const asked = useRevisionsAsked((state) => state.findingIds.has(finding.id))
  const markAsked = useRevisionsAsked((state) => state.markAsked)
  const latest = useLatestChange(revise.dashboardId)
  const blockedId = useId()
  const refusalId = useId()
  if (latest?.content === "none") {
    return latest.provisioned ? (
      <div className="flex flex-wrap items-center gap-2">
        <p className="text-xs text-muted-foreground">{starterCardNote}</p>
        <DuplicateAction dashboardId={revise.dashboardId} />
      </div>
    ) : null
  }
  const describedBy =
    [
      revise.blocked === null ? null : blockedId,
      refusal === null ? null : refusalId,
    ]
      .filter((id) => id !== null)
      .join(" ") || undefined
  return (
    <div className="flex flex-col gap-1">
      <Button
        type="button"
        size="sm"
        className="self-start"
        disabled={revise.pending || asked || revise.blocked !== null}
        focusableWhenDisabled
        aria-busy={revise.pending}
        aria-describedby={describedBy}
        onClick={() => {
          setRefusal(null)
          void revise.onRevise().then((result) => {
            if (typeof result === "string" && result !== "") {
              setRefusal(result)
            } else if (result) {
              markAsked(finding.id)
            }
          })
        }}
      >
        {asked ? "Revision asked for" : "Revise the dashboard"}
      </Button>
      <span role="status" className="sr-only">
        {asked ? "The revision was asked for." : ""}
      </span>
      {revise.blocked === null ? null : (
        <p id={blockedId} className="text-xs text-muted-foreground">
          {revise.blocked}
        </p>
      )}
      {refusal === null ? null : (
        <p id={refusalId} role="alert" className="text-xs text-destructive">
          {refusal}
        </p>
      )}
    </div>
  )
}

export function ThreadAnswer({
  finding,
  requestId,
  run,
  summary = null,
  openable,
  canSave,
  revise,
  actions,
}: {
  finding: Answer
  requestId: string
  run: ObservebaseRequest | undefined
  summary?: RunSummary | null | undefined
  openable: boolean
  canSave: boolean
  revise?: ThreadRevise | undefined
  actions?: ReactNode
}) {
  const navigate = useNavigate()
  const panels = useMemo(() => evidencePanels(finding), [finding])
  const items = useMemo(() => evidenceItems(finding), [finding])
  const claims = finding.claims ?? []
  const folds = useEvidenceFolds()
  const change = finding.suggested_change
  const readsData = items.length > 0 || claims.length > 0
  const coverage = coverageLineText(
    finding,
    readsData
      ? windowText({
          from: finding.from,
          to: finding.to,
          as_of: finding.as_of,
          scope: run?.scope ?? null,
        })
      : null
  )
  const createObservation = canSave && finding.observation_id === null
  const tools = summary === null ? null : runToolsText(summary)
  const actionRow = createObservation || actions != null

  return (
    <div className="flex min-w-0 flex-col gap-2">
      {claims.length === 0 ? null : (
        <p className="text-13 font-medium wrap-anywhere">{finding.title}</p>
      )}
      {claims.length === 0 ? (
        <div className="text-13 leading-normal">
          <AgentAnswerText markdown={finding.markdown} />
        </div>
      ) : (
        <ThreadClaims
          claims={claims}
          items={items}
          picked={folds.picked}
          onPick={folds.pick}
        />
      )}
      {change === null ? null : (
        <p className="text-13 wrap-anywhere text-muted-foreground">
          Suggested change: {change}
        </p>
      )}
      <EvidenceList
        answerId={finding.id}
        items={items}
        panels={panels}
        folds={folds}
      />
      {coverage === null ? null : (
        <p className="text-[11.5px] wrap-anywhere text-muted-foreground">
          {coverage}
        </p>
      )}
      {tools === null ? null : (
        <p className="text-[11.5px] wrap-anywhere text-muted-foreground">
          {tools}
        </p>
      )}
      {run !== undefined ? (
        <RunLine
          kind={run.kind}
          request={run}
          onOpen={
            openable ? () => void navigate(runLink(requestId)) : undefined
          }
        />
      ) : summary === null ? null : (
        <p className="text-xs text-muted-foreground">
          {runSummaryText(summary)}
        </p>
      )}
      {change === null || revise === undefined ? null : (
        <ReviseAction finding={finding} revise={revise} />
      )}
      {actionRow ? (
        <div className="-ml-1.5 flex flex-wrap items-center gap-1.5">
          {createObservation ? (
            <CreateObservation requestId={requestId} variant="outline" />
          ) : null}
          {actions}
        </div>
      ) : null}
    </div>
  )
}
