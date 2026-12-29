import { useEffect, useId, useState, type ReactNode } from "react"
import { useRouteContext } from "@tanstack/react-router"

import { ContextChips, type ContextChip } from "@/chat/context-chips"
import { ImportLink } from "@/chat/import-link"
import { NoAgentNote } from "@/chat/no-agent-note"
import { historyStep } from "@/chat/prompt-history"
import { promptCounter } from "@/chat/prompt-length"
import { commandLabels } from "@/chat/slash-commands"
import { MentionButton } from "@/comments/mention-button"
import { RunStarted } from "@/comments/run-started"
import { Button } from "@/components/ui/button"
import { useCoarsePointer } from "@/lib/coarse-pointer"
import { liveRegionText } from "@/lib/live-region"
import { isEditableTarget, isModEnter, sendsOnEnter } from "@/lib/shortcuts"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"
import { useServerOffers } from "@/api/me"
import { useAgentInfo } from "@/observebase/queries"
import { StopRequestButton } from "@/observebase/request-actions"
import { PromptPicker } from "@/prompts/prompt-picker"
import { MessageField } from "@/message-field/message-field"
import type { FieldKeyEvent } from "@/message-field/text-field"
import { usePromptPicker } from "@/prompts/use-prompt-picker"

import {
  ComposerSendButton,
  composerFrameClass,
  composerFullTextClass,
  composerMentionClass,
  composerRoundButtonClass,
  ModelControl,
  RecipientLine,
  SignalKindChip,
} from "./composer-parts"
import { CommentContext, CommentFooter } from "./comment-box"
import { DeliveryNote } from "./delivery-note"
import { ResponderPicker } from "./responder-menu"
import type { ResponderState } from "./use-responder"
import { ThingPicker } from "./thing-picker"
import {
  chipsWithTime,
  contextSummary,
  mergedContext,
  spanToRemove,
  timeChip,
  type Mark,
  type Thing,
} from "./tokens"
import { UnreadableNotice } from "./unreadable-notice"
import { everyoneHere, type ComposerModel } from "./use-composer"
import { useThingPicker } from "./use-thing-picker"

export type ComposerSize = "full" | "line" | "comment"

type ComposerProps = {
  model: ComposerModel
  size: ComposerSize
  placeholder: string
  label?: string
  formLabel?: string
  chips?: ReactNode
  contextChips?: ContextChip[]
  context?: string | undefined
  things?: readonly Thing[]
  notice?: ReactNode
  hint?: ReactNode
  disabledReason?: string | null
  rows?: number
  autoFocus?: boolean
  disabled?: boolean
  promptPicker?: boolean
  importLink?: boolean
  onlyYou?: boolean | undefined
  fill?: boolean
  runShown?: (runId: string) => boolean
  queues?: boolean
}

const keyboardHint =
  "Enter sends. Shift+Enter adds a new line. Up arrow recalls an earlier prompt. Type a slash for commands, a hash to name a thing."

export const holdingText = "Sending when the agent is ready"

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

function cancelsHold(model: ComposerModel, event: FieldKeyEvent): boolean {
  if (event.key !== "Escape" || !model.holding) return false
  event.preventDefault()
  model.cancelHold()
  return true
}

function useKeyDown(
  model: ComposerModel,
  send: () => void,
  extra: (event: FieldKeyEvent) => boolean
) {
  const coarse = useCoarsePointer()
  return (event: FieldKeyEvent) => {
    if (extra(event)) return
    if (
      (isModEnter(event) && !event.nativeEvent.isComposing) ||
      sendsOnEnter(event, coarse)
    ) {
      event.preventDefault()
      send()
      return
    }
    const step = historyStep(event, model.text === "", model.browsingHistory)
    if (step !== null) {
      if (model.recall(step) || model.browsingHistory) event.preventDefault()
      return
    }
    if (
      event.key === "Backspace" &&
      model.text === "" &&
      model.command !== null
    ) {
      event.preventDefault()
      model.clearCommand()
    }
  }
}

