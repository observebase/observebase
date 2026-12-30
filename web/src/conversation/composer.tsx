import { useEffect, useId, useState, type ReactNode } from "react"
import { useRouteContext } from "@tanstack/react-router"

import { ContextChips, type ContextChip } from "@/chat/context-chips"
import { NoAgentNote } from "@/chat/no-agent-note"
import { historyStep } from "@/chat/prompt-history"
import { promptCounter } from "@/chat/prompt-length"
import { commandLabels } from "@/chat/slash-commands"
import { RunStarted } from "@/comments/run-started"
import { useCoarsePointer } from "@/lib/coarse-pointer"
import { liveRegionText } from "@/lib/live-region"
import { isEditableTarget, isModEnter, sendsOnEnter } from "@/lib/shortcuts"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"
import { useServerOffers } from "@/api/me"
import { useAgentInfo } from "@/observebase/queries"
import { PromptPicker } from "@/prompts/prompt-picker"
import { MessageField } from "@/message-field/message-field"
import type { FieldKeyEvent } from "@/message-field/text-field"
import { usePromptPicker } from "@/prompts/use-prompt-picker"

import { composerFrameClass, composerFullTextClass } from "./composer-parts"
import type { ComposerOffers } from "./composer-rules"
import { ComposerToolbar, type ComposerSize } from "./composer-toolbar"
import { CommentContext } from "./comment-box"
import { DeliveryNote } from "./delivery-note"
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
import { type ComposerModel } from "./use-composer"
import { useThingPicker } from "./use-thing-picker"
import { answersOutside } from "./responder"

export type { ComposerSize }

type ComposerProps = {
  model: ComposerModel
  size?: ComposerSize
  placeholder: string
  label?: string
  sendLabel?: string
  formLabel?: string
  chips?: ReactNode
  aboutChips?: readonly ContextChip[]
  context?: string | undefined
  things?: readonly Thing[]
  notice?: ReactNode
  hint?: ReactNode
  disabledReason?: string | null
  rows?: number
  autoFocus?: boolean
  disabled?: boolean
  onlyYou?: boolean | undefined
  fill?: boolean
  runShown?: (runId: string) => boolean
}

function keyboardHint({ savedPrompts, thingsAndTimes }: ComposerOffers) {
  return [
    "Enter sends. Shift+Enter adds a new line. Up arrow recalls an earlier prompt.",
    ...(savedPrompts ? ["Type a slash for commands."] : []),
    ...(thingsAndTimes ? ["Type a hash to name a thing."] : []),
  ].join(" ")
}

export const holdingText = "Sending when the agent is ready"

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

