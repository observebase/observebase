import * as z from "zod/mini"

import { parseJson } from "@/lib/parse"

import { perLineLokiLabels } from "./context-query"
import { appendExists, appendIn, appendKql, appendRange } from "./kql"
import { filterTarget, withFilter } from "./query-filters"
import { editableQuery, splitForm, type QueryLanguage } from "./query-form"
import { isSearchFamily, maxEncodedPillsLength } from "./search"

export type PillKind = "is" | "oneOf" | "range" | "exists"
export type RangeOperator = ">" | ">=" | "<" | "<="

export type Pill = {
  id: string
  kind: PillKind
  field: string
  value?: string
  values?: string[]
  op?: RangeOperator
  negate: boolean
  pinned: boolean
  paused: boolean
  line?: true
}

export type NewPill = Omit<Pill, "id">

const maxPills = 50

const maxFieldLength = 256
const negateFlag = 1
const pinnedFlag = 2
const pausedFlag = 4
const lineFlag = 8
const allFlags = negateFlag | pinnedFlag | pausedFlag | lineFlag

type Entry = [
  PillKind,
  string,
  string | string[] | null,
  number,
  RangeOperator?,
]

function toBase64Url(text: string): string {
  const binary = String.fromCharCode(...new TextEncoder().encode(text))
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "")
}

function fromBase64Url(text: string): string {
  const base64 = text.replace(/-/g, "+").replace(/_/g, "/")
  const binary = atob(base64.padEnd(Math.ceil(base64.length / 4) * 4, "="))
  const bytes = Uint8Array.from(binary, (character) => character.charCodeAt(0))
  return new TextDecoder("utf-8", { fatal: true }).decode(bytes)
}

function flagsOf(pill: NewPill): number {
  return (
    (pill.negate ? negateFlag : 0) |
    (pill.pinned ? pinnedFlag : 0) |
    (pill.paused ? pausedFlag : 0) |
    (pill.line === true ? lineFlag : 0)
  )
}

function entryOf(pill: NewPill): Entry {
  const flags = flagsOf(pill)
  switch (pill.kind) {
    case "is":
      return ["is", pill.field, pill.value ?? "", flags]
    case "oneOf":
      return ["oneOf", pill.field, pill.values ?? [], flags]
    case "range":
      return ["range", pill.field, pill.value ?? "", flags, pill.op ?? ">="]
    case "exists":
      return ["exists", pill.field, null, flags]
  }
}

export function encodePills(pills: Pill[]): string | undefined {
  if (pills.length === 0) return undefined
  return toBase64Url(JSON.stringify(pills.slice(0, maxPills).map(entryOf)))
}

const fieldName = z.string().check(z.minLength(1), z.maxLength(maxFieldLength))

const flagBits = z.int().check(z.gte(0), z.lte(allFlags))

const entrySchema = z.union([
  z.tuple([z.literal("is"), fieldName, z.string(), flagBits], z.unknown()),
  z.tuple(
    [
      z.literal("oneOf"),
      fieldName,
      z.array(z.string()).check(z.minLength(1)),
      flagBits,
    ],
    z.unknown()
  ),
  z.tuple(
    [
      z.literal("range"),
      fieldName,
      z.string(),
      flagBits,
      z.enum([">", ">=", "<", "<="]),
    ],
    z.unknown()
  ),
  z.tuple([z.literal("exists"), fieldName, z.unknown(), flagBits], z.unknown()),
])

function pillOfEntry(entry: unknown, index: number): Pill | null {
  const parsed = z.safeParse(entrySchema, entry)
  if (!parsed.success) return null
  const [kind, field, , flags] = parsed.data
  const base = {
    id: String(index),
    field,
    negate: (flags & negateFlag) !== 0,
    pinned: (flags & pinnedFlag) !== 0,
    paused: (flags & pausedFlag) !== 0,
    ...((flags & lineFlag) !== 0 ? { line: true as const } : {}),
  }
  switch (kind) {
    case "is":
      return { ...base, kind, value: parsed.data[2] }
    case "oneOf":
      return { ...base, kind, values: parsed.data[2] }
    case "range":
      return {
        ...base,
        kind,
        negate: false,
        value: parsed.data[2],
        op: parsed.data[4],
      }
    case "exists":
      return { ...base, kind }
  }
}

