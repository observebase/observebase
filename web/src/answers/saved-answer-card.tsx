import { useContext, useId, useMemo, useState, type ReactNode } from "react"
import { Link } from "@tanstack/react-router"
import { CheckIcon, EllipsisIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { Button, buttonVariants } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { observationLink } from "@/lib/links"
import { describeRange } from "@/lib/time"
import { cn } from "@/lib/utils"

import {
  CiteChips,
  Claims,
  Coverage,
  EvidenceFigure,
  LeadSentence,
  revealEvidence,
  RichText,
} from "@/runs/claims"
import {
  causeRow,
  evidenceItems,
  leadItem,
  leadMoment,
  leadSentence,
  notCheckedLine,
  datasourceNames,
  refusedText,
  ruledOutItems,
  startsWithText,
  strengthDetail,
  strengthText,
  textParts,
  type EvidenceItem,
} from "@/runs/claims-model"
import { RunEvidenceContext, useEvidenceInRail } from "@/runs/evidence-context"
import { evidenceDataPanel } from "@/runs/evidence-rail-model"
import { LeadChart } from "@/runs/lead-chart"
import { PinEvidence, PinStatus } from "@/runs/pin-evidence"
import {
  CreateObservation,
  EvidenceInSheet,
  EvidenceToggle,
} from "@/conversation/answer-card"

import { AgentAnswerText } from "./agent-answer-text"
import { useEvidenceFolds } from "./evidence-list"
import { EvidencePanel } from "./evidence-panel"
import { MakeDashboardAction, PinAction } from "./answer-actions"
import { evidencePanels, type Answer } from "./queries"

const evidenceHeight = 220

const variants = {
  card: {
    frame: "gap-3 rounded-card border px-3.5 py-3",
    text: "text-sm leading-normal",
    grid: "@[640px]:grid-cols-2",
  },
  inset: {
    frame: "gap-3 pb-1.5",
    text: "text-sm leading-normal",
    grid: "@[640px]:grid-cols-2",
  },
  page: {
    frame: "gap-4",
    text: "max-w-[680px] text-[15px] leading-relaxed",
    grid: "@[760px]:grid-cols-2",
  },
}

type FindingVariant = keyof typeof variants

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-x-4 border-t py-2.5 narrow:grid-cols-1 narrow:gap-y-1">
      <dt className="pt-px text-13 text-muted-foreground">{label}</dt>
      <dd className="text-sm leading-relaxed wrap-anywhere">{children}</dd>
    </div>
  )
}

function plain(text: string) {
  return <RichText parts={textParts(text, [])} />
}

function FindingTable({
  finding,
  items,
  onPick,
}: {
  finding: Answer
  items: readonly EvidenceItem[]
  onPick: (evidenceId: string) => void
}) {
  const cause = causeRow(finding)
  const strength = strengthText(finding)
  const detail = strengthDetail(finding)
  const ruledOut = ruledOutItems(finding)
  const notChecked = finding.not_checked ?? []
  const names = useMemo(() => datasourceNames(finding), [finding])
  const refused = refusedText(finding.reads_refused ?? 0)
  const nextSteps = finding.next_steps ?? []
  const confirmed = (finding.strength ?? 0) > 0
  return (
    <dl aria-label="Saved answer" className="flex flex-col border-b">
      {cause === null ? null : (
        <Row label="Cause">
          <strong className="font-semibold">{plain(cause.summary)}</strong>
          {cause.mechanism === null ? null : <> {plain(cause.mechanism)}</>}
          <CiteChips evidence={cause.evidence} items={items} onPick={onPick} />
        </Row>
      )}
      {strength === null ? null : (
        <Row label="Strength">
          <Badge variant={confirmed ? "ok" : "warning"} className="mr-2">
            {confirmed ? <CheckIcon aria-hidden="true" /> : null}
            {strength}
          </Badge>
          {detail === null ? null : (
            <span className="text-muted-foreground">
              {plain(detail.text)}
              <CiteChips
                evidence={detail.evidence}
                items={items}
                onPick={onPick}
              />
            </span>
          )}
        </Row>
      )}
      {ruledOut.length === 0 ? null : (
        <Row label="Ruled out">
          {ruledOut.map((entry, index) => (
            <span key={index}>
              {index === 0 ? null : ", "}
              {plain(entry.text)}
              <CiteChips
                evidence={entry.evidence}
                items={items}
                onPick={onPick}
              />
            </span>
          ))}
        </Row>
      )}
      {notChecked.length === 0 && refused === null ? null : (
        <Row label="Not checked">
          {notChecked
            .map((item) => {
              const line = notCheckedLine(item, names)
              return `${line.name} (${line.why})`
            })
            .join(" · ")}
          {refused === null ? null : (
            <span className="block text-xs text-muted-foreground">
              {refused}
            </span>
          )}
        </Row>
      )}
      {nextSteps.length === 0 ? null : (
        <Row label={nextSteps.length === 1 ? "Next step" : "Next steps"}>
          {nextSteps.length === 1 ? (
            plain(nextSteps[0] ?? "")
          ) : (
            <ul className="list-disc pl-5">
              {nextSteps.map((step, index) => (
                <li key={index}>{plain(step)}</li>
              ))}
            </ul>
          )}
        </Row>
      )}
    </dl>
  )
}