function deletesToken(model: ComposerModel, event: FieldKeyEvent): boolean {
  if (event.key !== "Backspace" && event.key !== "Delete") return false
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey)
    return false
  const element = model.field.current
  if (element === null) return false
  const span = spanToRemove(
    [...model.tokens, ...model.mentions],
    { start: element.selectionStart, end: element.selectionEnd },
    event.key
  )
  if (span === null) return false
  event.preventDefault()
  model.removeSpan(span)
  return true
}

function marksOf(model: ComposerModel): Mark[] {
  const unreadable = new Set(model.unreadable)
  return [
    ...model.tokens.map((token) => ({
      start: token.start,
      end: token.end,
      kind: unreadable.has(token)
        ? ("unreadable" as const)
        : ("thing" as const),
    })),
    ...model.mentions.map((span) => ({ ...span, kind: "mention" as const })),
    ...(model.time === null
      ? []
      : [
          {
            start: model.time.start,
            end: model.time.end,
            kind: "time" as const,
          },
        ]),
  ]
}

function useSlashFocus(model: ComposerModel, enabled: boolean) {
  const { field } = model
  useEffect(() => {
    if (!enabled) return
    function focusOnSlash(event: globalThis.KeyboardEvent) {
      if (
        event.key !== "/" ||
        event.defaultPrevented ||
        event.isComposing ||
        event.ctrlKey ||
        event.metaKey ||
        event.altKey ||
        isEditableTarget(event.target)
      ) {
        return
      }
      const element = field.current
      if (element === null || element.disabled) return
      event.preventDefault()
      element.focus()
    }
    window.addEventListener("keydown", focusOnSlash)
    return () => window.removeEventListener("keydown", focusOnSlash)
  }, [field, enabled])
}