function PickerPopup({
  picker,
}: {
  picker: ReturnType<typeof usePromptPicker>
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  return <PromptPicker picker={picker} principalId={principal.id} />
}

export function Composer(props: ComposerProps) {
  return props.model.offers.writesTo === "agent" ? (
    <AgentComposer {...props} />
  ) : (
    <ComposerBox {...props} />
  )
}

function AgentComposer(props: ComposerProps) {
  const agent = useAgentInfo()
  const builtinOff = !useServerOffers().builtin_agent
  const othersAnswer = builtinOff && props.model.offers.otherAgents
  const outside = answersOutside(props.model.responder.current)
  if (agent.data?.available !== false || othersAnswer || outside) {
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

type Pickers = ReturnType<typeof usePickers>

function usePickers(model: ComposerModel, pageThings: readonly Thing[]) {
  const [caret, setCaret] = useState<number | null>(null)
  const things = useThingPicker({
    enabled: !model.pending && model.offers.thingsAndTimes,
    text: model.text,
    caret,
    pageThings,
    onInsert: model.insertThing,
  })
  const prompts = usePromptPicker({
    enabled: model.offers.savedPrompts,
    commands: model.commands,
    value: model.text,
    onCommand: (command) => {
      const text = `/${command} `
      model.setText(text, text.length)
    },
    onFill: (body) => {
      model.replaceText(body)
      requestAnimationFrame(() => {
        const element = model.field.current
        if (element === null) return
        element.setSelectionRange(element.value.length, element.value.length)
      })
    },
  })
  return { things, prompts, setCaret }
}

function useContextChips(
  model: ComposerModel,
  aboutChips: readonly ContextChip[]
) {
  const [timeOpen, setTimeOpen] = useState(false)
  const { time } = model
  const chips = chipsWithTime(
    [...model.contextChips, ...aboutChips],
    time === null
      ? null
      : timeChip(time, {
          open: timeOpen,
          onOpenChange: setTimeOpen,
          onUndo: () => model.dismissTime(time),
          onChoose: (choice) => model.chooseTime(time, choice),
        })
  )
  return { chips, openTime: () => setTimeOpen(true) }
}

function commandChips({
  command,
  clearCommand,
  field,
}: ComposerModel): ContextChip[] {
  if (command === null) return []
  return [
    {
      id: "command",
      label: commandLabels[command],
      onRemove: () => {
        clearCommand()
        field.current?.focus()
      },
    },
  ]
}

type ComposerIds = {
  error: string
  hint: string
  counter: string
  context: string
}

function descriptionOf(
  model: ComposerModel,
  ids: ComposerIds,
  shown: { hint: boolean; context: boolean }
): string | undefined {
  const described = [
    shown.hint ? ids.hint : null,
    promptCounter(model.wire) === null ? null : ids.counter,
    shown.context ? ids.context : null,
    model.failure === null ? null : ids.error,
  ].filter((id) => id !== null)
  return described.length === 0 ? undefined : described.join(" ")
}

function ComposerField({
  model,
  pickers,
  label,
  placeholder,
  describedBy,
  rows,
  full,
  fill,
  autoFocus,
  disabled,
  onKeyDown,
  onTimeClick,
}: {
  model: ComposerModel
  pickers: Pickers
  label: string
  placeholder: string
  describedBy: string | undefined
  rows: number
  full: boolean
  fill: boolean
  autoFocus: boolean
  disabled: boolean
  onKeyDown: (event: FieldKeyEvent) => void
  onTimeClick: () => void
}) {
  const coarse = useCoarsePointer()
  const narrow = useNarrow()
  const counter = promptCounter(model.wire)
  return (
    <div
      className={cn(
        "relative min-w-0",
        fill && "flex min-h-0 flex-auto self-stretch"
      )}
    >
      <MessageField
        field={model.field}
        label={label}
        value={model.text}
        rows={full && !narrow ? rows : 1}
        placeholder={
          model.answering
            ? placeholder
            : (model.messagePlaceholder ?? placeholder)
        }
        marks={marksOf(model)}
        readOnly={model.pending}
        disabled={disabled}
        autoFocus={autoFocus}
        invalid={model.failure?.invalid === true || counter?.over === true}
        attributes={{
          ...(describedBy === undefined
            ? {}
            : { "aria-describedby": describedBy }),
          ...(pickers.things.open
            ? pickers.things.textareaAttributes
            : pickers.prompts.textareaAttributes),
        }}
        enterKeyHint={coarse ? "enter" : "send"}
        textClassName={composerFullTextClass}
        heightClassName={full ? "max-h-60" : "max-h-64"}
        fill={fill}
        onChange={(value, at) => {
          model.setText(value, at)
          pickers.prompts.onValueChange(value)
          pickers.setCaret(at)
        }}
        onCaret={pickers.setCaret}
        onClick={(at) => {
          if (model.browsingHistory) model.stopBrowsing()
          const { time } = model
          if (time !== null && at > time.start && at < time.end) {
            onTimeClick()
          }
        }}
        onBlur={() => {
          pickers.prompts.dismiss()
          pickers.setCaret(null)
        }}
        onKeyDown={onKeyDown}
      />
    </div>
  )
}

function HiddenText({ id, text }: { id: string; text: string }) {
  if (text === "") return null
  return (
    <p id={id} className="sr-only">
      {text}
    </p>
  )
}

function PickerAnnouncement({ text }: { text: string }) {
  if (text === "") return null
  return (
    <p role="status" className="sr-only">
      {text}
    </p>
  )
}

function PickerPopups({ pickers }: { pickers: Pickers }) {
  return (
    <>
      {pickers.prompts.open ? <PickerPopup picker={pickers.prompts} /> : null}
      {pickers.things.open ? <ThingPicker picker={pickers.things} /> : null}
    </>
  )
}

function ComposerNotes({
  answers,
  hint,
}: {
  answers: string | null
  hint: ReactNode
}) {
  return (
    <>
      {answers === null ? null : (
        <p className="text-xs text-muted-foreground">
          Your reply answers {answers}&apos;s question.
        </p>
      )}
      {hint === undefined ? null : (
        <p className="text-xs text-muted-foreground">{hint}</p>
      )}
    </>
  )
}

function ComposerBox({
  model,
  size = "line",
  placeholder,
  label = "Message the agent",
  formLabel = label,
  sendLabel,
  chips,
  aboutChips = [],
  context,
  things = [],
  notice,
  hint,
  disabledReason = null,
  rows = 2,
  autoFocus = false,
  disabled = false,
  onlyYou,
  fill = false,
  runShown,
}: ComposerProps) {
  const full = size === "full"
  const comment = model.offers.writesTo === "people"
  const coarse = useCoarsePointer()
  const ids = {
    error: useId(),
    hint: useId(),
    counter: useId(),
    context: useId(),
  }
  const showsHint = !comment && !coarse
  const pickers = usePickers(model, things)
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
      pickers.things.handleKeyDown(event) ||
      pickers.prompts.handleKeyDown(event) ||
      deletesToken(model, event)
  )
  useSlashFocus(model, full)

  const { chips: pageChips, openTime } = useContextChips(model, aboutChips)
  const allChips = [...commandChips(model), ...pageChips]
  const summary = contextSummary(mergedContext(pageChips, model.tokens))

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
          data-size={comment ? "comment" : size}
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
          {allChips.length > 0 || chips !== undefined ? (
            <div className="flex flex-wrap items-center gap-1.5 px-3 pt-2.5">
              {chips}
              <ContextChips chips={allChips} />
            </div>
          ) : null}
          <ComposerField
            model={model}
            pickers={pickers}
            label={label}
            placeholder={placeholder}
            describedBy={descriptionOf(model, ids, {
              hint: showsHint,
              context: summary !== "",
            })}
            rows={rows}
            full={full}
            fill={fill}
            autoFocus={autoFocus}
            disabled={unavailable}
            onKeyDown={onKeyDown}
            onTimeClick={openTime}
          />
          <ComposerToolbar
            model={model}
            size={size}
            unavailable={unavailable}
            onlyYou={onlyYou}
            sendLabel={sendLabel}
            counterId={ids.counter}
          />
          <HiddenText
            id={ids.hint}
            text={showsHint ? keyboardHint(model.offers) : ""}
          />
        </form>
        <PickerPopups pickers={pickers} />
      </div>
      <HiddenText id={ids.context} text={summary} />
      <PickerAnnouncement text={pickers.things.announcement} />
      <PickerAnnouncement text={pickers.prompts.announcement} />
      <ComposerNotes
        answers={model.answering && !comment ? model.recipient : null}
        hint={disabledReason ?? hint}
      />
      <Feedback model={model} errorId={ids.error} runShown={runShown} />
    </div>
  )
}
