import {
  clientMark,
  markOf,
  userTint,
  customAgentMark,
  type AuthorMarkModel,
} from "@/lib/author"
import { signalOf, signalWord } from "@/signals/signal"

import type { Chat } from "./chats-queries"

type Participant = Chat["participants"][number]
type Threads = Chat["threads"]

export const noSubjectLabel = "No dashboard or observation"
const unseenDashboardLabel = "A dashboard you cannot see"
const unseenObservationLabel = "An observation you cannot see"
const untitledObservationLabel = "An observation"
const chosenDashboardLabel = "Chosen dashboard"

export function dashboardLabel(
  chat: Pick<Chat, "dashboard_id" | "dashboard_title">
): string | null {
  if (chat.dashboard_id === null) return null
  return chat.dashboard_title ?? unseenDashboardLabel
}

export type Subject = {
  dashboard_id: string | null
  dashboard_title: string | null
  observation_id: string | null
  observation_title?: string | null
}

export function subjectLabel(subject: Subject): string | null {
  if (subject.dashboard_id !== null) {
    return subject.dashboard_title ?? unseenDashboardLabel
  }
  if (subject.observation_id === null) return null
  switch (subject.observation_title) {
    case undefined:
      return untitledObservationLabel
    case null:
      return unseenObservationLabel
    default:
      return subject.observation_title
  }
}

export const aboutKindLabels: Record<Chat["subject"]["kind"], string> = {
  home: "Home",
  dashboard: "Dashboard",
  observation: "Observation",
  proposal: "Proposal",
  agent: "Custom agent",
}

export function aboutLabel(
  chat: Pick<
    Chat,
    "subject" | "subject_title" | "dashboard_id" | "dashboard_title" | "scope"
  >
): string {
  if (chat.subject.kind === "dashboard") {
    return dashboardLabel(chat) ?? unseenDashboardLabel
  }
  const signal = chat.subject.kind === "home" ? signalOf(chat.scope) : null
  if (signal !== null) return signalWord(signal)
  return chat.subject_title ?? aboutKindLabels[chat.subject.kind]
}

export function newestChat(chats: readonly Chat[]): Chat | undefined {
  return chats.reduce<Chat | undefined>(
    (newest, chat) =>
      newest === undefined ||
      Date.parse(chat.last_turn_at) > Date.parse(newest.last_turn_at)
        ? chat
        : newest,
    undefined
  )
}

export function chatToAutoOpen(
  chatId: string | undefined,
  newestId: string | undefined,
  drafting: boolean
): string | undefined {
  return chatId === undefined && !drafting ? newestId : undefined
}

export function threadsText({ total, running, open, resolved }: Threads) {
  if (running > 0) {
    return running === total
      ? `${total} running`
      : `${total} · ${running} running`
  }
  if (total > 0 && resolved === total) return `${total} resolved`
  if (open > 0) {
    return open === total ? `${total} open` : `${total} · ${open} open`
  }
  return String(total)
}

export function participantMark(participant: Participant): AuthorMarkModel {
  const { agent_kind: agentKind, client, name } = participant
  const id = participant.id ?? name
  if (participant.kind === "agent") {
    if (agentKind === null) return customAgentMark(name)
    if (agentKind === "mcp") return clientMark(name, userTint(id))
    return markOf({
      kind: "user",
      id,
      name,
      origin: null,
      client,
      run_id: null,
      agent: { kind: agentKind, name, client },
    })
  }
  return markOf({
    kind: participant.kind,
    id,
    name,
    origin: null,
    client,
    run_id: null,
    agent: null,
  })
}

export function readersLabel(
  chat: Pick<Chat, "visibility" | "read_only" | "owner">
): string {
  if (chat.visibility === "shared") return "Everyone with access"
  return chat.read_only ? `Only ${chat.owner.name}` : "Only you"
}

export type DashboardChoice = { id: string; label: string }

export function dashboardChoices(
  chats: readonly Chat[],
  chosen: string | undefined
): DashboardChoice[] {
  const labels = new Map<string, string>()
  for (const chat of chats) {
    const label = dashboardLabel(chat)
    if (chat.dashboard_id !== null && label !== null) {
      labels.set(chat.dashboard_id, label)
    }
  }
  if (chosen !== undefined && !labels.has(chosen)) {
    labels.set(chosen, chosenDashboardLabel)
  }
  return [...labels]
    .map(([id, label]) => ({ id, label }))
    .toSorted((a, b) => a.label.localeCompare(b.label))
}
