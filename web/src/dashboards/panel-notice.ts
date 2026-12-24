import { staleNoticeOf, type FailingQuery } from "./panel-stale"

function unappliedNotice(
  keys: readonly string[] | undefined
): string | undefined {
  if (keys === undefined || keys.length === 0) return undefined
  const noun = keys.length === 1 ? "Filter" : "Filters"
  return `${noun} not applied: ${keys.join(", ")}`
}

export function panelNotice(
  query: FailingQuery,
  unapplied: readonly string[] | undefined,
  panelZone: string | undefined,
  dashboardZone: string | undefined
): string | undefined {
  const notices = [
    staleNoticeOf(query, panelZone, dashboardZone),
    unappliedNotice(unapplied),
  ].filter((notice) => notice !== undefined)
  return notices.length === 0 ? undefined : notices.join("; ")
}
