import { useInfiniteQuery } from "@tanstack/react-query"

import { AuthorMark } from "@/components/author-mark"
import { customAgentMark } from "@/lib/author"
import {
  useModelCatalogue,
  type ObservebaseRequest,
} from "@/observebase/queries"
import {
  customAgentRunThreadsQuery,
  type CustomAgent,
  type RunThread,
} from "@/studio/queries"

import { clockTime } from "../message-model"
import { wakeSummary } from "../wake-text"
import { runLineText } from "./thread-model"

const endedRunStates = new Set(["succeeded", "failed", "canceled"])

export function tellText(
  names: string[],
  wake: Pick<RunThread, "root_kind" | "run" | "finding"> | undefined
): string | null {
  if (names.length === 0 || wake === undefined) return null
  const list = names.join(", ")
  if (wake.root_kind === "system") return "No one, started by Run now"
  if (wake.finding !== null) {
    return wake.finding.no_incident
      ? "No one, nothing to report"
      : `Told ${list}`
  }
  return wake.run !== null && endedRunStates.has(wake.run.state)
    ? "No one, nothing to report"
    : `Tells ${list} if it finds something`
}

function Row({ label, value }: { label: string; value: string | null }) {
  if (value === null || value === "") return null
  return (
    <div className="grid grid-cols-[84px_minmax(0,1fr)] gap-3 py-1 text-13">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="m-0">{value}</dd>
    </div>
  )
}

export function WakeCard({
  agent,
  threadId,
  request,
}: {
  agent: CustomAgent
  threadId: string
  request: ObservebaseRequest | undefined
}) {
  const threads = useInfiniteQuery(customAgentRunThreadsQuery(agent.id, "all"))
  const models = useModelCatalogue().data?.models ?? []
  const wake = threads.data?.pages
    .flatMap((page) => page.threads)
    .find((thread) => thread.thread_id === threadId)
  const told = [...agent.tell.users, ...agent.tell.teams].map(
    (user) => user.name
  )
  return (
    <article className="flex gap-2.5 py-2.5">
      <AuthorMark mark={customAgentMark(agent.name)} />
      <div className="min-w-0 flex-1">
        <div className="mb-1.5 flex items-center gap-2 text-13">
          <span className="font-semibold">{agent.name}</span>
          <span className="text-muted-foreground">woke</span>
          {wake === undefined ? null : (
            <time
              dateTime={wake.at}
              className="ml-auto text-xs text-muted-foreground"
            >
              {clockTime(wake.at)}
            </time>
          )}
        </div>
        <dl className="m-0 rounded-card bg-muted px-3.5 py-2.5">
          <Row
            label="Trigger"
            value={
              wake?.root_kind === "wake"
                ? wakeSummary(wake.trigger_kind, wake.text)
                : null
            }
          />
          <Row label="Acts as" value={agent.owner.name} />
          <Row
            label="Run"
            value={request === undefined ? null : runLineText(request, models)}
          />
          <Row label="Tell" value={tellText(told, wake)} />
        </dl>
      </div>
    </article>
  )
}
