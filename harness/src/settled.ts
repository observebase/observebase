import type { RunMeta } from "./protocol"

const settledPriority = [
  "finding",
  "results",
  "suggested",
  "proposed",
  "drafted",
  "saved",
  "restarted",
  "ended",
] as const

export function settledOf(metas: RunMeta[]): RunMeta["settled"] {
  for (const kind of settledPriority) {
    if (metas.some((meta) => meta.settled === kind)) {
      return kind
    }
  }
  return null
}
