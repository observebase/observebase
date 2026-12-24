import type { LiveStatus } from "./live/use-dashboard-events"

type Input = {
  version: number
  latest: number
  status: LiveStatus
  failing: number
}

export type ChipMark = "live" | "waiting" | "failing" | "none"

export type StatusChipView = {
  mark: ChipMark
  text: string
  short: string
  older: boolean
  tooltip: string | null
  label: string
}

const waitingWords: Record<Exclude<LiveStatus, "live">, string> = {
  connecting: "Connecting",
  reconnecting: "Reconnecting",
}

export function liveUpdatesText(status: LiveStatus): string {
  return status === "live"
    ? "Live updates on"
    : `${waitingWords[status]} to live updates`
}

export function failingQueriesText(count: number): string {
  return `${count} ${count === 1 ? "query" : "queries"} failing`
}

export function statusChip({
  version,
  latest,
  status,
  failing,
}: Input): StatusChipView {
  const older = version < latest
  const waiting = status === "live" ? null : waitingWords[status]
  const mark: ChipMark =
    failing > 0
      ? "failing"
      : waiting !== null
        ? "waiting"
        : older
          ? "none"
          : "live"
  const [text, short] = older
    ? [`Version ${version} of ${latest}`, `v${version} of ${latest}`]
    : waiting === null
      ? [`Version ${version}`, `v${version}`]
      : [waiting, waiting]
  const notes = [
    failing > 0 ? failingQueriesText(failing) : null,
    waiting === null ? null : liveUpdatesText(status),
  ].filter((note) => note !== null)
  const tooltip = notes.length === 0 ? null : notes.join(". ")
  const versionWords = older
    ? `Version ${version} of ${latest}`
    : `Version ${version}`
  const state = tooltip ?? (older ? null : "Live")
  return {
    mark,
    text,
    short,
    older,
    tooltip,
    label: [versionWords, state, "Choose a version"]
      .filter((part) => part !== null)
      .join(". "),
  }
}
