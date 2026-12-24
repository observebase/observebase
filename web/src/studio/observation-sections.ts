import type { ChatMessage } from "@/chat/chat-messages"
import { clockTime } from "@/chat/message-model"
import { agentRunLink, runLink } from "@/lib/links"
import { answerOutcome } from "@/observebase/run-words"

import type { RunThread } from "./queries"

type Run = NonNullable<RunThread["run"]>

export type ObservationSection = {
  threadId: string
  runId: string | null
  running: boolean
  when: string
  outcome: string
  title: string
  body: string | null
  recurrence: string | null
}

const weekMs = 7 * 24 * 60 * 60 * 1000
const workingStates: readonly string[] = [
  "queued",
  "running",
  "canceling",
  "input_required",
]

const dayParts = new Intl.DateTimeFormat("en-GB", {
  weekday: "short",
  day: "numeric",
  month: "short",
})
const weekday = new Intl.DateTimeFormat("en-GB", { weekday: "short" })

function sameDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  )
}

function dayText(at: Date): string {
  const parts = Object.fromEntries(
    dayParts.formatToParts(at).map((part) => [part.type, part.value])
  )
  return `${parts.weekday} ${parts.day} ${parts.month}`
}

export function whenText(iso: string, now: Date): string {
  const at = new Date(iso)
  const clock = clockTime(iso)
  return sameDay(at, now) ? `Today, ${clock}` : `${dayText(at)}, ${clock}`
}

function ordinal(count: number): string {
  const rest = count % 100
  if (rest >= 11 && rest <= 13) return `${count}th`
  switch (count % 10) {
    case 1:
      return `${count}st`
    case 2:
      return `${count}nd`
    case 3:
      return `${count}rd`
    default:
      return `${count}th`
  }
}

function shortWhen(iso: string): string {
  return `${weekday.format(new Date(iso))} ${clockTime(iso)}`
}

export function recurrenceNote(
  thread: Pick<RunThread, "trigger_id" | "at">,
  all: readonly Pick<RunThread, "trigger_id" | "at">[]
): string | null {
  if (thread.trigger_id === null) return null
  const at = Date.parse(thread.at)
  const earlier = all
    .filter(
      (other) =>
        other.trigger_id === thread.trigger_id &&
        Date.parse(other.at) < at &&
        at - Date.parse(other.at) <= weekMs
    )
    .toSorted((a, b) => Date.parse(a.at) - Date.parse(b.at))
  if (earlier.length === 0) return null
  const like = earlier
    .slice(-2)
    .map((other) => shortWhen(other.at))
    .join(" and ")
  return `${ordinal(earlier.length + 1)} time this week, like ${like}`
}

export function runOutcome(
  run: Run | null,
  finding: RunThread["finding"]
): string {
  if (finding !== null) return answerOutcome(finding.no_incident)
  if (run === null) return "No run"
  if (workingStates.includes(run.state)) return "running"
  switch (run.state) {
    case "failed":
      return "Failed"
    case "canceled":
      return "Stopped"
    default:
      return "Done"
  }
}

function newestRunState(
  listed: Run | null,
  digest: Pick<Run, "id" | "state"> | undefined
): Run | null {
  if (listed === null || digest?.id !== listed.id) return listed
  return { ...listed, state: digest.state }
}

export function observationSections(
  threads: readonly RunThread[],
  messages: readonly ChatMessage[],
  now: Date
): ObservationSection[] {
  const runs = threads.filter((thread) => thread.thread_id !== null)
  return runs
    .toSorted((a, b) => Date.parse(b.at) - Date.parse(a.at))
    .flatMap((thread) => {
      if (thread.thread_id === null) return []
      const message = messages.find((each) => each.id === thread.thread_id)
      const run = newestRunState(thread.run, message?.thread?.digest?.run)
      const answer = message?.thread?.digest?.answer
      const title =
        thread.finding?.title ??
        (answer?.title || message?.thread?.digest?.root || thread.text)
      const body =
        answer?.leading_cause ||
        (thread.root_kind === "system" ? thread.text : null)
      return [
        {
          threadId: thread.thread_id,
          runId: run?.id ?? null,
          running: run !== null && workingStates.includes(run.state),
          when: whenText(thread.at, now),
          outcome: runOutcome(run, thread.finding),
          title,
          body: body === title || body === "" ? null : body,
          recurrence: recurrenceNote(thread, runs),
        },
      ]
    })
}

export function sectionRunLink(
  agentId: string,
  section: Pick<ObservationSection, "threadId" | "runId">,
  agentGone: boolean
) {
  return agentGone && section.runId !== null
    ? runLink(section.runId)
    : agentRunLink(agentId, section.threadId)
}