export function decodePills(text: string | undefined): Pill[] {
  if (text === undefined || text === "") return []
  let decoded: string
  try {
    decoded = fromBase64Url(text)
  } catch {
    return []
  }
  const pills: Pill[] = []
  for (const entry of parseJson(z.array(z.unknown()), decoded, [])) {
    const pill = pillOfEntry(entry, pills.length)
    if (pill !== null) pills.push(pill)
    if (pills.length === maxPills) break
  }
  return pills
}

export function pillLabel(pill: Pill): string {
  const prefix = pill.negate ? "NOT " : ""
  switch (pill.kind) {
    case "is":
      return `${prefix}${pill.field}: ${pill.value ?? ""}`
    case "oneOf":
      return `${prefix}${pill.field}: ${(pill.values ?? []).join(", ")}`
    case "range":
      return `${pill.field} ${pill.op ?? ">="} ${pill.value ?? ""}`
    case "exists":
      return `${prefix}${pill.field}: exists`
  }
}

function sameClause(a: NewPill, b: NewPill): boolean {
  return (
    a.kind === b.kind &&
    a.field === b.field &&
    a.negate === b.negate &&
    a.line === b.line &&
    a.op === b.op &&
    a.value === b.value &&
    (a.values ?? []).join("\0") === (b.values ?? []).join("\0")
  )
}

function renumbered(pills: Pill[]): Pill[] {
  return pills.map((pill, index) => ({ ...pill, id: String(index) }))
}

export function addPill(pills: Pill[], next: NewPill): Pill[] {
  const twin = pills.findIndex((pill) => sameClause(pill, next))
  if (twin >= 0) {
    if (!pills[twin]?.paused) return pills
    return pills.map((pill, index) =>
      index === twin ? { ...pill, paused: false } : pill
    )
  }
  if (pills.length >= maxPills) return pills
  return renumbered([...pills, { ...next, id: "" }])
}

export type PillChange = { pills: Pill[] } | { blocked: string }

export function pillsBlocked(pills: Pill[]): string | null {
  if (pills.length > maxPills) return `Too many filters (${maxPills} at most)`
  const encoded = encodePills(pills)
  if (encoded !== undefined && encoded.length > maxEncodedPillsLength) {
    return "These filters are too long to keep in the link: shorten a value or remove a filter"
  }
  return null
}

export function mergePills(pills: Pill[], next: NewPill[]): PillChange {
  let merged = pills
  for (const pill of next) {
    const twin = merged.some((item) => sameClause(item, pill))
    if (!twin && merged.length >= maxPills) {
      return { blocked: `Too many filters (${maxPills} at most)` }
    }
    merged = addPill(merged, pill)
  }
  const blocked = pillsBlocked(merged)
  return blocked === null ? { pills: merged } : { blocked }
}

export function replacePill(
  pills: Pill[],
  id: string,
  next: NewPill[]
): PillChange {
  const index = pills.findIndex((pill) => pill.id === id)
  if (index < 0) return { pills }
  const rest = [...pills.slice(0, index), ...pills.slice(index + 1)]
  const change = mergePills(rest, next)
  return "pills" in change ? { pills: renumbered(change.pills) } : change
}

export function removePill(pills: Pill[], id: string): Pill[] {
  return renumbered(pills.filter((pill) => pill.id !== id))
}

export function pillSupported(type: string, pill: Pill): boolean {
  if (isSearchFamily(type)) return true
  return (type === "loki" || type === "clickhouse") && pill.kind === "is"
}