function FindingMenu({
  finding,
  written,
  onWritten,
  actions,
}: {
  finding: Answer
  written: boolean
  onWritten: () => void
  actions: ReactNode
}) {
  async function copy() {
    try {
      await navigator.clipboard.writeText(finding.markdown)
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
        {actions}
        <DropdownMenuItem onClick={onWritten}>
          {written
            ? "Hide the answer as written"
            : "Show the answer as written"}
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => void copy()}>
          Copy answer
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function SavedAnswerCard({
  finding,
  showOpenLink,
  chatId,
  actions,
  variant = "card",
  canSave = false,
}: {
  finding: Answer
  showOpenLink: boolean
  chatId?: string | undefined
  actions?: ReactNode
  variant?: FindingVariant | undefined
  canSave?: boolean | undefined
}) {
  const panels = useMemo(() => evidencePanels(finding), [finding])
  const items = useMemo(() => evidenceItems(finding), [finding])
  const [picked, setPicked] = useState<string | null>(null)
  const [writtenShown, setWrittenShown] = useState(false)
  const evidenceId = useId()
  const layout = variants[variant]
  const observationId = finding.observation_id
  const requestId = finding.agent_request_id ?? finding.id
  const run = useContext(RunEvidenceContext)
  const inRun = run?.requestId === requestId
  const [unfolded, setUnfolded] = useState(inRun)
  const folds = useEvidenceFolds()
  const inRail = useEvidenceInRail(requestId)
  const claims = finding.claims ?? []
  const cause = finding.root_cause ?? null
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
  const inlinePanels = panels.filter((panel) => panel.id !== leadEntry?.item.id)
  const creates =
    observationId === null && canSave && finding.agent_request_id !== null
  const startsWith = startsWithText({
    cause: cause !== null,
    evidence: leadEntry?.item.label ?? null,
    ledger: (finding.hypotheses ?? []).length > 0,
  })

  function pick(id: string) {
    setPicked(id)
    if (id !== leadEntry?.item.id) setUnfolded(true)
    folds.open(id)
    revealEvidence(requestId, id)
  }

  const written = <AgentAnswerText markdown={finding.markdown} />
  const structured = cause !== null || claims.length > 0
  return (
    <div
      className={cn(
        "flex flex-col",
        inRun && variant === "card" ? "gap-3" : layout.frame
      )}
    >
      {cause !== null ? (
        <FindingTable finding={finding} items={items} onPick={pick} />
      ) : claims.length > 0 ? (
        <>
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
          <Coverage finding={finding} band={inRun && variant === "card"} />
        </>
      ) : (
        <div className={layout.text}>{written}</div>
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
      {inRun ? null : (
        <p className="text-xs text-muted-foreground">
          Evidence from {describeRange(finding.from, finding.to)}.
        </p>
      )}
      <div className="flex flex-wrap items-center gap-2 narrow:[&>*]:h-11 narrow:[&>*]:flex-1">
        {creates && finding.agent_request_id !== null ? (
          <CreateObservation
            requestId={finding.agent_request_id}
            variant="primary"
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
        {observationId !== null ? <PinAction finding={finding} /> : null}
        {panels.length > 0 && observationId !== null ? (
          <MakeDashboardAction finding={finding} chatId={chatId} />
        ) : null}
        {showOpenLink && observationId !== null ? (
          <Link
            {...observationLink(observationId)}
            className={cn(buttonVariants({ variant: "ghost", size: "sm" }))}
          >
            Open observation
          </Link>
        ) : null}
        {creates && startsWith !== null ? (
          <p className="text-xs text-muted-foreground narrow:hidden">
            {startsWith}
          </p>
        ) : null}
        <FindingMenu
          finding={finding}
          written={writtenShown}
          onWritten={() => setWrittenShown(!writtenShown)}
          actions={actions}
        />
      </div>
      {inRun ? <PinStatus requestId={requestId} items={items} /> : null}
      {writtenShown && structured ? (
        <section
          aria-label="The answer as written"
          className={cn("border-t pt-2", layout.text)}
        >
          {written}
        </section>
      ) : null}
      {unfolded && !inRail && inlinePanels.length > 0 ? (
        <div id={evidenceId} className="@container">
          <div
            className={cn("grid grid-cols-1 gap-2.5", !inRun && layout.grid)}
          >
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
      ) : null}
    </div>
  )
}