function Feedback({
  model,
  errorId,
  runShown,
}: {
  model: ComposerModel
  errorId: string
  runShown: ((runId: string) => boolean) | undefined
}) {
  const startedRun = model.started?.sent.run ?? null
  const startedShown = startedRun !== null && runShown?.(startedRun.id) === true
  return (
    <div data-slot="composer-feedback" className="flex flex-col gap-1 text-13">
      {model.holding ? (
        <p role="status" className="text-xs text-muted-foreground">
          {holdingText}
        </p>
      ) : null}
      {model.unreadable.length > 0 ? (
        <UnreadableNotice
          tokens={model.unreadable}
          onRemove={(token) => model.removeSpan(token)}
        />
      ) : model.sendBlock !== null ? (
        <p className="text-xs text-muted-foreground">{model.sendBlock}</p>
      ) : null}
      {model.failure !== null ? (
        <p id={errorId} role="alert" className="text-xs text-status-critical">
          {model.failure.text}
        </p>
      ) : null}
      {model.leftOut === null ? null : (
        <p role="status" className="text-xs text-muted-foreground">
          {model.leftOut}
        </p>
      )}
      {model.outcome === null ? null : (
        <DeliveryNote
          outcome={model.outcome}
          onCancelled={model.dismissOutcome}
        />
      )}
      {model.started === null || startedShown ? null : (
        <RunStarted
          run={model.started.sent.run}
          refusal={model.started.sent.runRefusal}
          agentName={model.started.agentName}
        />
      )}
      <span role="status" className="sr-only">
        {liveRegionText(model.announcement.text, model.announcement.count)}
      </span>
    </div>
  )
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

function PickerPopup({
  picker,
}: {
  picker: ReturnType<typeof usePromptPicker>
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  return <PromptPicker picker={picker} principalId={principal.id} />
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

export function Composer(props: ComposerProps) {
  return props.size === "full" ? (
    <FullComposer {...props} />
  ) : (
    <ComposerBox {...props} />
  )
}

function FullComposer(props: ComposerProps) {
  const agent = useAgentInfo()
  const builtinOff = !useServerOffers().builtin_agent
  if (agent.data?.available !== false || builtinOff) {
    return <ComposerBox {...props} />
  }
  const { failure } = props.model
  return (
    <div className="flex w-full flex-col gap-1.5">
      {failure === null ? null : (
        <p role="alert" className="text-xs text-status-critical">
          {failure.text}
        </p>
      )}
      <NoAgentNote />
    </div>
  )
}

function ComposerBox({
  model,
  size,
  placeholder,
  label = "Message the agent",
  formLabel = label,
  chips,
  contextChips = [],
  context,
  things = [],
  notice,
  hint,
  disabledReason = null,
  rows = 2,
  autoFocus = false,
  disabled = false,
  promptPicker = false,
  importLink = false,
  onlyYou,
  fill = false,
  runShown,
  queues = false,
}: ComposerProps) {
  const { field } = model
  const full = size === "full"
  const comment = size === "comment"
  const coarse = useCoarsePointer()
  const narrow = useNarrow()
  const errorId = useId()
  const hintId = useId()
  const counterId = useId()
  const contextId = useId()
  const [caret, setCaret] = useState<number | null>(null)
  const [timeOpen, setTimeOpen] = useState(false)
  const tokenPicker = useThingPicker({
    enabled: !model.pending,
    text: model.text,
    caret,
    pageThings: things,
    onInsert: model.insertThing,
  })
  const picker = usePromptPicker({
    enabled: promptPicker,
    commands: model.commands,
    value: model.text,
    onCommand: (command) => {
      const text = `/${command} `
      model.setText(text, text.length)
    },
    onFill: (body) => {
      model.replaceText(body)
      requestAnimationFrame(() => {
        const element = field.current
        if (element === null) return
        element.setSelectionRange(element.value.length, element.value.length)
      })
    },
  })
  const unavailable = disabled || disabledReason !== null
  function send() {
    if (unavailable) return
    void model.submit()
  }
  const onKeyDown = useKeyDown(
    model,
    send,
    (event) =>
      cancelsHold(model, event) ||
      tokenPicker.handleKeyDown(event) ||
      picker.handleKeyDown(event) ||
      deletesToken(model, event)
  )
  const counter = promptCounter(model.wire)
  const marks = marksOf(model)
  useSlashFocus(model, full)

  const { time } = model
  const pageChips = chipsWithTime(
    contextChips,
    time === null
      ? null
      : timeChip(time, {
          open: timeOpen,
          onOpenChange: setTimeOpen,
          onUndo: () => model.dismissTime(time),
          onChoose: (choice) => model.chooseTime(time, choice),
        })
  )
  const allChips: ContextChip[] = [
    ...(model.command === null
      ? []
      : [
          {
            id: "command",
            label: commandLabels[model.command],
            onRemove: () => {
              model.clearCommand()
              field.current?.focus()
            },
          },
        ]),
    ...pageChips,
  ]
  const summary = contextSummary(mergedContext(pageChips, model.tokens))
  const describedBy =
    [
      full && !coarse ? hintId : null,
      counter !== null ? counterId : null,
      summary === "" ? null : contextId,
      model.failure !== null ? errorId : null,
    ]
      .filter((id) => id !== null)
      .join(" ") || undefined
  const sendDisabled =
    model.pending ||
    model.responder.resolving ||
    model.responder.failed ||
    model.holding ||
    unavailable ||
    model.sendBlock !== null ||
    model.ask?.waiting === true ||
    (model.wire === "" && (!full || model.runningRequestId !== undefined))
  const sendOrStop = (
    <SendAndStop
      model={model}
      label={sendLabel(model, size, queues)}
      disabled={sendDisabled}
    />
  )
  const showsChips =
    model.command !== null || pageChips.length > 0 || chips !== undefined
  const chipRow = showsChips ? (
    <div className="flex flex-wrap items-center gap-1.5 px-3 pt-2.5">
      {chips}
      <ContextChips chips={allChips} />
    </div>
  ) : null
  const mentionButton = (
    <MentionButton
      agents={model.agents}
      users={model.users}
      target={model.mentionTarget}
      onPick={model.picks.pick}
      field={field}
      value={model.text}
      onChange={model.replaceText}
      open={model.mention.open}
      onOpenChange={model.mention.onOpenChange}
      replaceFrom={model.mention.replaceFrom}
      disabled={model.pending || unavailable}
      className={composerMentionClass}
    />
  )
  const fieldBox = (
    <div
      className={cn(
        "relative min-w-0",
        fill && "flex min-h-0 flex-auto self-stretch"
      )}
    >
      <MessageField
        field={field}
        label={label}
        value={model.text}
        rows={full && !narrow ? rows : 1}
        placeholder={
          model.answering
            ? placeholder
            : (model.messagePlaceholder ?? placeholder)
        }
        marks={marks}
        readOnly={model.pending}
        disabled={unavailable}
        autoFocus={autoFocus}
        invalid={model.failure?.invalid === true || counter?.over === true}
        attributes={{
          ...(describedBy === undefined
            ? {}
            : { "aria-describedby": describedBy }),
          ...(tokenPicker.open
            ? tokenPicker.textareaAttributes
            : picker.textareaAttributes),
        }}
        enterKeyHint={coarse ? "enter" : "send"}
        textClassName={composerFullTextClass}
        heightClassName={full ? "max-h-60" : "max-h-64"}
        fill={fill}
        onChange={(value, at) => {
          model.setText(value, at)
          picker.onValueChange(value)
          setCaret(at)
        }}
        onCaret={setCaret}
        onClick={(at) => {
          if (model.browsingHistory) model.stopBrowsing()
          const { time } = model
          if (time !== null && at > time.start && at < time.end) {
            setTimeOpen(true)
          }
        }}
        onBlur={() => {
          picker.dismiss()
          setCaret(null)
        }}
        onKeyDown={onKeyDown}
      />
    </div>
  )

  return (
    <div
      className={cn(
        "flex w-full flex-col gap-1.5",
        fill && "min-h-0 flex-auto"
      )}
    >
      {notice}
      <div className={cn("relative", fill && "flex min-h-0 flex-auto")}>
        <form
          aria-label={formLabel}
          data-size={size}
          onSubmit={(event) => {
            event.preventDefault()
            send()
          }}
          className={cn(
            composerFrameClass,
            "@container/composer",
            fill && "min-h-0 flex-auto"
          )}
        >
          {comment && context !== undefined ? (
            <CommentContext text={context} />
          ) : null}
          {chipRow}
          {fieldBox}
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
                  field.current?.focus()
                }}
              />
            ) : null}
            {full ? null : mentionButton}
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
              {comment ? (
                <CommentFooter
                  ask={model.ask}
                  field={field}
                  onlyYou={onlyYou}
                />
              ) : narrow ? null : full &&
                model.responder.active &&
                model.responder.current === null &&
                !queues ? (
                <ResponderPicker
                  state={model.responder}
                  field={model.field}
                  variant="line"
                />
              ) : (
                <RecipientLine
                  recipient={shownRecipient(model)}
                  picker={recipientPicker(model, full)}
                  landing={model.landing}
                  onlyYou={
                    full && (model.landing !== null || model.responder.locked)
                      ? model.delivery.visibleTo === "me"
                      : null
                  }
                />
              )}
              <Counter id={counterId} model={model} />
            </div>
            {importLink && !narrow ? <ImportLink /> : null}
            {model.takesModel && (full || model.delivery.to === "agent") ? (
              <ModelControl compact={narrow} />
            ) : null}
            {sendOrStop}
          </div>
          {full && !coarse ? (
            <p id={hintId} className="sr-only">
              {keyboardHint}
            </p>
          ) : null}
        </form>
        {picker.open ? <PickerPopup picker={picker} /> : null}
        {tokenPicker.open ? <ThingPicker picker={tokenPicker} /> : null}
      </div>
      {summary === "" ? null : (
        <p id={contextId} className="sr-only">
          {summary}
        </p>
      )}
      {tokenPicker.announcement !== "" ? (
        <p role="status" className="sr-only">
          {tokenPicker.announcement}
        </p>
      ) : null}
      {picker.announcement !== "" ? (
        <p role="status" className="sr-only">
          {picker.announcement}
        </p>
      ) : null}
      {model.answering && !comment ? (
        <p className="text-xs text-muted-foreground">
          Your reply answers {model.recipient}&apos;s question.
        </p>
      ) : null}
      {disabledReason !== null || hint !== undefined ? (
        <p className="text-xs text-muted-foreground">
          {disabledReason ?? hint}
        </p>
      ) : null}
      <Feedback model={model} errorId={errorId} runShown={runShown} />
    </div>
  )
}
