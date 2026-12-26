import { useContext, useId, useMemo, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link, useNavigate } from "@tanstack/react-router"
import {
  ChevronDownIcon,
  ChevronUpIcon,
  EllipsisIcon,
  FlagIcon,
  RefreshCwIcon,
} from "lucide-react"
import { toast } from "sonner"

import { AgentAnswerText } from "@/answers/agent-answer-text"
import { Button, buttonVariants } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { problemText, type ProblemTexts } from "@/api/errors"
import { DuplicateAction } from "@/dashboards/duplicate-action"
import { starterNote, useLatestChange } from "@/dashboards/permissions"
import { useEvidenceFolds } from "@/answers/evidence-list"
import { EvidencePanel } from "@/answers/evidence-panel"
import { MakeDashboardAction, PinAction } from "@/answers/answer-actions"
import { evidencePanels, type Answer } from "@/answers/queries"
import { observationLink } from "@/lib/links"
import { writeClipboard } from "@/lib/clipboard"
import { Fold } from "@/components/motion"
import { cn } from "@/lib/utils"
import { observebaseRequestQuery, useSaveAnswer } from "@/observebase/queries"

import { InvestigateMoment, RerunPanel } from "@/runs/answer-actions"
import {
  Claims,
  Coverage,
  EvidenceFigure,
  LeadSentence,
  revealEvidence,
} from "@/runs/claims"
import {
  evidenceItems,
  leadItem,
  leadMoment,
  leadSentence,
} from "@/runs/claims-model"
import {
  RunEvidenceContext,
  useEvidenceInRail,
  useRailRoute,
} from "@/runs/evidence-context"
import { evidenceDataPanel } from "@/runs/evidence-rail-model"
import { LeadChart } from "@/runs/lead-chart"
import { PinEvidence, PinStatus } from "@/runs/pin-evidence"

import { useRevisionsAsked } from "./revisions-asked"

const evidenceHeight = 220

export type RevisionAsked = boolean | string

export const starterCardNote = `${starterNote} Duplicate it to get a copy you can change.`

export const reviseProblems: ProblemTexts = {
  codes: { provisioned: starterNote },
  fallback: "The change could not be asked for. Try again.",
}

type Props = {
  finding: Answer
  requestId: string
  canSave: boolean
  revise?:
    | {
        onRevise: () => Promise<RevisionAsked>
        pending: boolean
        blocked: string | null
        note?: string | undefined
        dashboardId: string
      }
    | undefined
  menu?: boolean
  chatId?: string | undefined
  actions?: ReactNode
}

export function evidenceChipText(count: number): string {
  return count === 1 ? "1 evidence panel" : `${count} evidence panels`
}

export function EvidenceInSheet({
  requestId,
  count,
  first,
}: {
  requestId: string
  count: number
  first: string
}) {
  const rail = useRailRoute()
  if (rail === null) return null
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      className="hidden narrow:inline-flex"
      onClick={() => rail.pick(requestId, first)}
    >
      Evidence {count}
    </Button>
  )
}

export function EvidenceToggle({
  count,
  unfolded,
  controls,
  onToggle,
}: {
  count: number
  unfolded: boolean
  controls: string
  onToggle: () => void
}) {
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      aria-label={evidenceChipText(count)}
      aria-expanded={unfolded}
      aria-controls={controls}
      onClick={onToggle}
    >
      <span className="narrow:hidden">{evidenceChipText(count)}</span>
      <span className="hidden narrow:inline">Evidence {count}</span>
      {unfolded ? (
        <ChevronUpIcon aria-hidden="true" className="narrow:hidden" />
      ) : (
        <ChevronDownIcon aria-hidden="true" className="narrow:hidden" />
      )}
    </Button>
  )
}

function toastError(error: Error) {
  toast.error(problemText(error))
}

export function CreateObservation({
  requestId,
  variant,
  className,
}: {
  requestId: string
  variant: "primary" | "outline"
  className?: string | undefined
}) {
  const navigate = useNavigate()
  const save = useSaveAnswer(requestId)
  const busy = save.isPending || save.isSuccess
  return (
    <Button
      type="button"
      variant={variant === "primary" ? "default" : "outline"}
      size="sm"
      className={className}
      disabled={busy}
      aria-busy={busy}
      onClick={() =>
        save.mutate(undefined, {
          onSuccess: (saved) =>
            void navigate(observationLink(saved.observation_id)),
          onError: toastError,
        })
      }
    >
      <FlagIcon aria-hidden="true" />
      {busy ? "Creating the observation" : "Create observation"}
    </Button>
  )
}

function OpenObservation({ observationId }: { observationId: string }) {
  return (
    <Link
      {...observationLink(observationId)}
      className={cn(buttonVariants({ variant: "ghost", size: "sm" }))}
    >
      Open the observation
    </Link>
  )
}

