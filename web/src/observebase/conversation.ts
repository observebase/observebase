type RunTurn = {
  id: string
  status: string
  waits_until?: string | null | undefined
  thread_id?: string | null | undefined
  requested_by: { id: string }
}

export function holdsChat(
  turn: Pick<RunTurn, "status" | "waits_until" | "thread_id">
): boolean {
  return (
    (turn.status === "queued" || turn.status === "running") &&
    turn.waits_until == null &&
    turn.thread_id == null
  )
}

export function runningOwnTurnId(
  turns: readonly (RunTurn | undefined)[],
  viewerId: string
): string | undefined {
  return turns.findLast(
    (turn) =>
      turn !== undefined && holdsChat(turn) && turn.requested_by.id === viewerId
  )?.id
}

type LatestTurn = {
  id: string
  created_at: string
  status: "queued" | "running" | "succeeded" | "failed"
  failure_code: string | null
  result_version: number | null
}

export function latestTurn(
  root: LatestTurn,
  others: readonly LatestTurn[] | undefined
): LatestTurn {
  return [root, ...(others ?? [])].reduce((latest, turn) =>
    turn.created_at > latest.created_at ||
    (turn.created_at === latest.created_at && turn.id > latest.id)
      ? turn
      : latest
  )
}

export function costText(cost: number | null | undefined): string | undefined {
  if (cost === null || cost === undefined) return undefined
  if (cost === 0) return "$0.00"
  if (cost < 0.01) return "under $0.01"
  return `about $${cost.toFixed(2)}`
}

export function shortRequestId(id: string): string {
  return id.slice(0, 8)
}

export function joinNames(names: readonly string[]): string {
  if (names.length <= 1) return names[0] ?? ""
  return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`
}
