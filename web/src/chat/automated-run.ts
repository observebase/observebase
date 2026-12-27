import { useInfiniteQuery } from "@tanstack/react-query"

import { customAgentRunThreadsQuery, type RunThread } from "@/studio/queries"

import type { ChatMessage } from "./chat-messages"
import { wakeTrigger, wakeValue } from "./wake-text"

export type Automated = NonNullable<ChatMessage["automated"]>

const stateWords: Record<string, string> = {
  queued: "Queued",
  running: "Running",
  canceling: "Stopping",
  input_required: "Waiting for an answer",
  succeeded: "Finished",
  failed: "Failed",
  canceled: "Stopped",
}

export function runStateWord({ state }: Automated): string | undefined {
  return state === null ? undefined : stateWords[state]
}

export function runIdOf(message: ChatMessage): string | null {
  return message.run?.id ?? message.thread?.digest?.run?.id ?? null
}

export function triggerText(message: ChatMessage): string {
  const { wake } = message
  if (wake === null) return `Run now by ${message.actor.label}`
  const name = wakeTrigger(wake.trigger_kind, wake.trigger_text)
  const about =
    wake.trigger_kind === "event"
      ? wakeValue(wake.trigger_kind, wake.value)
      : ""
  return about === "" ? name : `${name} ${about}`
}

function foundNothingNew(thread: RunThread): boolean {
  return (
    thread.run?.state === "succeeded" &&
    (thread.finding === null || thread.finding.no_incident) &&
    thread.question === null &&
    thread.replies === 0
  )
}

export function useQuietRuns(
  agentId: string | null,
  messages: readonly ChatMessage[]
): ReadonlySet<string> {
  const showsResults = messages.some(
    ({ automated }) => automated?.result_hidden === false
  )
  const threads = useInfiniteQuery({
    ...customAgentRunThreadsQuery(agentId ?? "", "all"),
    enabled: agentId !== null && showsResults,
  }).data?.pages.flatMap((page) => page.threads)
  return new Set(
    (threads ?? []).flatMap((thread) =>
      thread.thread_id !== null && foundNothingNew(thread)
        ? [thread.thread_id]
        : []
    )
  )
}

export type FoldedRow<Row> = Row | { kind: "quiet"; rows: Row[] }

export function foldQuiet<Row>(
  rows: readonly Row[],
  isQuiet: (row: Row) => boolean
): FoldedRow<Row>[] {
  const out: FoldedRow<Row>[] = []
  let group: Row[] = []
  const close = () => {
    if (group.length > 1) out.push({ kind: "quiet", rows: group })
    else out.push(...group)
    group = []
  }
  for (const row of rows) {
    if (isQuiet(row)) {
      group.push(row)
      continue
    }
    close()
    out.push(row)
  }
  close()
  return out
}

export function quietText(messages: readonly ChatMessage[]): string {
  const kind = messages.every(
    ({ automated }) => automated?.trigger === "schedule"
  )
    ? "scheduled runs"
    : "runs"
  return `${messages.length} ${kind} found nothing new`
}