function Choice({ title, detail }: { title: string; detail: string }) {
  return (
    <span className="flex min-w-0 flex-col">
      <span>{title}</span>
      <span className="text-xs text-muted-foreground">{detail}</span>
    </span>
  )
}

function AnswerMenuButton({
  finding,
  written,
  extra,
}: {
  finding: Answer
  written: { shown: boolean; toggle: () => void } | null
  extra: ReactNode
}) {
  async function copy() {
    try {
      await writeClipboard(navigator.clipboard, finding.markdown)
      toast.success("Copied the answer")
    } catch {
      toast.error("Could not copy the answer")
    }
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            type="button"
            size="icon-sm"
            aria-label="Answer actions"
            className="ml-auto text-muted-foreground hover:text-foreground narrow:w-11! narrow:flex-none!"
          />
        }
      >
        <EllipsisIcon aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-[264px]">
        {extra}
        {written === null ? null : (
          <DropdownMenuItem onClick={written.toggle}>
            <Choice
              title={
                written.shown
                  ? "Hide the answer as written"
                  : "Show the answer as written"
              }
              detail="The agent's whole answer, beyond its claims."
            />
          </DropdownMenuItem>
        )}
        <DropdownMenuItem onClick={() => void copy()}>
          <Choice title="Copy answer" detail="Copies the answer as Markdown." />
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function AnswerCard({
  finding,
  requestId,
  canSave,
  revise,
  menu,
  chatId,
  actions,
}: Props) {
  const panels = useMemo(() => evidencePanels(finding), [finding])
  const items = useMemo(() => evidenceItems(finding), [finding])
  const claims = finding.claims ?? []
  const lead = leadSentence(finding)
  const leadEntry = useMemo(() => {
    const item = leadItem(
      finding,
      items,
      (id) => panels.find((panel) => panel.id === id)?.type === "timeseries"
    )
    const panel = item === null ? null : evidenceDataPanel(panels, item.id)
    return item === null || panel === null ? null : { item, panel }
  }, [finding, items, panels])
  const moment = useMemo(() => leadMoment(finding), [finding])
  const run = useContext(RunEvidenceContext)
  const inRun = run?.requestId === requestId
  const [picked, setPicked] = useState<string | null>(null)
  const [unfolded, setUnfolded] = useState(true)
  const folds = useEvidenceFolds()
  const [writtenShown, setWrittenShown] = useState(false)
  const [rerunOpen, setRerunOpen] = useState(false)
  const inRail = useEvidenceInRail(requestId)
  const shownInline = unfolded && !inRail
  const inlinePanels = panels.filter((panel) => panel.id !== leadEntry?.item.id)
  const request = useQuery({
    ...observebaseRequestQuery(requestId),
    enabled: false,
  }).data
  const rerunnable =
    menu === true && request?.allowed_actions.includes("rerun") === true
  const [refusal, setRefusal] = useState<string | null>(null)
  const revisionAsked = useRevisionsAsked((state) =>
    state.findingIds.has(finding.id)
  )
  const markAsked = useRevisionsAsked((state) => state.markAsked)
  const evidenceId = useId()
  const blockedId = useId()
  const refusalId = useId()
  const noteId = useId()
  const latest = useLatestChange(revise?.dashboardId ?? null)
  const refused = latest?.content === "none"
  const offered = refused ? undefined : revise
  const starter = refused && latest.provisioned ? revise : undefined
  const blocked = offered?.blocked ?? null
  const reviseNote = offered?.note
  const describedBy =
    [
      blocked === null ? null : blockedId,
      refusal === null ? null : refusalId,
      reviseNote === undefined ? null : noteId,
    ]
      .filter((id) => id !== null)
      .join(" ") || undefined
  const change = finding.suggested_change
  const observationId = finding.observation_id
  const revising = change !== null && offered !== undefined
  const creates = canSave && observationId === null
  const investigates =
    moment !== null && canSave && menu === true && chatId !== undefined

  function pick(id: string) {
    setPicked(id)
    if (id !== leadEntry?.item.id) setUnfolded(true)
    folds.open(id)
    revealEvidence(requestId, id)
  }

  const written = <AgentAnswerText markdown={finding.markdown} />
  return (
    <div
      className={cn(
        "flex flex-col gap-3",
        !inRun && "rounded-card border px-3.5 py-3"
      )}
    >
      {claims.length === 0 ? (
        <div className="text-sm leading-normal">{written}</div>
      ) : (
        <div className="flex flex-col gap-2">
          {lead === null ? null : (
            <LeadSentence lead={lead} finding={finding} />
          )}
          <Claims
            claims={claims}
            items={items}
            selected={picked}
            onPick={pick}
          />
        </div>
      )}
      {change === null ? null : (
        <p className="text-13 wrap-anywhere text-muted-foreground">
          Suggested change: {change}
        </p>
      )}
      {leadEntry === null ? null : (
        <LeadChart
          finding={finding}
          requestId={requestId}
          item={leadEntry.item}
          panel={leadEntry.panel}
          moment={moment}
          selected={picked === leadEntry.item.id && !inRail}
        />
      )}
      <Coverage finding={finding} band={inRun} />
      <div className="flex flex-wrap items-center gap-2 narrow:[&>*]:h-11 narrow:[&>*]:flex-1">
        {revising ? (
          <Button
            type="button"
            size="sm"
            disabled={offered.pending || revisionAsked || blocked !== null}
            focusableWhenDisabled
            aria-busy={offered.pending}
            aria-describedby={describedBy}
            onClick={() => {
              setRefusal(null)
              void offered.onRevise().then((asked) => {
                if (typeof asked === "string" && asked !== "") {
                  setRefusal(asked)
                } else if (asked) {
                  markAsked(finding.id)
                }
              })
            }}
          >
            {revisionAsked ? "Revision asked for" : "Revise the dashboard"}
          </Button>
        ) : null}
        {creates ? (
          <CreateObservation
            requestId={requestId}
            variant={revising ? "outline" : "primary"}
            className="narrow:basis-full!"
          />
        ) : null}
        {inRun ? (
          <span className="contents narrow:hidden">
            <PinEvidence requestId={requestId} items={items} />
          </span>
        ) : null}
        {inRail ? (
          <EvidenceInSheet
            requestId={requestId}
            count={items.length}
            first={leadEntry?.item.id ?? items[0]?.id ?? ""}
          />
        ) : inlinePanels.length === 0 ? null : (
          <EvidenceToggle
            count={panels.length}
            unfolded={unfolded}
            controls={evidenceId}
            onToggle={() => setUnfolded(!unfolded)}
          />
        )}
        {rerunnable ? (
          <Button
            type="button"
            variant="outline"
            size="sm"
            aria-expanded={rerunOpen}
            onClick={() => setRerunOpen(!rerunOpen)}
          >
            <RefreshCwIcon aria-hidden="true" />
            Re-run
          </Button>
        ) : null}
        {investigates ? (
          <InvestigateMoment
            chatId={chatId}
            moment={moment}
            finding={finding}
            className="narrow:hidden"
          />
        ) : null}
        {observationId === null ? null : (
          <>
            <PinAction finding={finding} />
            {panels.length > 0 ? (
              <MakeDashboardAction finding={finding} chatId={chatId} />
            ) : null}
            <OpenObservation observationId={observationId} />
          </>
        )}
        {menu !== true ? (
          actions
        ) : (
          <AnswerMenuButton
            finding={finding}
            written={
              claims.length === 0
                ? null
                : {
                    shown: writtenShown,
                    toggle: () => setWrittenShown(!writtenShown),
                  }
            }
            extra={actions}
          />
        )}
      </div>
      {inRun ? <PinStatus requestId={requestId} items={items} /> : null}
      {rerunOpen && rerunnable ? (
        <RerunPanel request={request} onClose={() => setRerunOpen(false)} />
      ) : null}
      {offered === undefined || change === null ? null : (
        <span role="status" className="sr-only">
          {revisionAsked ? "The revision was asked for." : ""}
        </span>
      )}
      {blocked === null || offered === undefined || change === null ? null : (
        <p id={blockedId} className="text-xs text-muted-foreground">
          {blocked}
        </p>
      )}
      {refusal === null || offered === undefined || change === null ? null : (
        <p id={refusalId} role="alert" className="text-xs text-destructive">
          {refusal}
        </p>
      )}
      {reviseNote === undefined || change === null ? null : (
        <p id={noteId} className="text-xs text-muted-foreground">
          {reviseNote}
        </p>
      )}
      {starter !== undefined && change !== null ? (
        <div className="flex flex-wrap items-center gap-2">
          <p className="text-xs text-muted-foreground">{starterCardNote}</p>
          <DuplicateAction dashboardId={starter.dashboardId} />
        </div>
      ) : null}
      {writtenShown && claims.length > 0 ? (
        <section
          aria-label="The answer as written"
          className="border-t pt-2 text-sm leading-normal"
        >
          {written}
        </section>
      ) : null}
      <Fold open={shownInline}>
        <div id={evidenceId}>
          <div className="flex flex-col gap-2.5">
            {inlinePanels.map((panel) => {
              const item = items.find((entry) => entry.id === panel.id)
              const chart = (
                <EvidencePanel
                  answerId={finding.id}
                  panel={panel}
                  from={item?.from ?? finding.from}
                  to={item?.to ?? finding.to}
                  height={evidenceHeight}
                  fold={folds.foldOf(panel.id)}
                />
              )
              return item === undefined ? (
                <div key={panel.id}>{chart}</div>
              ) : (
                <EvidenceFigure
                  key={panel.id}
                  item={item}
                  requestId={requestId}
                  selected={picked === item.id}
                  panel={panel}
                >
                  {chart}
                </EvidenceFigure>
              )
            })}
          </div>
        </div>
      </Fold>
    </div>
  )
}
