import type { ObservebaseInput, ObservebaseTurn } from "@/observebase/queries"
import { commandProblem, type SlashCommand } from "@/chat/slash-commands"

import type { Anchor } from "./anchor"
import { withContext, type ContextRef } from "./context-refs"
import { storeOf, type Delivery, type Place } from "./delivery"
import type { ChatTarget } from "./post-chat-message"
import type { AgentRef } from "./responder"

const subjectKinds = [
  "dashboard",
  "observation",
  "annotation",
  "proposal",
] as const

export type Subject = { kind: (typeof subjectKinds)[number]; id: string }

export type SpotTarget = { anchor?: Anchor; panelId?: string; blockId?: string }

export type PageCommand = SlashCommand

export type Draft = {
  body: string
  clientId: string
  command?: PageCommand | null
  search?: boolean
  queues?: boolean
  target?: SpotTarget | undefined
  replyToId?: string | undefined
  range?: { from: string; to: string } | undefined
  scope?: TurnScope | undefined
  context?: readonly ContextRef[] | undefined
  toChosen?: boolean
  outside?: boolean
  unrun?: boolean
  answers?: boolean
  pick?: AgentRef | null
}

export type TurnScope = Pick<
  ObservebaseTurn,
  "from" | "to" | "timeZone" | "asOf" | "datasourceUids" | "services" | "signal"
>

export type Opens = "chat" | "same"

export type Send =
  | {
      via: "thread.open"
      target: string
      body: string
      to?: Delivery["to"]
      clientId: string
      anchor?: Anchor
      panelId?: string
      blockId?: string
      context?: ContextRef[]
    }
  | {
      via: "thread.reply"
      threadId: string
      body: string
      to?: Delivery["to"]
      clientId: string
      blockId?: string
      replyToId?: string
      context?: ContextRef[]
    }
  | { via: "thread.apply"; threadId: string; answerId: string }
  | { via: "chat.turn"; input: ObservebaseInput; opens: Opens }
  | {
      via: "chat.queue"
      chatId: string
      threadId?: string
      prompt: string
      kind: "auto" | "ask" | "investigate" | "revise"
      context?: ContextRef[]
    }
  | {
      via: "chat.post"
      target: ChatTarget
      threadId?: string
      prompt: string
      kind: "auto" | "ask" | "investigate"
      clientId: string
      context?: ContextRef[]
    }

export type Planned = Send | { error: string }

export const noteToSelfText =
  "A message only you can see has to go to the agent."
export const noSubjectText =
  "Open a dashboard or an observation to write to the team."

export function threadTargetOf(subject: Subject): string {
  return `${subject.kind}:${subject.id}`
}

export function subjectOf(target: string): Subject | null {
  const at = target.indexOf(":")
  const kind = subjectKinds.find((known) => known === target.slice(0, at))
  const id = target.slice(at + 1)
  return kind === undefined || id === "" ? null : { kind, id }
}

function subjectFields(subject: Subject | null): Partial<ObservebaseTurn> {
  switch (subject?.kind) {
    case "dashboard":
      return { dashboardId: subject.id }
    case "observation":
      return { observationId: subject.id }
    default:
      return {}
  }
}

function spotFields(
  subject: Subject | null,
  target: SpotTarget | undefined
): Partial<ObservebaseTurn> {
  if (subject === null || target === undefined) return {}
  const fields: Partial<ObservebaseTurn> = {}
  if (subject.kind === "dashboard" && target.panelId !== undefined) {
    fields.panelId = target.panelId
  }
  if (target.anchor !== undefined) fields.anchor = target.anchor
  if (subject.kind === "observation" && target.blockId !== undefined) {
    fields.blockId = target.blockId
  }
  return fields
}

function chatOf(place: Place): string | null {
  if (place.kind === "chat") return place.chatId
  if (place.kind === "canvas" && place.tool === "ask") return place.chatId
  return null
}

function threadOf(place: Place): string | undefined {
  return place.kind === "chat" ? place.threadId : undefined
}

function freeKind(place: Place): "auto" | "ask" {
  return place.kind === "chat" ? "auto" : "ask"
}

function importsApart(
  chatId: string | null,
  subject: Subject | null,
  draft: Draft
): boolean {
  return chatId === null || subject !== null || draft.outside === true
}

function turnInput(place: Place, subject: Subject | null, draft: Draft): Send {
  const chatId = chatOf(place)
  const threadId = threadOf(place)
  const chat = {
    ...(chatId === null ? {} : { chatId }),
    ...(threadId === undefined ? {} : { threadId }),
  }
  const opens: Opens = chatId === null && subject === null ? "chat" : "same"
  const base = { prompt: draft.body, clientId: draft.clientId }
  const scope = chatId === null ? (draft.scope ?? {}) : {}
  const importsHere = !importsApart(chatId, subject, draft)
  switch (draft.command ?? null) {
    case "import":
      return {
        via: "chat.turn",
        input: { ...base, kind: "ask", ...(importsHere ? chat : {}) },
        opens: importsHere ? "same" : "chat",
      }
    case "investigate": {
      const input: ObservebaseInput = {
        ...base,
        ...chat,
        kind: "investigate",
        ...subjectFields(subject),
        ...(subject?.kind === "dashboard" && draft.target?.panelId
          ? { panelId: draft.target.panelId }
          : {}),
        ...scope,
        ...(draft.range ?? {}),
        ...withContext(draft.context),
      }
      return { via: "chat.turn", input, opens }
    }
    case null: {
      const input: ObservebaseInput = {
        ...base,
        ...chat,
        kind: draft.search === true ? "search" : freeKind(place),
        ...subjectFields(subject),
        ...spotFields(subject, draft.target),
        ...scope,
        ...(draft.range ?? {}),
        ...withContext(draft.context),
      }
      return { via: "chat.turn", input, opens }
    }
  }
}

