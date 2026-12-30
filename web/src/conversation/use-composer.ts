import { useEffect, useRef, useState } from "react"
import { onlineManager, useQueryClient } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { toast } from "sonner"

import { ApiError } from "@/api/errors"
import { observebaseKeys, threadKeys } from "@/api/keys"
import {
  freshCursor,
  recordHistory,
  stepHistory,
  useHistory,
  type HistoryCursor,
  type HistoryList,
} from "@/chat/prompt-history"
import type { ContextChip } from "@/chat/context-chips"
import { emptyPromptText } from "@/chat/prompt-length"
import {
  chatCommands,
  commandLabels,
  takeCommand,
  withCommand,
} from "@/chat/slash-commands"
import {
  agentMentionsIn,
  mentionedAgents,
  type MentionAgent,
  type MentionUser,
} from "@/comments/mentions"
import { askedAgent, type SentMessage } from "@/comments/thread-queries"
import {
  useInlineMention,
  type InlineMention,
} from "@/comments/use-inline-mention"
import {
  useMentionPicks,
  type MentionPicks,
} from "@/comments/use-mention-picks"
import { useMentionableAgents } from "@/comments/use-mentionable-agents"
import { useServerOffers } from "@/api/me"
import { roleAtLeast } from "@/lib/roles"
import { agentZone } from "@/lib/preferences"
import { withoutKeys } from "@/lib/without-keys"
import { cleanText } from "@/lib/user-text"
import { agentInfoQuery } from "@/observebase/queries"
import { maxPromptLength } from "@/prompts/rules"

import { chatQuery } from "@/chat/chats-queries"
import {
  joinQueued,
  queuedTurnProblem,
  refreshQueuedChat,
  type QueuedTurn,
} from "@/chat/queued-turn"
import type { TextField, TextFieldRef } from "@/message-field/text-field"

import { signalKindOf, type SignalKind } from "./composer-kind"
import { composerOffers, type ComposerOffers } from "./composer-rules"
import {
  agentLoadOf,
  defaultDelivery,
  deliveryGate,
  askedAgentName,
  flips,
  placeAsks,
  type AgentGate,
  type AgentLoad,
  type Delivery,
  type GateInput,
  type Place,
} from "./delivery"
import { shownAsk, type CommentAsk } from "./comment-ask"
import { contextRefs, leftOutText } from "./context-refs"
import {
  answersOutside,
  deliveryOutcome,
  landingLabel,
  placeholderFor,
  takesModel,
  type DeliveryOutcome,
} from "./responder"
import { useResponder, type ResponderState } from "./use-responder"
import {
  planSend,
  threadTargetOf,
  type PageCommand,
  type Send,
  type SpotTarget,
  type Subject,
  type TurnScope,
} from "./send-plan"
import { delivering, sentOtherBody, type SendState } from "./send-state"
import { useReadability } from "./thing-sources"
import { timeWindow, type TimePhrase } from "./time-phrases"
import {
  insertThing as withThing,
  mentionSpans,
  remapTokens,
  timeToken,
  unreadableText,
  unreadableTokens,
  withoutSpan,
  type Span,
  type TokenState,
  type Thing,
  type ThingToken,
} from "./tokens"
import { useDraftText, useTokens } from "./use-draft-text"
import { newClientId, sendShown, usePlacedSend } from "./use-placed-send"
import {
  chatFailureText,
  threadFailureText,
  useDeliver,
  type Failure,
  type SentResult,
} from "./use-deliver"

export type ComposerInput = {
  subject: Subject | null
  place: Place
  target?: SpotTarget | undefined
  gate: GateInput
  onSent: (sent: SentResult) => void | Promise<void>
  handOver?: (text: string) => Promise<boolean>
  busy?: boolean
  problem?: string | null
  draft?: { value: string; onChange: (text: string) => void }
  initialText?: string | undefined
  users?: readonly MentionUser[] | undefined
  replyToId?: string | undefined
  range?: { from: string; to: string }
  scope?: TurnScope | undefined
  offersSearch?: boolean
  contextChips?: readonly ContextChip[]
  timeZone?: string
  runningRequestId?: string | undefined
  initialCommand?: PageCommand | undefined
  queues?: boolean
  queued?: QueuedTurn | null | undefined
  ask?: CommentAsk | undefined
}

