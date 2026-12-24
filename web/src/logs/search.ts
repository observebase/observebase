import {
  defaultPageSize,
  validPage,
  validPageSize,
  type PageSize,
} from "@/lib/paging"
import { firstString } from "@/lib/search"
import { isTimeValue } from "@/lib/time"

import type { DatasourceStatus } from "@/datasources/queries"
import { parseStoredMode, type InputMode } from "@/ask/input-mode"
import { validChatOrigin, type ChatOrigin } from "@/signals/chat-origin"

import { levelsParam, parseLevels } from "./levels"
import { defaultLanguage, formLabels } from "./query-form"

export type LogsSearch = ChatOrigin & {
  q?: string | undefined
  ask?: string | undefined
  from?: string | undefined
  to?: string | undefined
  f?: string | undefined
  cols?: string | undefined
  line?: string | undefined
  view?: "patterns" | undefined
  levels?: string | undefined
  tail?: "1" | undefined
  observation?: string | undefined
  saved?: string | undefined
  page?: number | undefined
  page_size?: PageSize | undefined
  order?: "oldest" | undefined
  editor?: InputMode | undefined
}

const pageResetKeys = ["q", "f", "from", "to", "page_size", "order"] as const

export function searchAfter(
  state: LogsSearch,
  next: Partial<LogsSearch>
): LogsSearch {
  const reset = pageResetKeys.some((key) => key in next)
  return { ...state, ...(reset ? { page: undefined } : {}), ...next }
}

export function openingEditor(search: LogsSearch): {
  hasQuery: boolean
  hasAsk: boolean
} {
  const { editor } = search
  if (editor === undefined) {
    return {
      hasQuery: search.q !== undefined,
      hasAsk: search.ask !== undefined,
    }
  }
  return { hasQuery: editor !== "ask", hasAsk: editor === "ask" }
}

export function editorPatch(
  search: LogsSearch,
  shown: InputMode
): Partial<LogsSearch> | null {
  const implied =
    search.editor ??
    (search.q !== undefined ? "code" : search.ask !== undefined ? "ask" : null)
  return shown === implied ? null : { editor: shown }
}

export function runPatch({
  text,
  current,
  asked,
  alongside,
}: {
  text: string
  current: LogsSearch
  asked: string | undefined
  alongside: Partial<LogsSearch> | undefined
}): Partial<LogsSearch> {
  const changed =
    text !== current.q || (asked !== undefined && asked !== current.ask)
  if (!changed) return { ...alongside }
  return {
    ...alongside,
    q: text,
    ...(asked !== undefined && { ask: asked }),
  }
}

const datasourcePattern = /^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$/
const maxQueryLength = 8000
const maxAskLength = 2000
const controlCharacter = /\p{Cc}/u
export const maxEncodedPillsLength = 4000
const pillsPattern = new RegExp(`^[A-Za-z0-9_-]{1,${maxEncodedPillsLength}}$`)
const linePattern = /^\d{1,20}:[A-Za-z0-9_-]{1,64}$/
const uuidPattern =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
const maxColumns = 20
const maxColumnLength = 256

export const logsDatasourceTypes = [
  "loki",
  "clickhouse",
  "elasticsearch",
  "opensearch",
] as const

export function isSearchFamily(type: string): boolean {
  return type === "elasticsearch" || type === "opensearch"
}

export function sortsRangeOldestFirst(type: string): boolean {
  return type === "clickhouse" || type === "loki"
}

export type LogSource = Pick<DatasourceStatus, "type" | "query_language">

export function queryModeLabel(source: LogSource): string {
  const { type } = source
  if (isSearchFamily(type)) return formLabels[defaultLanguage(source)]
  if (type === "loki") return "LogQL"
  if (type === "clickhouse") return "SQL"
  return "Query"
}

export function validDatasource(value: unknown): string | undefined {
  const uid = firstString(value)
  return uid !== undefined && datasourcePattern.test(uid) ? uid : undefined
}

export function validQuery(value: unknown): string | undefined {
  const query = firstString(value)
  return query !== undefined &&
    query.length >= 1 &&
    query.length <= maxQueryLength &&
    !query.includes("\0")
    ? query
    : undefined
}

export function validAsk(value: unknown): string | undefined {
  const ask = firstString(value)
  return ask !== undefined &&
    ask.length >= 1 &&
    ask.length <= maxAskLength &&
    !controlCharacter.test(ask)
    ? ask
    : undefined
}

function validPills(value: unknown): string | undefined {
  const pills = firstString(value)
  return pills !== undefined && pillsPattern.test(pills) ? pills : undefined
}

function validColumns(value: unknown): string | undefined {
  const columns = firstString(value)
  if (columns === undefined) return undefined
  const names = columns.split(",")
  return names.length <= maxColumns &&
    names.every((name) => name.length >= 1 && name.length <= maxColumnLength)
    ? columns
    : undefined
}

function validLine(value: unknown): string | undefined {
  const line = firstString(value)
  return line !== undefined && linePattern.test(line) ? line : undefined
}

export function validObservation(value: unknown): string | undefined {
  const id = firstString(value)
  return id !== undefined && uuidPattern.test(id) ? id : undefined
}

export function validSaved(value: unknown): string | undefined {
  return validObservation(value)
}

function unlessStandard<T>(value: T | undefined, standard: T): T | undefined {
  return value === standard ? undefined : value
}

export function validRange(raw: Record<string, unknown>): {
  from: string | undefined
  to: string | undefined
} {
  const from = firstString(raw.from)
  const to = firstString(raw.to)
  return from !== undefined &&
    to !== undefined &&
    isTimeValue(from) &&
    isTimeValue(to)
    ? { from, to }
    : { from: undefined, to: undefined }
}

export function validateLogsSearch(raw: Record<string, unknown>): LogsSearch {
  return {
    q: validQuery(raw.q),
    ask: validAsk(raw.ask),
    ...validRange(raw),
    f: validPills(raw.f),
    cols: validColumns(raw.cols),
    line: validLine(raw.line),
    view: firstString(raw.view) === "patterns" ? "patterns" : undefined,
    levels: levelsParam(parseLevels(raw.levels)),
    tail: firstString(raw.tail) === "1" ? "1" : undefined,
    observation: validObservation(raw.observation),
    saved: validSaved(raw.saved),
    page: unlessStandard(validPage(raw.page), 1),
    page_size: unlessStandard(validPageSize(raw.page_size), defaultPageSize),
    order: firstString(raw.order) === "oldest" ? "oldest" : undefined,
    editor: parseStoredMode(firstString(raw.editor) ?? null) ?? undefined,
    ...validChatOrigin(raw),
  }
}
