import type { ObservebaseRequest } from "@/observebase/queries"
import type { Step } from "@/observebase/request-model"

export function resultFinishedAt(
  request: Pick<
    ObservebaseRequest,
    "result_kind" | "finished_at" | "build_saved_at"
  >
): string | null {
  return request.result_kind === "partial_version"
    ? request.build_saved_at
    : request.finished_at
}

export function mayHaveFinding(
  request: { kind?: ObservebaseRequest["kind"] | undefined } & Pick<
    ObservebaseRequest,
    "result_kind"
  >
): boolean {
  return (
    request.kind === "investigate" ||
    request.result_kind === "observation" ||
    request.result_kind === "answer"
  )
}

export function noFindingText(
  request: { kind?: ObservebaseRequest["kind"] | undefined } & Pick<
    ObservebaseRequest,
    "result_kind"
  >
): string {
  if (request.result_kind === "answer") {
    return "The answer is about a dashboard you cannot open."
  }
  if (request.result_kind === "observation") {
    return "The answer is saved in an observation in a folder you cannot see."
  }
  return request.kind === "investigate"
    ? "The run finished without an answer."
    : "The request finished without a dashboard."
}

export function showsWorkingRow(
  request: Pick<ObservebaseRequest, "status">,
  stalled: boolean
): boolean {
  return request.status !== "queued" && !stalled
}

export function turnDurationMs(
  startedAt: string | null,
  finishedAt: string | null,
  now: number
): number | null {
  if (startedAt === null) return null
  const start = Date.parse(startedAt)
  const end = finishedAt === null ? now : Date.parse(finishedAt)
  if (Number.isNaN(start) || Number.isNaN(end)) return null
  return Math.max(0, end - start)
}

export function formatRunDuration(ms: number): string {
  const seconds = Math.floor(ms / 1000)
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`
}

export function tookText(
  startedAt: string | null,
  finishedAt: string | null
): string | undefined {
  if (finishedAt === null) return undefined
  const ms = turnDurationMs(startedAt, finishedAt, 0)
  return ms === null ? undefined : formatRunDuration(ms)
}

export function offersFollowUps({
  turnCount,
  latest,
  viewerId,
  aboutDashboard,
}: {
  turnCount: number
  latest: { status: string; requested_by: { id: string } } | undefined
  viewerId: string
  aboutDashboard: boolean
}): boolean {
  return (
    aboutDashboard &&
    turnCount === 1 &&
    latest?.status === "succeeded" &&
    latest.requested_by.id === viewerId
  )
}

export function stepEnd(steps: readonly Step[], startedAt: string | null) {
  const last = steps.at(-1)
  if (last === undefined) return startedAt
  const at = Date.parse(last.at)
  return Number.isNaN(at)
    ? startedAt
    : new Date(at + last.duration_ms).toISOString()
}