function droppedBy(result: SentResult): number {
  switch (result.via) {
    case "thread":
      return result.sent.contextDropped
    case "chat":
      return result.request.context_dropped ?? 0
    case "posted":
      return result.posted.context_dropped ?? 0
    case "queued":
      return result.dropped
  }
}

function outcomeOf(
  result: SentResult,
  agentName: string
): DeliveryOutcome | null {
  switch (result.via) {
    case "posted":
      return deliveryOutcome(
        result.posted.delivery,
        result.posted.agent?.name ?? agentName,
        result.posted.run?.id ?? null
      )
    case "chat":
      return deliveryOutcome(
        result.delivery,
        result.agent?.name ?? agentName,
        result.request.id
      )
    default:
      return null
  }
}

export type ComposerModel = {
  offers: ComposerOffers
  queues: boolean
  contextChips: readonly ContextChip[]
  text: string
  wire: string
  setText: (value: string, caret?: number) => void
  replaceText: (value: string) => void
  delivery: Delivery
  recipient: string
  responder: ResponderState
  ask: CommentAsk | null
  landing: string | null
  messagePlaceholder: string | null
  takesModel: boolean
  outcome: DeliveryOutcome | null
  dismissOutcome: () => void
  answering: boolean
  gate: AgentGate
  commands: readonly PageCommand[]
  command: PageCommand | null
  clearCommand: () => void
  signalKind: SignalKind | null
  setSignalKind: (kind: SignalKind) => void
  tokens: readonly ThingToken[]
  mentions: readonly Span[]
  time: TimePhrase | null
  unreadable: readonly ThingToken[]
  insertThing: (from: number, to: number, thing: Thing) => void
  removeSpan: (span: Span) => void
  dismissTime: (phrase: Span) => void
  chooseTime: (phrase: Span, choice: string) => void
  mention: InlineMention
  picks: MentionPicks
  agents: readonly MentionAgent[]
  users: readonly MentionUser[]
  mentionTarget: string | null
  failure: Failure | null
  started: { sent: SentMessage; agentName: string } | null
  announcement: { text: string; count: number }
  leftOut: string | null
  pending: boolean
  holding: boolean
  cancelHold: () => void
  sendBlock: string | null
  runningRequestId: string | undefined
  field: TextFieldRef
  submit: () => Promise<void>
  recall: (direction: "older" | "newer") => boolean
  browsingHistory: boolean
  stopBrowsing: () => void
}

const everyoneHere = "everyone here"
export const oneAgentText = "Mention one agent per message"
const agentWaitMs = 15_000
export const agentFailedText =
  "Could not reach the agent, so nothing was sent. Your text is still here. Send again to retry."
const queueFullText = `Together with the queued message this is over ${maxPromptLength} characters.`
const nothingSentText = "Nothing was sent."
const openFailedText = "Sent, but it could not be opened."
export const supersededText =
  "Your first message was sent. Send again to post this edit."

function withoutWindow(target: SpotTarget | undefined): SpotTarget | undefined {
  if (target?.anchor?.window === undefined) return target
  return { ...target, anchor: withoutKeys(target.anchor, ["window"]) }
}

export function recipientName(
  place: Place,
  body: string,
  agents: readonly MentionAgent[]
): string {
  const named = mentionedAgents(body)[0]
  if (named !== undefined) return named.name
  if (place.kind === "thread" && place.agent !== null) {
    if (place.agent.kind === "builtin") return "Observer"
    const id = place.agent.id?.toLowerCase()
    const found = agents.find(
      (agent) =>
        agent.kind === place.agent?.kind && agent.id.toLowerCase() === id
    )
    return found?.name ?? "the thread's agent"
  }
  return "Observer"
}

