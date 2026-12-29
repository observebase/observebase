import type { components } from "@/api/schema.gen"
import type { ContextChip } from "@/chat/context-chips"
import { mentionSegments } from "@/comments/mentions"
import { describeRange } from "@/lib/time"

import type { Subject } from "./send-plan"
import type { Thing, ThingToken } from "./tokens"

export type ContextRef = components["schemas"]["ContextRefInput"]

type Covered = Pick<Thing, "kind" | "id"> & Partial<Pick<Thing, "datasource">>

function refOf(thing: Covered, subject: Subject | null): ContextRef | null {
  switch (thing.kind) {
    case "panel":
      return subject?.kind === "dashboard"
        ? { kind: "panel", id: thing.id, parent_id: subject.id }
        : null
    case "service": {
      const parent = thing.datasource
      if (parent === undefined) return { kind: "service", id: thing.id }
      const prefix = `${parent}/`
      const name = thing.id.startsWith(prefix)
        ? thing.id.slice(prefix.length)
        : thing.id
      return { kind: "service", id: name, parent_id: parent }
    }
    default:
      return { kind: thing.kind, id: thing.id }
  }
}

function keyOf(ref: ContextRef): string {
  return [ref.kind, ref.id ?? "", ref.parent_id ?? ""].join("\u0000")
}

function mentionRefs(body: string): ContextRef[] {
  return mentionSegments(body).flatMap((segment): ContextRef[] => {
    if (segment.kind !== "mention") return []
    const { kind, id } = segment.ref
    return [{ kind: kind === "user" ? "user" : "agent", id }]
  })
}

export const maxContextRefs = 20

type Ranked = { ref: ContextRef; rank: number }

const tokenRank = 0
const windowRank = 1
const chipRank = 2

function capped(ranked: readonly Ranked[]): ContextRef[] {
  if (ranked.length <= maxContextRefs) return ranked.map(({ ref }) => ref)
  const kept = new Set(
    ranked
      .map((entry, index) => ({ rank: entry.rank, index }))
      .sort((a, b) => a.rank - b.rank || a.index - b.index)
      .slice(0, maxContextRefs)
      .map(({ index }) => index)
  )
  return ranked.flatMap((entry, index) => (kept.has(index) ? [entry.ref] : []))
}

export function contextRefs(input: {
  chips: readonly ContextChip[]
  tokens: readonly ThingToken[]
  subject: Subject | null
  window: { from: string; to: string } | null
  mentions?: string
}): ContextRef[] {
  const ranked: Ranked[] = []
  const seen = new Set<string>()
  function add(ref: ContextRef | null, rank: number) {
    if (ref === null || seen.has(keyOf(ref))) return
    seen.add(keyOf(ref))
    ranked.push({ ref, rank })
  }
  for (const chip of input.chips) {
    if (chip.covers !== undefined)
      add(refOf(chip.covers, input.subject), chipRank)
    if (chip.ref !== undefined) add(chip.ref, chipRank)
  }
  for (const token of input.tokens) {
    add(refOf(token.thing, input.subject), tokenRank)
  }
  for (const ref of mentionRefs(input.mentions ?? "")) add(ref, tokenRank)
  if (input.window !== null) {
    add({ kind: "time_range", ...input.window }, windowRank)
  }
  return capped(ranked)
}

export function leftOutText(count: number): string | null {
  if (count <= 0) return null
  return count === 1
    ? "1 reference left out: you can't read it or it no longer exists"
    : `${count} references left out: you can't read them or they no longer exist`
}

export function withContext(refs: readonly ContextRef[] | undefined): {
  context?: ContextRef[]
} {
  return refs === undefined || refs.length === 0 ? {} : { context: [...refs] }
}

export function refInputsOf(
  refs: readonly components["schemas"]["ContextRef"][]
): ContextRef[] {
  return refs.flatMap((ref) =>
    ref.kind === "alert"
      ? []
      : [
          {
            kind: ref.kind,
            ...(ref.id === null ? {} : { id: ref.id }),
            ...(ref.parent_id === null ? {} : { parent_id: ref.parent_id }),
            ...(ref.from === null ? {} : { from: ref.from }),
            ...(ref.to === null ? {} : { to: ref.to }),
            ...(ref.language === undefined ? {} : { language: ref.language }),
            ...(ref.query === undefined ? {} : { query: ref.query }),
          },
        ]
  )
}

const kindWords: Record<components["schemas"]["ContextRef"]["kind"], string> = {
  dashboard: "Dashboard",
  panel: "Panel",
  observation: "Observation",
  saved_search: "Saved search",
  datasource: "Datasource",
  service: "Service",
  time_range: "Time range",
  user: "User",
  agent: "Agent",
  query: "Query",
  run: "Run",
  alert: "Alert",
}

const queryTextLength = 60

export function queryText(query: string): string {
  const line = query.replace(/\s+/g, " ").trim()
  const letters = Array.from(line)
  return letters.length > queryTextLength
    ? `${letters.slice(0, queryTextLength).join("")}...`
    : line
}

export function contextLabel(ref: components["schemas"]["ContextRef"]): {
  label: string
  title: string
} {
  const label =
    ref.kind === "time_range"
      ? describeRange(ref.from ?? "", ref.to ?? "")
      : ref.kind === "query"
        ? queryText(ref.query ?? "")
        : ref.name === ""
          ? (ref.id ?? "")
          : ref.name
  return { label, title: `${kindWords[ref.kind]}: ${label}` }
}
