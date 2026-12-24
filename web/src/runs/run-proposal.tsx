import { useContext, useId, useMemo, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"
import { CheckIcon, TriangleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { AuthorMark } from "@/components/author-mark"
import { StatusLabel } from "@/components/status-label"
import { Badge, type BadgeVariant } from "@/components/ui/badge"
import { Button, buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { dashboardVersionQuery } from "@/dashboards/queries"
import { groupChanges, panelTitles } from "@/history/diff-groups"
import { DiffGroupList } from "@/history/version-diff"
import { markOfAuthor } from "@/lib/author"
import { dashboardLink, proposalLink, proposalPreviewLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { mergeProblems } from "@/proposals/merge-problem"
import { previewLinkText } from "@/proposals/proposal-view"
import {
  proposalQuery,
  useDiscardProposal,
  useMergeProposal,
  type Proposal,
} from "@/proposals/queries"

import { EditRequestForm } from "./edit-request"
import { RailSlotContext } from "./evidence-context"
import { RailSpecDiff } from "./evidence-rail-diff"
import {
  applyHint,
  applyLabel,
  changeWords,
  panelCountParts,
  proposalPreview,
  proposalView,
  queryCheckText,
  removalText,
  specDiffHeader,
  versionStepText,
  waitsForEditors,
  type PreviewTile,
} from "./proposal-model"
import { useProposalEdit } from "./proposal-edit"
import { useRailStore } from "./rail-store"

const linkClass =
  "rounded-sm underline-offset-3 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"

const countTones: Record<keyof Proposal["panel_counts"], string> = {
  added: "text-diff-add-foreground",
  changed: "",
  removed: "text-diff-del-foreground",
  moved: "",
}

const tileTones: Record<NonNullable<PreviewTile["change"]>, string> = {
  added: "outline-dashed outline-[1.5px] -outline-offset-1 outline-primary",
  changed:
    "outline-dashed outline-[1.5px] -outline-offset-1 outline-status-warning",
  removed: "opacity-50",
  moved: "",
}

const badgeTones: Record<NonNullable<PreviewTile["change"]>, BadgeVariant> = {
  added: "accent",
  changed: "warning",
  removed: "critical",
  moved: "muted",
}

function DashboardStep({
  proposal,
  dashboardTitle,
}: {
  proposal: Proposal
  dashboardTitle: string | undefined
}) {
  const step = versionStepText(proposal)
  const preview = previewLinkText(proposal)
  return (
    <span className="text-muted-foreground">
      <Link
        {...dashboardLink(proposal.dashboard_id, dashboardTitle)}
        className={linkClass}
      >
        {dashboardTitle ?? "The dashboard"}
      </Link>
      {step === null ? null : ` · ${step}`}
      {preview === null ? null : (
        <>
          {" · "}
          <Link {...proposalPreviewLink(proposal.id)} className={linkClass}>
            {preview}
          </Link>
        </>
      )}
    </span>
  )
}

function Counts({ proposal }: { proposal: Proposal }) {
  return panelCountParts(proposal.panel_counts).map((part) => (
    <span key={part.kind} className={countTones[part.kind]}>
      {part.text}
    </span>
  ))
}

function Tile({ tile }: { tile: PreviewTile }) {
  return (
    <li
      className={cn(
        "flex min-h-[72px] min-w-0 flex-col gap-1.5 rounded-md bg-canvas p-2.5",
        tile.change === null ? null : tileTones[tile.change]
      )}
    >
      <div className="flex items-start gap-1.5">
        <span
          className={cn(
            "min-w-0 flex-1 text-xs font-medium wrap-anywhere",
            tile.change === "removed" && "line-through"
          )}
        >
          {tile.title}
        </span>
        {tile.change === null ? null : (
          <Badge variant={badgeTones[tile.change]}>
            {changeWords[tile.change]}
          </Badge>
        )}
      </div>
      {tile.note === null ? null : (
        <span className="mt-auto text-11 wrap-anywhere text-muted-foreground">
          {tile.note}
        </span>
      )}
    </li>
  )
}

function Preview({ proposal }: { proposal: Proposal }) {
  const preview = useMemo(() => proposalPreview(proposal), [proposal])
  if (preview.tiles.length === 0) {
    return (
      <p className="text-13 text-muted-foreground">
        No panel changes; only settings or variables change.
      </p>
    )
  }
  return (
    <div className="flex flex-col gap-1.5">
      <ul aria-label="Panels" className="grid grid-cols-2 gap-2 sm:grid-cols-3">
        {preview.tiles.map((tile) => (
          <Tile key={tile.id} tile={tile} />
        ))}
      </ul>
      {preview.unchanged === 0 ? null : (
        <p className="text-xs text-muted-foreground">
          {preview.unchanged === 1
            ? "1 more panel stays as it is."
            : `${preview.unchanged} more panels stay as they are.`}
        </p>
      )}
    </div>
  )
}

function Removals({ proposal }: { proposal: Proposal }) {
  const removed = proposal.panel_changes.filter(
    (change) => change.change === "removed"
  )
  if (removed.length === 0) return null
  return (
    <div className="flex items-start gap-2.5 rounded-md bg-status-warning-container px-3 py-2.5 text-13 text-status-warning">
      <TriangleAlertIcon aria-hidden="true" className="mt-0.5 size-3.5" />
      <div className="flex min-w-0 flex-col gap-0.5">
        {removed.map((change) => (
          <p key={change.id} className="wrap-anywhere">
            {removalText(change, proposal.base_version)}
          </p>
        ))}
      </div>
    </div>
  )
}

function SpecDiff({ proposal }: { proposal: Proposal }) {
  const base = useQuery(
    dashboardVersionQuery(proposal.dashboard_id, proposal.base_version)
  )
  const baseSpec = base.data?.version.spec
  const titles = useMemo(
    () => ({ from: panelTitles(baseSpec), to: panelTitles(proposal.spec) }),
    [baseSpec, proposal.spec]
  )
  const groups = useMemo(
    () => groupChanges(proposal.diff, titles),
    [proposal.diff, titles]
  )
  const check = queryCheckText(proposal.query_check)
  const checkLine =
    check === null ? null : (
      <p className="text-xs text-muted-foreground">{check}</p>
    )
  if (groups.length === 0) {
    return (
      <div className="flex flex-col gap-2">
        <p className="text-13 text-muted-foreground">
          The proposal leaves the Spec of version {proposal.base_version} as it
          is.
        </p>
        {checkLine}
      </div>
    )
  }
  return (
    <div className="flex flex-col gap-2">
      {base.isPending ? (
        <Skeleton aria-busy="true" className="h-24 w-full" />
      ) : (
        <DiffGroupList groups={groups} titles={titles} />
      )}
      {checkLine}
    </div>
  )
}

function useCloseProposal(proposal: Proposal, done: string) {
  const discard = useDiscardProposal(proposal.id)
  const [confirming, setConfirming] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  return {
    discard,
    confirming,
    setConfirming,
    problem,
    setProblem,
    close: () => {
      setProblem(null)
      discard.mutate("", {
        onSuccess: () => {
          setConfirming(false)
          toast.success(done)
        },
        onError: (error) => setProblem(loadProblemText(error)),
      })
    },
  }
}

function ConfirmClose({
  verb,
  busy,
  pending,
  onConfirm,
  onKeep,
}: {
  verb: "Discard" | "Withdraw"
  busy: boolean
  pending: boolean
  onConfirm: () => void
  onKeep: () => void
}) {
  return (
    <div
      role="group"
      aria-label={`${verb} the proposal`}
      className="flex flex-wrap items-center gap-2 text-13"
    >
      <span>{verb} it? Nothing it changes is saved.</span>
      <Button
        variant="destructive"
        size="sm"
        disabled={busy}
        aria-busy={pending || undefined}
        onClick={onConfirm}
      >
        {verb}
      </Button>
      <Button variant="outline" size="sm" disabled={busy} onClick={onKeep}>
        Keep it
      </Button>
    </div>
  )
}

function Problem({ text }: { text: string | null }) {
  if (text === null) return null
  return (
    <p role="alert" className="text-xs text-destructive">
      {text}
    </p>
  )
}

function ReadyButtons({
  proposal,
  edit,
}: {
  proposal: Proposal
  edit: { disabled: boolean; onEdit: () => void } | null
}) {
  const merge = useMergeProposal(proposal.id)
  const closing = useCloseProposal(proposal, "Discarded the proposal")
  const hintId = useId()
  const canMerge = proposal.allowed_actions.includes("merge")
  const canDiscard = proposal.allowed_actions.includes("discard")
  const hint = applyHint(proposal)
  const busy = merge.isPending || closing.discard.isPending

  function apply() {
    if (hint !== null || busy) return
    closing.setProblem(null)
    merge.mutate(
      { revision: proposal.revision, choices: [] },
      {
        onSuccess: (merged) =>
          toast.success(
            merged.merged_version === null
              ? "Applied; the dashboard already had this change"
              : `Applied as version ${merged.merged_version}`
          ),
        onError: (error) =>
          closing.setProblem(problemText(error, mergeProblems)),
      }
    )
  }

  return (
    <div className="flex flex-col gap-2 border-t pt-3">
      <div className="flex flex-wrap items-center gap-1.5">
        {canMerge ? (
          <Button
            size="sm"
            aria-disabled={hint !== null || undefined}
            aria-describedby={hint === null ? undefined : hintId}
            aria-busy={merge.isPending || undefined}
            disabled={busy}
            onClick={apply}
          >
            <CheckIcon aria-hidden="true" />
            {applyLabel(proposal)}
          </Button>
        ) : null}
        {canDiscard && !closing.confirming ? (
          <Button
            variant="outline"
            size="sm"
            disabled={busy}
            onClick={() => closing.setConfirming(true)}
          >
            Discard
          </Button>
        ) : null}
        {edit === null ? null : (
          <Button
            variant="ghost"
            size="sm"
            disabled={edit.disabled}
            focusableWhenDisabled
            onClick={edit.onEdit}
          >
            Edit the request
          </Button>
        )}
        {hint === null ? null : (
          <Link
            {...proposalLink(proposal.id)}
            className={cn(buttonVariants({ variant: "ghost", size: "sm" }))}
          >
            Open proposal
          </Link>
        )}
      </div>
      {closing.confirming ? (
        <ConfirmClose
          verb="Discard"
          busy={busy}
          pending={closing.discard.isPending}
          onConfirm={closing.close}
          onKeep={() => closing.setConfirming(false)}
        />
      ) : null}
      {hint === null || !canMerge ? null : (
        <p id={hintId} className="text-xs text-muted-foreground">
          {hint}
        </p>
      )}
      <Problem text={closing.problem} />
    </div>
  )
}

function ViewToggle({
  diff,
  onPreview,
  onDiff,
}: {
  diff: boolean
  onPreview: () => void
  onDiff: () => void
}) {
  const item =
    "h-6 rounded-chip border px-2 text-13 font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring"
  const on = "border-border bg-background text-foreground"
  const off = "border-transparent text-muted-foreground hover:text-foreground"
  return (
    <div
      role="group"
      aria-label="Proposal view"
      className="flex flex-none items-center gap-0.5 rounded-control bg-muted p-0.5"
    >
      <button
        type="button"
        aria-pressed={!diff}
        className={cn(item, diff ? off : on)}
        onClick={onPreview}
      >
        Preview
      </button>
      <button
        type="button"
        aria-pressed={diff}
        className={cn(item, diff ? on : off)}
        onClick={onDiff}
      >
        Spec diff
      </button>
    </div>
  )
}

function ReadyProposal({
  proposal,
  dashboardTitle,
}: {
  proposal: Proposal
  dashboardTitle: string | undefined
}) {
  const runId = proposal.run_id ?? proposal.id
  const editable = useProposalEdit(proposal.run_id)
  const [editing, setEditing] = useState(false)
  const slot = useContext(RailSlotContext)
  const openTab = useRailStore((state) => state.openTab)
  const [view, setView] = useState<"preview" | "diff">("preview")
  const inRail = slot !== null && slot.shown === runId
  const diffInline = view === "diff" && !inRail
  return (
    <>
      <div className="flex flex-wrap items-center gap-x-3.5 gap-y-2 text-13">
        <Counts proposal={proposal} />
        <DashboardStep proposal={proposal} dashboardTitle={dashboardTitle} />
        <span className="ml-auto">
          <ViewToggle
            diff={diffInline}
            onPreview={() => setView("preview")}
            onDiff={() => {
              setView("diff")
              if (slot !== null) openTab("diff", runId)
            }}
          />
        </span>
      </div>
      <RailSpecDiff
        requestId={runId}
        header={specDiffHeader(proposal, dashboardTitle)}
        fallback={diffInline ? <SpecDiff proposal={proposal} /> : null}
      >
        <SpecDiff proposal={proposal} />
      </RailSpecDiff>
      {diffInline ? null : <Preview proposal={proposal} />}
      <Removals proposal={proposal} />
      {editing && editable !== null ? (
        <div className="border-t pt-3">
          <EditRequestForm
            run={editable.run}
            prompt={editable.prompt}
            edit={editable.edit}
            onDone={() => setEditing(false)}
          />
        </div>
      ) : (
        <ReadyButtons
          proposal={proposal}
          edit={
            editable === null
              ? null
              : {
                  disabled: editable.edit.disabled,
                  onEdit: () => setEditing(true),
                }
          }
        />
      )}
    </>
  )
}

function WaitingProposal({
  proposal,
  dashboardTitle,
  viewerId,
}: {
  proposal: Proposal
  dashboardTitle: string | undefined
  viewerId: string
}) {
  const view = proposalView(proposal, viewerId, dashboardTitle)
  const closing = useCloseProposal(proposal, "Withdrew the proposal")
  const editor = proposal.waiting_for?.user ?? null
  const canWithdraw = proposal.allowed_actions.includes("discard")
  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-2">
        {view.note === null ? (
          <span className="flex-1">
            <StatusLabel tone={view.tone}>{view.status}</StatusLabel>
          </span>
        ) : (
          <p className="flex min-w-[min(100%,16rem)] flex-1 items-start gap-1.5 text-13">
            {editor === null ? null : (
              <AuthorMark mark={markOfAuthor(editor)} size={20} />
            )}
            <span className="min-w-0">{view.note}</span>
          </p>
        )}
        <div className="flex items-center gap-1.5">
          <Link
            {...proposalLink(proposal.id)}
            className={cn(buttonVariants({ variant: "outline", size: "sm" }))}
          >
            Open proposal
          </Link>
          {canWithdraw && !closing.confirming ? (
            <Button
              variant="ghost"
              size="sm"
              disabled={closing.discard.isPending}
              onClick={() => closing.setConfirming(true)}
            >
              Withdraw
            </Button>
          ) : null}
        </div>
      </div>
      {closing.confirming ? (
        <ConfirmClose
          verb="Withdraw"
          busy={closing.discard.isPending}
          pending={closing.discard.isPending}
          onConfirm={closing.close}
          onKeep={() => closing.setConfirming(false)}
        />
      ) : null}
      <Problem text={closing.problem} />
    </div>
  )
}

function ClosedProposal({
  proposal,
  dashboardTitle,
  viewerId,
}: {
  proposal: Proposal
  dashboardTitle: string | undefined
  viewerId: string
}) {
  const view = proposalView(proposal, viewerId, dashboardTitle)
  return (
    <>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-13">
        <StatusLabel tone={view.tone}>{view.status}</StatusLabel>
        <DashboardStep proposal={proposal} dashboardTitle={dashboardTitle} />
      </div>
      <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-13">
        <Counts proposal={proposal} />
        {view.note === null ? null : (
          <span className="text-muted-foreground">{view.note}</span>
        )}
        <Link
          {...proposalLink(proposal.id)}
          className={cn(
            buttonVariants({ variant: "ghost", size: "sm" }),
            "ml-auto"
          )}
        >
          Open proposal
        </Link>
      </div>
    </>
  )
}

function ProposalBody({
  proposal,
  dashboardTitle,
  viewerId,
}: {
  proposal: Proposal
  dashboardTitle: string | undefined
  viewerId: string
}) {
  const base = useQuery(
    dashboardVersionQuery(proposal.dashboard_id, proposal.base_version)
  )
  const title = base.data?.dashboard.title ?? dashboardTitle
  if (proposal.state !== "open") {
    return (
      <ClosedProposal
        proposal={proposal}
        dashboardTitle={title}
        viewerId={viewerId}
      />
    )
  }
  if (waitsForEditors(proposal)) {
    return (
      <WaitingProposal
        proposal={proposal}
        dashboardTitle={title}
        viewerId={viewerId}
      />
    )
  }
  return <ReadyProposal proposal={proposal} dashboardTitle={title} />
}

export function RunProposal({
  proposalId,
  dashboardTitle,
}: {
  proposalId: string
  dashboardTitle?: string | undefined
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const query = useQuery(proposalQuery(proposalId))
  const proposal = query.data
  if (proposal === undefined) {
    return (
      <p className="text-13 text-muted-foreground">
        {query.isError
          ? loadProblemText(query.error)
          : "Loading the proposal..."}
      </p>
    )
  }
  return (
    <section aria-label="Proposal" className="flex flex-col gap-3">
      <ProposalBody
        proposal={proposal}
        dashboardTitle={dashboardTitle}
        viewerId={principal.id}
      />
    </section>
  )
}