function historyOf(delivery: Delivery): HistoryList {
  return delivery.to === "agent" ? "prompts" : "comments"
}

export function askedBody(typed: string, ask: CommentAsk | undefined): string {
  if (ask?.on !== true || ask.token === null || typed === "") return typed
  return agentMentionsIn(typed) > 0 ? typed : `${typed} ${ask.token}`
}

export function chosenDelivery(
  place: Place,
  body: string,
  chosen: Partial<Pick<Delivery, "to">>
): Delivery {
  const fallback = defaultDelivery(place, body)
  const can = flips(place)
  return {
    to: can.to ? (chosen.to ?? fallback.to) : fallback.to,
    visibleTo: fallback.visibleTo,
  }
}

export function placeKey(place: Place): string {
  switch (place.kind) {
    case "chat":
      return place.threadId === undefined
        ? `chat:${place.chatId ?? ""}`
        : `chat:${place.chatId ?? ""}:${place.threadId}`
    case "thread":
      return `thread:${place.threadId ?? ""}`
    case "canvas":
      return `canvas:${place.tool}`
    case "studio":
      return "studio"
  }
}

export function sendBlockOf(
  body: string,
  delivery: Delivery,
  gate: AgentGate,
  unreadable: string | null = null
): string | null {
  if (agentMentionsIn(body) > 1) return oneAgentText
  if (unreadable !== null) return unreadable
  if (delivery.to === "agent" && gate.kind === "blocked") return gate.reason
  return null
}

function subjectKey(key: string, subject: Subject | null): string {
  return `${key}:${subject?.kind ?? ""}:${subject?.id ?? ""}`
}

function holdsUntilReady(place: Place): boolean {
  return (
    place.kind === "chat" ||
    place.kind === "studio" ||
    (place.kind === "canvas" && place.tool === "ask")
  )
}

function commandsIn(
  place: Place,
  subject: Subject | null,
  editor: boolean
): readonly PageCommand[] {
  if (place.kind !== "chat") return []
  return chatCommands(editor || (place.chatId === null && subject === null))
}

function plannedDelivery(
  place: Place,
  wire: string,
  askOff: boolean
): { delivery: Delivery; answering: boolean } {
  const namesNoAgent = agentMentionsIn(wire) === 0
  const delivery = chosenDelivery(
    place,
    wire,
    askOff && namesNoAgent ? { to: "everyone" } : {}
  )
  return {
    delivery,
    answering: placeAsks(place) && delivery.to === "agent" && namesNoAgent,
  }
}

function responderShown(
  responder: ResponderState,
  place: Place,
  offers: ComposerOffers
) {
  const { active, current, locked } = responder
  return {
    responder,
    messagePlaceholder: active ? placeholderFor(current, place, locked) : null,
    takesModel: offers.modelChoice && (!active || takesModel(current)),
  }
}

function textProblem(
  { handOver, subject }: ComposerInput,
  wire: string
): string | null {
  if (handOver !== undefined) return null
  if (wire === "") {
    return emptyPromptText(
      subject?.kind === "dashboard" ? { dashboardId: subject.id } : {}
    )
  }
  return Array.from(wire).length > maxPromptLength
    ? `Use at most ${maxPromptLength} characters.`
    : null
}

function queuedWindow({ queues, range }: ComposerInput) {
  return queues === true ? (range ?? null) : null
}

function typedTime(
  offers: ComposerOffers,
  text: string,
  state: TokenState,
  mentions: readonly Span[]
) {
  return offers.thingsAndTimes
    ? timeToken(text, [...state.tokens, ...mentions], state.dismissed)
    : null
}

function notNow(
  input: ComposerInput,
  send: SendState,
  responder: ResponderState
): boolean {
  return (
    input.busy === true ||
    input.ask?.waiting === true ||
    delivering(send) ||
    responder.resolving ||
    responder.failed
  )
}

