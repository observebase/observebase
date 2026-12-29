import { type ReactNode } from "react"

import { ImportLink } from "@/chat/import-link"
import { promptCounter } from "@/chat/prompt-length"
import { MentionButton } from "@/comments/mention-button"
import { Button } from "@/components/ui/button"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"
import { StopRequestButton } from "@/observebase/request-actions"

import {
  ComposerSendButton,
  composerMentionClass,
  composerRoundButtonClass,
  ModelControl,
  RecipientLine,
  SignalKindChip,
} from "./composer-parts"
import { CommentFooter } from "./comment-box"
import { ResponderPicker } from "./responder-menu"
import type { ResponderState } from "./use-responder"
import { everyoneHere, type ComposerModel } from "./use-composer"

export type ComposerSize = "full" | "line" | "comment"

const roundButtonClass = composerRoundButtonClass

function shownRecipient({ delivery, recipient }: ComposerModel): string | null {
  return delivery.to === "agent" && delivery.visibleTo === "me"
    ? null
    : recipient
}

function hasNoChoice(responder: ResponderState): boolean {
  const { current, groups, locked, failed, resolving } = responder
  return (
    (current?.kind === "builtin" || current?.kind === "custom") &&
    !failed &&
    !resolving &&
    (locked || groups.length === 0)
  )
}

function recipientPicker(model: ComposerModel, full: boolean): ReactNode {
  if (model.responder.active && !hasNoChoice(model.responder)) {
    return (
      <ResponderPicker
        state={model.responder}
        field={model.field}
        variant="line"
      />
    )
  }
  if (full || !model.flips.to) return undefined
  const toAgent = model.delivery.to === "agent"
  return (
    <Button
      type="button"
      variant="ghost"
      size="xs"
      className="-ml-1.5 font-normal text-muted-foreground"
      aria-label={`To: ${model.recipient}. ${toAgent ? `Send to ${everyoneHere}` : "Ask the agent"}`}
      title={toAgent ? `Send to ${everyoneHere}` : "Ask the agent"}
      onClick={model.turnTo}
    >
      To: {model.recipient}
    </Button>
  )
}

function sendLabel(
  model: ComposerModel,
  size: ComposerSize,
  queues: boolean
): string {
  if (queues) return "Queue a follow-up"
  if (size === "comment") return model.ask?.ticked === true ? "Ask" : "Comment"
  if (model.answering) return "Send answer"
  if (size === "full" || model.delivery.to !== "agent") return "Send"
  return `Send and ask ${model.recipient}`
}

function SendAndStop({
  model,
  label,
  disabled,
}: {
  model: ComposerModel
  label: string
  disabled: boolean
}) {
  const send = <SendButton model={model} label={label} disabled={disabled} />
  if (model.runningRequestId === undefined || model.wire !== "") return send
  return (
    <StopRequestButton
      requestId={model.runningRequestId}
      className={roundButtonClass}
      fallback={send}
    />
  )
}

function SendButton({
  model,
  label,
  disabled,
}: {
  model: ComposerModel
  label: string
  disabled: boolean
}) {
  return (
    <ComposerSendButton
      label={label}
      empty={model.wire === ""}
      disabled={disabled}
      busy={model.pending}
    />
  )
}

function Counter({ id, model }: { id: string; model: ComposerModel }) {
  const counter = promptCounter(model.wire)
  if (counter === null) return null
  return (
    <span
      id={id}
      className={cn(
        "text-xs text-muted-foreground tabular-nums",
        counter.over && "font-medium text-destructive"
      )}
    >
      {counter.text}
      {counter.over ? ", too long" : null}
    </span>
  )
}

function cannotSend(model: ComposerModel, full: boolean): boolean {
  const { responder } = model
  return (
    model.pending ||
    responder.resolving ||
    responder.failed ||
    model.holding ||
    model.sendBlock !== null ||
    model.ask?.waiting === true ||
    (model.wire === "" && (!full || model.runningRequestId !== undefined))
  )
}

function Recipient({
  model,
  size,
  onlyYou,
  queues,
}: {
  model: ComposerModel
  size: ComposerSize
  onlyYou: boolean | undefined
  queues: boolean
}) {
  const narrow = useNarrow()
  const full = size === "full"
  const { responder } = model
  if (size === "comment") {
    return (
      <CommentFooter ask={model.ask} field={model.field} onlyYou={onlyYou} />
    )
  }
  if (narrow) return null
  if (full && responder.active && responder.current === null && !queues) {
    return (
      <ResponderPicker state={responder} field={model.field} variant="line" />
    )
  }
  return (
    <RecipientLine
      recipient={shownRecipient(model)}
      picker={recipientPicker(model, full)}
      landing={model.landing}
      onlyYou={
        full && (model.landing !== null || responder.locked)
          ? model.delivery.visibleTo === "me"
          : null
      }
    />
  )
}

export function ComposerToolbar({
  model,
  size,
  unavailable,
  queues,
  importLink,
  onlyYou,
  counterId,
}: {
  model: ComposerModel
  size: ComposerSize
  unavailable: boolean
  queues: boolean
  importLink: boolean
  onlyYou: boolean | undefined
  counterId: string
}) {
  const narrow = useNarrow()
  const full = size === "full"
  return (
    <div
      className={cn(
        "flex items-center gap-x-2 gap-y-1 pt-1 pr-2 pb-2 pl-3",
        full && "flex-wrap"
      )}
    >
      {full && model.signalKind !== null && model.command === null ? (
        <SignalKindChip
          value={model.signalKind}
          onChange={(next) => {
            model.setSignalKind(next)
            model.field.current?.focus()
          }}
        />
      ) : null}
      {full ? null : (
        <MentionButton
          agents={model.agents}
          users={model.users}
          target={model.mentionTarget}
          onPick={model.picks.pick}
          field={model.field}
          value={model.text}
          onChange={model.replaceText}
          open={model.mention.open}
          onOpenChange={model.mention.onOpenChange}
          replaceFrom={model.mention.replaceFrom}
          disabled={model.pending || unavailable}
          className={composerMentionClass}
        />
      )}
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
        <Recipient
          model={model}
          size={size}
          onlyYou={onlyYou}
          queues={queues}
        />
        <Counter id={counterId} model={model} />
      </div>
      {importLink && !narrow ? <ImportLink /> : null}
      {model.takesModel && (full || model.delivery.to === "agent") ? (
        <ModelControl compact={narrow} />
      ) : null}
      <SendAndStop
        model={model}
        label={sendLabel(model, size, queues)}
        disabled={cannotSend(model, full) || unavailable}
      />
    </div>
  )
}
