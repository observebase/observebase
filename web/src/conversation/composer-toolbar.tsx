import { type ReactNode } from "react"

import { promptCounter } from "@/chat/prompt-length"
import { MentionButton } from "@/comments/mention-button"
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
import type { ComposerModel } from "./use-composer"

export type ComposerSize = "full" | "line"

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

function recipientPicker(model: ComposerModel): ReactNode {
  if (!model.responder.active || hasNoChoice(model.responder)) return undefined
  return (
    <ResponderPicker
      state={model.responder}
      field={model.field}
      variant="line"
    />
  )
}

function sendLabelOf(model: ComposerModel): string {
  if (model.queues) return "Queue a follow-up"
  if (model.offers.writesTo === "people") {
    return model.ask?.ticked === true ? "Ask" : "Comment"
  }
  return model.answering ? "Send answer" : "Send"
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

function cannotSend(model: ComposerModel): boolean {
  const { responder } = model
  return (
    model.pending ||
    responder.resolving ||
    responder.failed ||
    model.holding ||
    model.sendBlock !== null ||
    model.ask?.waiting === true ||
    (model.wire === "" &&
      (!model.offers.emptySendExplains || model.runningRequestId !== undefined))
  )
}

function Recipient({
  model,
  size,
  onlyYou,
}: {
  model: ComposerModel
  size: ComposerSize
  onlyYou: boolean | undefined
}) {
  const narrow = useNarrow()
  const full = size === "full"
  const { responder } = model
  if (model.offers.writesTo === "people") {
    return (
      <CommentFooter ask={model.ask} field={model.field} onlyYou={onlyYou} />
    )
  }
  if (narrow) return null
  if (full && responder.active && responder.current === null && !model.queues) {
    return (
      <ResponderPicker state={responder} field={model.field} variant="line" />
    )
  }
  return (
    <RecipientLine
      recipient={shownRecipient(model)}
      picker={recipientPicker(model)}
      landing={model.landing}
      onlyYou={
        full &&
        (model.landing !== null || responder.locked || !responder.active)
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
  onlyYou,
  sendLabel = sendLabelOf(model),
  counterId,
}: {
  model: ComposerModel
  size: ComposerSize
  unavailable: boolean
  onlyYou: boolean | undefined
  sendLabel?: string | undefined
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
      {!model.offers.mentions ? null : (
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
        <Recipient model={model} size={size} onlyYou={onlyYou} />
        <Counter id={counterId} model={model} />
      </div>
      {model.takesModel && model.delivery.to === "agent" ? (
        <ModelControl compact={narrow} />
      ) : null}
      <SendAndStop
        model={model}
        label={sendLabel}
        disabled={cannotSend(model) || unavailable}
      />
    </div>
  )
}