export function useComposer(input: ComposerInput): ComposerModel {
  const { principal } = useRouteContext({ from: "/_authed" })
  const { subject, place } = input
  const key = placeKey(place)
  const [text, writeText] = useDraftText(input, key)
  const [command, setCommand] = useState<PageCommand | null>(
    input.initialCommand ?? null
  )
  const [picked, setPicked] = useState<SignalKind | null>(null)
  const [cursor, setCursor] = useState<HistoryCursor>(freshCursor)
  const [browsed, setBrowsed] = useState<HistoryList>("prompts")
  const [announcement, setAnnouncement] = useState({ text: "", count: 0 })
  const [leftOut, setLeftOut] = useState<string | null>(null)
  const [outcome, setOutcome] = useState<DeliveryOutcome | null>(null)
  const { store, send, dispatch, sendNow } = usePlacedSend(key)
  const [seenKey, setSeenKey] = useState(key)
  if (seenKey !== key) {
    setSeenKey(key)
    setPicked(null)
    setCommand(null)
    setOutcome(null)
  }
  const field = useRef<TextField | null>(null)
  const mention = useInlineMention()
  const picks = useMentionPicks()
  const histories: Record<HistoryList, readonly string[]> = {
    prompts: useHistory("prompts"),
    comments: useHistory("comments"),
  }
  const offers = composerOffers(place)
  const agents = useMentionableAgents(offers.mentions)
  const mentionTarget = subject === null ? null : threadTargetOf(subject)
  const { deliver } = useDeliver(subject, input.timeZone)
  const responder = useResponder(place, subject, subjectKey(key, subject))
  const builtinOff = !useServerOffers().builtin_agent
  const outside = answersOutside(responder.current)
  const answersWithoutBuiltin = responder.active && (outside || builtinOff)

  const commands = commandsIn(
    place,
    subject,
    roleAtLeast(principal.role, "editor")
  )
  const signalKind = input.offersSearch ? (picked ?? signalKindOf(text)) : null
  const [tokenState, setStored] = useTokens(text)
  const mentions = offers.mentions ? mentionSpans(text, picks.displays) : []
  const time = typedTime(offers, text, tokenState, mentions)
  const unreadable = unreadableTokens(
    tokenState.tokens,
    useReadability(tokenState.tokens)
  )
  const typed = picks.wire(cleanText(text))
  const wire = askedBody(typed, input.ask)
  const { delivery, answering } = plannedDelivery(
    place,
    wire,
    input.ask?.on === false
  )
  const gate = deliveryGate(input.gate, delivery)
  const sendBlock = sendBlockOf(
    wire,
    delivery,
    gate,
    unreadableText(unreadable)
  )
  const pending = delivering(send) || input.busy === true
  const queryClient = useQueryClient()
  const holdsForAgent = holdsUntilReady(place)
  const submitNow = useRef<() => Promise<void>>(() => Promise.resolve())

  function cancelHold() {
    dispatch({ type: "hold_cancelled", place: key })
  }

  function liveAgent(): { load: AgentLoad; available: boolean | undefined } {
    const state = queryClient.getQueryState<{ available: boolean }>(
      agentInfoQuery().queryKey
    )
    if (state === undefined) return { load: "loading", available: undefined }
    return { load: agentLoadOf(state), available: state.data?.available }
  }

  function holdForAgent() {
    if (!onlineManager.isOnline()) {
      fail({ text: agentFailedText, invalid: false })
      return
    }
    dispatch({ type: "hold_started", place: key })
    const begun = sendNow()
    if (begun.status !== "holding") return
    const mine = begun.hold
    const stillHeld = () => {
      const now = sendNow()
      return now.status === "holding" && now.hold === mine
    }
    let timer: ReturnType<typeof setTimeout> | undefined
    const timedOut = new Promise<never>((_, reject) => {
      timer = setTimeout(() => reject(new Error("agent wait")), agentWaitMs)
    })
    void Promise.race([
      queryClient.query({ ...agentInfoQuery(), staleTime: "static" }),
      timedOut,
    ])
      .then(
        () => {
          if (!stillHeld()) return
          dispatch({ type: "hold_ended", place: key, hold: mine })
          void submitNow.current()
        },
        () => {
          if (!stillHeld()) return
          fail({ text: agentFailedText, invalid: false })
        }
      )
      .finally(() => clearTimeout(timer))
  }

  function shownRecipient(body: string): string {
    if (responder.active && responder.current !== null) {
      return responder.current.name
    }
    return recipientName(place, body, agents)
  }

  function announce(next: string) {
    setAnnouncement((current) => ({ text: next, count: current.count + 1 }))
  }

  function setText(value: string, caret?: number) {
    const taken = takeCommand(value, commands)
    if (taken !== null) {
      setCommand(taken.command)
      announce(`${commandLabels[taken.command]} on`)
      writeText(taken.rest)
    } else {
      if (caret !== undefined) mention.typed(text, value, caret)
      setStored(remapTokens(tokenState, value, caret))
      writeText(value)
    }
    if (cleanText(value) === "") cancelHold()
    setCursor(freshCursor)
    dispatch({ type: "edited", place: key })
  }

  function replaceText(value: string) {
    writeText(value)
    if (cleanText(value) === "") cancelHold()
    dispatch({ type: "edited", place: key })
  }

  function placeCaret(at: number) {
    requestAnimationFrame(() => {
      const element = field.current
      if (element === null) return
      element.focus()
      element.setSelectionRange(at, at)
    })
  }

  function rewrite(next: string, caret: number) {
    writeText(next)
    if (cleanText(next) === "") cancelHold()
    setCursor(freshCursor)
    dispatch({ type: "edited", place: key })
    placeCaret(caret)
  }

  function insertThing(from: number, to: number, thing: Thing) {
    const inserted = withThing(tokenState, from, to, thing)
    setStored(inserted.state)
    rewrite(inserted.state.text, inserted.caret)
    announce(`${thing.name} added`)
  }

  function removeSpan(span: Span) {
    const removed = withoutSpan(text, span)
    setStored(remapTokens(tokenState, removed.text, removed.caret))
    rewrite(removed.text, removed.caret)
  }

  function dismissTime(phrase: Span) {
    setStored({
      ...tokenState,
      dismissed: [
        ...tokenState.dismissed,
        { start: phrase.start, end: phrase.end },
      ],
    })
    placeCaret(phrase.end)
  }

  function chooseTime(phrase: Span, choice: string) {
    const said =
      phrase.start === 0 ? choice.replace(/^./, (c) => c.toUpperCase()) : choice
    const next = `${text.slice(0, phrase.start)}${said}${text.slice(phrase.end)}`
    const caret = phrase.start + said.length
    setStored(remapTokens(tokenState, next, caret))
    rewrite(next, caret)
  }

  function clearCommand() {
    setCommand(null)
    announce("")
  }

  function recall(direction: "older" | "newer"): boolean {
    const list =
      cursor.index !== -1
        ? browsed
        : input.ask?.on === true
          ? "prompts"
          : historyOf(delivery)
    const step = stepHistory(
      histories[list],
      cursor,
      direction,
      withCommand(command, text)
    )
    if (step === null) return false
    setBrowsed(list)
    setCursor(step.cursor)
    const restored = picks.adopt(step.text)
    const taken = takeCommand(restored, commands)
    setCommand(taken?.command ?? null)
    writeText(taken?.rest ?? restored)
    dispatch({ type: "edited", place: key })
    requestAnimationFrame(() => {
      const element = field.current
      if (element === null) return
      const at = direction === "older" ? 0 : element.value.length
      element.setSelectionRange(at, at)
    })
    return true
  }

  function returnFocus() {
    const active = document.activeElement
    const elsewhere =
      active !== null &&
      active !== document.body &&
      !field.current?.form?.contains(active)
    if (!elsewhere) field.current?.focus()
  }

  function fail(failure: Failure | null) {
    dispatch({ type: "failed", place: key, failure })
    returnFocus()
  }

  function sent() {
    recordHistory(historyOf(delivery), withCommand(command, typed))
    writeText("")
    setCommand(null)
    setPicked(null)
    setCursor(freshCursor)
    responder.reset()
    returnFocus()
  }

  function supersede(via: Send["via"]) {
    void queryClient.invalidateQueries({
      queryKey:
        via === "chat.turn" || via === "chat.queue" || via === "chat.post"
          ? observebaseKeys.mineAll()
          : threadKeys.list(mentionTarget ?? ""),
    })
    dispatch({
      type: "superseded",
      place: key,
      failure: { text: supersededText, invalid: false },
      clientId: newClientId(),
    })
    returnFocus()
  }

  function sendFailure(plan: Send, error: unknown): Failure | null {
    switch (plan.via) {
      case "chat.turn":
      case "chat.post":
        return chatFailureText(error)
      case "chat.queue": {
        const problem = queuedTurnProblem(error)
        if (problem === null) return chatFailureText(error)
        void refreshQueuedChat(queryClient, plan.chatId)
        return { text: problem, invalid: false }
      }
      default:
        return threadFailureText(error)
    }
  }

  async function waitingIn(
    plan: Extract<Send, { via: "chat.queue" }>
  ): Promise<QueuedTurn | null> {
    const shown = input.queued ?? null
    if (plan.threadId !== undefined) return shown
    try {
      const fresh = await queryClient.query({
        ...chatQuery(plan.chatId),
        staleTime: 0,
      })
      return fresh.chat.queued_turn
    } catch {
      return shown
    }
  }

  function planTurn(turn: {
    body: string
    clientId: string
    command: PageCommand | null
  }) {
    const window =
      time === null
        ? null
        : timeWindow(time.span, Date.now(), agentZone(input.timeZone))
    const plan = planSend(place, subject, delivery, {
      body: turn.body,
      clientId: turn.clientId,
      command: turn.command,
      search: signalKind === "search",
      queues: input.queues === true,
      target: time === null ? input.target : withoutWindow(input.target),
      replyToId: input.replyToId,
      range: window === null ? input.range : window,
      scope: input.scope,
      context:
        delivery.to === "agent"
          ? contextRefs({
              chips: input.contextChips ?? [],
              tokens: tokenState.tokens,
              subject,
              window: window ?? queuedWindow(input),
              mentions: turn.body,
            })
          : [],
      toChosen: input.ask !== undefined,
      outside,
      answers: answering && place.kind === "chat",
      unrun:
        responder.active && builtinOff && !outside && responder.pick === null,
      pick: responder.pick,
    })
    return plan
  }

  async function giveOver(handOver: (text: string) => Promise<boolean>) {
    dispatch({ type: "send_started", place: key, body: wire })
    const taken = await handOver(wire).catch(() => false)
    if (!taken) {
      fail(null)
      return
    }
    sent()
    dispatch({
      type: "delivered",
      place: key,
      clientId: newClientId(),
      started: null,
    })
    dispatch({ type: "opened", place: key })
  }

  async function submit() {
    if (notNow(input, sendNow(), responder)) return
    if (wire === "" && !offers.emptySendExplains) return
    const wrong = textProblem(input, wire)
    if (wrong !== null) {
      fail({ text: wrong, invalid: true })
      return
    }
    const agentNow =
      holdsForAgent && !answersWithoutBuiltin ? liveAgent() : null
    const liveGate = deliveryGate(
      agentNow === null
        ? input.gate
        : {
            ...input.gate,
            agentAvailable: input.gate.agentAvailable ?? agentNow.available,
            agentLoad: agentNow.load,
          },
      delivery
    )
    if (liveGate.kind === "hold" || liveGate.kind === "unreachable") {
      if (sendNow().status !== "holding") holdForAgent()
      return
    }
    if (liveGate.kind === "no-model" && agentNow !== null) {
      fail({ text: nothingSentText, invalid: false })
      return
    }
    const liveBlock = sendBlockOf(
      wire,
      delivery,
      liveGate,
      unreadableText(unreadable)
    )
    if (liveBlock !== null) {
      fail({ text: liveBlock, invalid: false })
      return
    }
    if (input.handOver !== undefined) {
      await giveOver(input.handOver)
      return
    }
    const planned = planTurn({
      body: wire,
      clientId: store.getState().clientId,
      command,
    })
    if ("error" in planned) {
      fail({ text: planned.error, invalid: true })
      return
    }
    dispatch({ type: "send_started", place: key, body: wire })
    const plan =
      planned.via === "chat.queue"
        ? joinQueued(await waitingIn(planned), planned)
        : planned
    if (
      plan.via === "chat.queue" &&
      Array.from(plan.prompt).length > maxPromptLength
    ) {
      fail({ text: queueFullText, invalid: true })
      return
    }
    setLeftOut(null)
    setOutcome(null)
    const agentName = shownRecipient(wire)
    let result: SentResult
    try {
      result = await deliver(
        plan,
        responder.active ? takesModel(responder.current) : true
      )
    } catch (error) {
      if (
        error instanceof ApiError &&
        error.status === 422 &&
        error.code === "client_id_reused"
      ) {
        supersede(plan.via)
        return
      }
      fail(sendFailure(plan, error))
      return
    }
    if (
      result.via === "thread" &&
      plan.via !== "thread.apply" &&
      result.sent.replayed &&
      sentOtherBody(store.getState(), wire)
    ) {
      supersede(plan.via)
      return
    }
    sent()
    setLeftOut(leftOutText(droppedBy(result)))
    setOutcome(outcomeOf(result, agentName))
    dispatch({
      type: "delivered",
      place: key,
      clientId: newClientId(),
      started:
        result.via === "thread" && askedAgent(result.sent)
          ? { sent: result.sent, agentName }
          : null,
    })
    if (result.via === "thread") {
      announce(
        result.sent.to === "agent" ? "Sent to the agent" : "Comment added"
      )
    } else {
      announce(
        result.via === "queued" ? "Follow-up queued" : "Sent to the agent"
      )
    }
    try {
      await input.onSent(result)
    } catch {
      toast.error(openFailedText)
    } finally {
      dispatch({ type: "opened", place: key })
    }
  }

  useEffect(() => {
    submitNow.current = submit
  })

  return {
    offers,
    queues: input.queues === true && !answering,
    contextChips: input.contextChips ?? [],
    text,
    wire,
    setText,
    replaceText,
    delivery,
    recipient:
      delivery.to === "agent"
        ? (askedAgentName(place) ?? shownRecipient(wire))
        : everyoneHere,
    ...responderShown(responder, place, offers),
    ask: shownAsk(typed, input.ask),
    landing: landingLabel(place),
    outcome,
    dismissOutcome: () => setOutcome(null),
    answering,
    gate,
    commands,
    command,
    clearCommand,
    signalKind,
    setSignalKind: setPicked,
    tokens: tokenState.tokens,
    mentions,
    time,
    unreadable,
    insertThing,
    removeSpan,
    dismissTime,
    chooseTime,
    mention,
    picks,
    agents,
    users: input.users ?? [],
    mentionTarget,
    ...sendShown(send, input.problem),
    announcement,
    leftOut,
    pending,
    cancelHold,
    sendBlock,
    runningRequestId: input.runningRequestId,
    field,
    submit,
    recall,
    browsingHistory: cursor.index !== -1,
    stopBrowsing: () => setCursor(freshCursor),
  }
}