function threadFields(threadId: string | undefined): { threadId?: string } {
  return threadId === undefined ? {} : { threadId }
}

function postedKind(send: Send): "auto" | "ask" | "investigate" | null {
  if (send.via !== "chat.turn") return null
  const { kind } = send.input
  return kind === "search" || kind === "revise" ? null : kind
}

function withPick(send: Send, pick: AgentRef | null): Send {
  if (pick === null || send.via !== "chat.turn") return send
  return { ...send, input: { ...send.input, agent: pick } }
}

function postTarget(
  place: Place,
  subject: Subject | null,
  draft: Draft
): ChatTarget | null {
  if (place.kind === "chat" && place.ownChatWith !== undefined) {
    return { subject: { kind: "agent", id: place.ownChatWith } }
  }
  const chatId = chatOf(place)
  if (chatId !== null) {
    return draft.outside === true ||
      draft.unrun === true ||
      draft.answers === true
      ? { chatId }
      : null
  }
  if (draft.unrun !== true) return null
  if (subject === null) return { subject: { kind: "home" } }
  return subject.kind === "annotation"
    ? null
    : { subject: { kind: subject.kind, id: subject.id } }
}

function chatTurn(place: Place, subject: Subject | null, draft: Draft): Send {
  const send = turnInput(place, subject, draft)
  const chatId = chatOf(place)
  const apart =
    draft.command === "import" && importsApart(chatId, subject, draft)
  const kind = postedKind(send)
  const target = postTarget(place, subject, draft)
  if (target !== null && !apart && kind !== null) {
    return {
      via: "chat.post",
      target,
      ...threadFields(threadOf(place)),
      prompt: draft.body,
      kind,
      clientId: draft.clientId,
      ...withContext(draft.context),
    }
  }
  if (
    draft.queues !== true ||
    chatId === null ||
    apart ||
    send.via !== "chat.turn" ||
    send.input.kind === "search"
  ) {
    return chatId === null && !apart ? withPick(send, draft.pick ?? null) : send
  }
  return {
    via: "chat.queue",
    chatId,
    ...threadFields(threadOf(place)),
    prompt: draft.body,
    kind: send.input.kind,
    ...withContext(draft.context),
  }
}

function namedRecipient(
  place: Place,
  delivery: Delivery,
  draft: Draft
): { to?: Delivery["to"] } {
  const serverDecides = place.kind === "thread" && draft.toChosen !== true
  return serverDecides ? {} : { to: delivery.to }
}

function threadSend(
  place: Place,
  subject: Subject | null,
  delivery: Delivery,
  draft: Draft
): Planned {
  const recipient = namedRecipient(place, delivery, draft)
  if (place.kind === "thread" && place.threadId !== null) {
    return {
      via: "thread.reply",
      threadId: place.threadId,
      body: draft.body,
      ...recipient,
      clientId: draft.clientId,
      ...(draft.target?.blockId === undefined
        ? {}
        : { blockId: draft.target.blockId }),
      ...(draft.replyToId === undefined ? {} : { replyToId: draft.replyToId }),
      ...withContext(draft.context),
    }
  }
  if (subject === null) return { error: noSubjectText }
  const target = draft.target ?? {}
  return {
    via: "thread.open",
    target: threadTargetOf(subject),
    body: draft.body,
    ...recipient,
    clientId: draft.clientId,
    ...(target.anchor === undefined ? {} : { anchor: target.anchor }),
    ...(subject.kind === "dashboard" && target.panelId !== undefined
      ? { panelId: target.panelId }
      : {}),
    ...(subject.kind === "observation" && target.blockId !== undefined
      ? { blockId: target.blockId }
      : {}),
    ...withContext(draft.context),
  }
}

export function planSend(
  place: Place,
  subject: Subject | null,
  delivery: Delivery,
  draft: Draft
): Planned {
  switch (storeOf(delivery)) {
    case null:
      return { error: noteToSelfText }
    case "thread":
      return threadSend(place, subject, delivery, draft)
    case "chat": {
      const problem = commandProblem(draft.command ?? null, draft.body)
      return problem === null
        ? chatTurn(place, subject, draft)
        : { error: problem }
    }
  }
}

export function planRevise(
  place: Place,
  subject: Subject | null,
  answerId: string,
  clientId: string
): Planned {
  if (subject?.kind !== "dashboard") {
    return { error: "Only a dashboard can be revised." }
  }
  if (place.kind === "thread" && place.threadId !== null) {
    return {
      via: "thread.apply",
      threadId: place.threadId,
      answerId,
    }
  }
  const chatId = chatOf(place)
  const threadId = threadOf(place)
  return {
    via: "chat.turn",
    input: {
      kind: "revise",
      appliesFindingId: answerId,
      dashboardId: subject.id,
      clientId,
      ...(chatId === null ? {} : { chatId }),
      ...(threadId === undefined ? {} : { threadId }),
    },
    opens: "same",
  }
}
