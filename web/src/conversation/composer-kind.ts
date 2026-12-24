export type SignalKind = "search" | "auto"

export const signalKinds: readonly SignalKind[] = ["search", "auto"]

export const signalKindLabels: Record<SignalKind, string> = {
  search: "Search",
  auto: "Ask",
}
