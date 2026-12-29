import { useState, type ComponentProps, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { observationKeys } from "@/api/keys"
import { AuthorMark } from "@/components/author-mark"
import { RelativeTime } from "@/components/relative-time"
import { Button } from "@/components/ui/button"
import { markOf } from "@/lib/author"
import { formatDate } from "@/lib/date-format"
import { observebaseRequestQuery } from "@/observebase/queries"

import { blockWriteProblem } from "./errors"
import { useDiscardBlock, useKeepBlock, type Block } from "./queries"

type Props = {
  block: Block
  children: ReactNode
  onKept: () => void
  onDiscarded: () => void
}

type Pressed = "keep" | "discard"

function requestedCaption(
  createdBy: Pick<Block["created_by"], "label" | "run_id" | "acting_for">,
  runAt: string | null
): string {
  if (createdBy.run_id === null) return `${createdBy.label} suggests this block`
  const asker = createdBy.acting_for?.name ?? createdBy.label
  const ms = runAt === null ? Number.NaN : Date.parse(runAt)
  return Number.isNaN(ms)
    ? `Requested by ${asker}`
    : `Requested by ${asker} · from the run at ${formatDate(ms, "HH:mm")}`
}

function isAnswerFromChat(block: Block): boolean {
  return block.kind === "run" && block.created_by.run_id === null
}

function AnswerProposer({ block }: { block: Block }) {
  return (
    <div className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
      <AuthorMark mark={markOf(block.created_by)} />
      <span className="text-13 font-semibold text-foreground">
        {block.created_by.label}
      </span>
      <span>proposes from their chat</span>
      <span className="ml-auto">
        <RelativeTime iso={block.created_at} />
      </span>
    </div>
  )
}

function RequestCaption({ block }: { block: Block }) {
  const runId = block.created_by.run_id
  const run = useQuery({
    ...observebaseRequestQuery(runId ?? ""),
    enabled: runId !== null,
    retry: false,
  }).data
  const caption = requestedCaption(
    block.created_by,
    run === undefined
      ? null
      : (run.finished_at ?? run.started_at ?? run.created_at)
  )
  return <p className="text-xs text-muted-foreground">{caption}</p>
}

function DecisionButton({
  pending,
  pressed,
  ...button
}: Pick<ComponentProps<typeof Button>, "variant" | "onClick" | "children"> & {
  pending: boolean
  pressed: boolean
}) {
  return (
    <Button
      size="sm"
      aria-disabled={pending || undefined}
      aria-busy={(pending && pressed) || undefined}
      {...button}
    />
  )
}

export function RequestedBlock({
  block,
  children,
  onKept,
  onDiscarded,
}: Props) {
  const queryClient = useQueryClient()
  const keep = useKeepBlock(block.observation_id)
  const discard = useDiscardBlock(block.observation_id)
  const [pressed, setPressed] = useState<Pressed | null>(null)
  const canKeep = block.allowed_actions.includes("keep")
  const canDiscard = block.allowed_actions.includes("discard")
  const pending = keep.isPending || discard.isPending

  function fail(error: unknown) {
    const problem = blockWriteProblem(error)
    toast.error(problem.text)
    if (problem.kind === "refused") {
      void queryClient.invalidateQueries({
        queryKey: observationKeys.one(block.observation_id),
        exact: true,
      })
    }
  }

  function keepIt() {
    if (pending) return
    setPressed("keep")
    keep.mutate(
      { blockId: block.id, version: block.version },
      { onSuccess: onKept, onError: fail }
    )
  }

  function discardIt() {
    if (pending) return
    setPressed("discard")
    discard.mutate(
      { blockId: block.id },
      { onSuccess: onDiscarded, onError: fail }
    )
  }

  return (
    <div className="flex flex-col gap-3 rounded-card border border-dashed border-primary p-3">
      {isAnswerFromChat(block) ? (
        <AnswerProposer block={block} />
      ) : (
        <RequestCaption block={block} />
      )}
      {children}
      {canKeep || canDiscard ? (
        <div className="flex flex-wrap items-center gap-2">
          {canKeep ? (
            <DecisionButton
              pending={pending}
              pressed={pressed === "keep"}
              onClick={keepIt}
            >
              Keep
            </DecisionButton>
          ) : null}
          {canDiscard ? (
            <DecisionButton
              variant="outline"
              pending={pending}
              pressed={pressed === "discard"}
              onClick={discardIt}
            >
              Discard
            </DecisionButton>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}
