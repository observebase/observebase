import { cleanText, lineRule, textError, textRule } from "@/lib/user-text"

import type {
  KnowledgeChoice,
  KnowledgeContent,
  KnowledgeField,
  KnowledgeProposal,
  KnowledgeProposalSummary,
} from "./queries"

export type KnowledgeKind = KnowledgeContent["kind"]
export type KnowledgeFilter = {
  kind?: KnowledgeKind | undefined
  service?: string | undefined
  q?: string | undefined
}

export const knowledgeKinds: readonly KnowledgeKind[] = ["runbook", "lesson"]
export const knowledgeFields: readonly KnowledgeField[] = [
  "kind",
  "title",
  "services",
  "body",
]

export const kindText: Record<KnowledgeKind, string> = {
  runbook: "Runbook",
  lesson: "Lesson",
}

export const kindsText: Record<KnowledgeKind, string> = {
  runbook: "runbooks",
  lesson: "lessons",
}

export const fieldText: Record<KnowledgeField, string> = {
  kind: "Kind",
  title: "Title",
  services: "Services",
  body: "Text",
}

const maxTitle = 120
const maxBody = 8000
const maxServices = 10
const maxSummary = 200
const maxService = 200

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

export function parseServices(text: string): string[] {
  const seen = new Set<string>()
  return text
    .split(",")
    .map((name) => name.trim())
    .filter((name) => {
      const key = name.toLowerCase()
      if (name === "" || seen.has(key)) return false
      seen.add(key)
      return true
    })
}

export type KnowledgeDraft = {
  kind: KnowledgeKind
  title: string
  services: string
  body: string
  summary: string
}

export function draftOf(content: KnowledgeContent): KnowledgeDraft {
  return {
    kind: content.kind,
    title: content.title,
    services: (content.services ?? []).join(", "),
    body: content.body,
    summary: "",
  }
}

export function contentOf(draft: KnowledgeDraft): KnowledgeContent {
  return {
    kind: draft.kind,
    title: cleanText(draft.title),
    services: parseServices(draft.services),
    body: cleanText(draft.body),
  }
}

export type DraftErrors = Record<
  "title" | "services" | "body" | "summary",
  string | null
>

function servicesError(services: readonly string[]): string | null {
  if (services.length > maxServices) {
    return `Name at most ${maxServices} services.`
  }
  for (const service of services) {
    const problem = textError("service", service, lineRule(maxService))
    if (problem !== null) return problem
  }
  return null
}

export function draftErrors(draft: KnowledgeDraft): DraftErrors {
  return {
    title: textError("title", draft.title, lineRule(maxTitle)),
    services: servicesError(parseServices(draft.services)),
    body: textError("text", draft.body, textRule(maxBody)),
    summary:
      draft.summary.trim() === ""
        ? null
        : textError("reason", draft.summary, lineRule(maxSummary)),
  }
}

export function changedFields(
  from: KnowledgeContent,
  to: KnowledgeContent
): KnowledgeField[] {
  return knowledgeFields.filter(
    (field) => fieldValue(from, field) !== fieldValue(to, field)
  )
}

export function changesOf(
  from: KnowledgeContent,
  to: KnowledgeContent
): Partial<KnowledgeContent> {
  return Object.fromEntries(
    changedFields(from, to).map((field) => [field, to[field]])
  )
}

export function fieldValue(
  content: KnowledgeContent,
  field: KnowledgeField
): string {
  switch (field) {
    case "kind":
      return kindText[content.kind]
    case "services":
      return (content.services ?? []).join(", ")
    case "title":
    case "body":
      return content[field]
  }
}

export function suggestionText(
  proposal: Pick<KnowledgeProposalSummary, "entry_kind" | "base_version">
): string {
  return proposal.base_version === null
    ? `New ${proposal.entry_kind}`
    : `Change to a ${proposal.entry_kind}`
}

export function proposalStateText(
  proposal: Pick<
    KnowledgeProposal,
    "state" | "closed_by" | "base_version" | "entry_kind"
  >
): string {
  const by = proposal.closed_by === null ? "" : ` by ${proposal.closed_by.name}`
  switch (proposal.state) {
    case "merged":
      return `Merged${by}`
    case "discarded":
      return `Discarded${by}`
    case "open":
      return `${suggestionText(proposal)}, waiting for review. Agents read it once it is merged.`
  }
}

export type Picks = Partial<Record<KnowledgeField, KnowledgeChoice["take"]>>

export function choicesFor(
  conflicts: readonly KnowledgeField[],
  picks: Picks
): KnowledgeChoice[] | null {
  const choices: KnowledgeChoice[] = []
  for (const field of conflicts) {
    const take = picks[field]
    if (take === undefined) return null
    choices.push({ field, take })
  }
  return choices
}
