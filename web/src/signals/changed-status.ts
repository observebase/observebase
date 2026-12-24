import type { components } from "@/api/schema.gen"

type Unavailable = components["schemas"]["SignalUnavailable"]

export function unavailableLines(
  unavailable: readonly Unavailable[],
  nameOf: (uid: string) => string
): string[] {
  return unavailable.map(
    (entry) => `${nameOf(entry.datasource)}: ${entry.message}`
  )
}
