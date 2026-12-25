import type { KnowledgeContent } from "./queries"

export type KnowledgeKind = KnowledgeContent["kind"]
export type KnowledgeFilter = {
  kind?: KnowledgeKind | undefined
  service?: string | undefined
  q?: string | undefined
}

export const knowledgeKinds: readonly KnowledgeKind[] = ["runbook", "lesson"]
export const kindText: Record<KnowledgeKind, string> = {
  runbook: "Runbook",
  lesson: "Lesson",
}

export const kindsText: Record<KnowledgeKind, string> = {
  runbook: "runbooks",
  lesson: "lessons",
}

function filterText(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined
  const text = value.trim()
  return text === "" ? undefined : text
}

export function parseKnowledgeFilter(
  search: Record<string, unknown>
): KnowledgeFilter {
  return {
    kind: knowledgeKinds.find((kind) => kind === search.kind),
    service: filterText(search.service),
    q: filterText(search.q),
  }
}