function applySearchPill(query: string, pill: Pill): string {
  switch (pill.kind) {
    case "is":
      return appendKql(query, pill.field, pill.value ?? "", pill.negate)
    case "oneOf":
      return appendIn(query, pill.field, pill.values ?? [], pill.negate)
    case "exists":
      return appendExists(query, pill.field, pill.negate)
    case "range":
      return appendRange(query, pill.field, pill.op ?? ">=", pill.value ?? "")
  }
}

function applyNativePill(
  query: string,
  type: "loki" | "clickhouse",
  pill: Pill
): string | null {
  if (pill.kind !== "is") return null
  const stream =
    type === "loki" && pill.line !== true && !perLineLokiLabels.has(pill.field)
  const target = filterTarget(type, pill.field, stream)
  return withFilter(
    query,
    type,
    target,
    pill.field,
    pill.value ?? "",
    pill.negate
  )
}

type Applied = { query: string; refused: string[] }

function applyActive(
  query: string,
  type: "loki" | "clickhouse",
  pills: Pill[]
): Applied {
  const refused: string[] = []
  const applied = pills.reduce((text, pill) => {
    const next = applyNativePill(text, type, pill)
    if (next === null) refused.push(pill.id)
    return next ?? text
  }, query)
  return { query: applied, refused }
}

export function applyPills(
  query: string,
  type: string,
  pills: Pill[],
  language: QueryLanguage = "kql"
): string | null {
  const active = pills.filter((pill) => !pill.paused)
  if (active.length === 0) return query
  if (isSearchFamily(type)) {
    const editable = editableQuery(query, language)
    const { form, body, offset } = splitForm(editable)
    if (form !== "kql") return null
    const applied = active.reduce(
      (text, pill) => applySearchPill(text, pill),
      body
    )
    return editable.slice(0, offset) + applied
  }
  if (type !== "loki" && type !== "clickhouse") return null
  return applyActive(query, type, active).query
}

export function refusedPillIds(
  query: string,
  type: string,
  pills: Pill[]
): ReadonlySet<string> {
  if (type !== "loki" && type !== "clickhouse") return new Set()
  const active = pills.filter(
    (pill) => !pill.paused && pillSupported(type, pill)
  )
  return new Set(applyActive(query, type, active).refused)
}

export type LineFilterAction = "in" | "out" | "exists"

export type LineFilter = { pills: Pill[] } | { blocked: string }

const maxLineFilterValueLength = 200

export function lineFilter(
  context: { type: string; query: string; stream: boolean },
  pills: Pill[],
  action: LineFilterAction,
  field: string,
  value: string
): LineFilter {
  const { type, query, stream } = context
  const next: NewPill = {
    kind: action === "exists" ? "exists" : "is",
    field,
    negate: action === "out",
    pinned: false,
    paused: false,
    ...(type === "loki" && !stream ? { line: true as const } : {}),
    ...(action === "exists" ? {} : { value }),
  }
  const probe: Pill = { ...next, id: "" }
  if (!pillSupported(type, probe)) return { blocked: "Cannot edit this query" }
  if (isSearchFamily(type) && splitForm(query).form !== "kql") {
    return { blocked: "Switch to KQL to filter from a line" }
  }
  if (action !== "exists" && value.length > maxLineFilterValueLength) {
    return { blocked: "Too long to filter" }
  }
  if (pills.some((pill) => sameClause(pill, next) && !pill.paused)) {
    return { blocked: "Already a filter" }
  }
  const change = mergePills(pills, [next])
  return "pills" in change ? { pills: change.pills } : change
}

export function unpinnedCleared(pills: Pill[]): Pill[] {
  return renumbered(pills.filter((pill) => pill.pinned))
}

export function pillOptions(type: string): {
  kinds: PillKind[]
  negate: boolean
} {
  if (isSearchFamily(type)) {
    return { kinds: ["is", "oneOf", "range", "exists"], negate: true }
  }
  return { kinds: ["is"], negate: true }
}
