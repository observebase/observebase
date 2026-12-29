export type SignalKind = "search" | "auto"

export const signalKinds: readonly SignalKind[] = ["search", "auto"]

const questionLead =
  /^(why|how|what|which|who|when|where|is|are|was|were|do|does|did|has|have|can|could|should)\b/i

export function signalKindOf(text: string): SignalKind {
  const words = text.trim()
  return words.endsWith("?") || questionLead.test(words) ? "auto" : "search"
}

export const signalKindLabels: Record<SignalKind, string> = {
  search: "Search",
  auto: "Ask",
}
