export type QueryLanguage = "kql" | "lucene"
export type QueryForm = QueryLanguage | "dsl"

const whitespace = /^[ \t\r\n]*/
const quotedValue = /"(?:[^"\\]|\\.)*"/
const luceneSignals = [
  /(?:^|[\s(])[+-][\w"(@*]/,
  /[\w")]~\d*(?:[\s)]|$)/,
  /[\w")]\^\d/,
  /\b[\w.@-]+:\S+\s+(?:AND|OR)\s/,
]
const luceneOnly = /[[\]{}^]/
const dslSkeleton = '{\n  "query": {\n    "match_all": {}\n  }\n}'

export const formLabels: Record<QueryForm, string> = {
  kql: "KQL",
  lucene: "Lucene",
  dsl: "Query DSL",
}

function prefixOf(rest: string): { form: QueryForm; length: number } | null {
  const lower = rest.slice(0, 7).toLowerCase()
  if (lower === "lucene:") return { form: "lucene", length: 7 }
  if (lower.startsWith("kql:")) return { form: "kql", length: 4 }
  return null
}

export function defaultLanguage(source: {
  query_language?: QueryLanguage
}): QueryLanguage {
  return source.query_language ?? "kql"
}

export function splitForm(
  text: string,
  language: QueryLanguage = "kql"
): { form: QueryForm; body: string; offset: number } {
  const lead = whitespace.exec(text)?.[0].length ?? 0
  const rest = text.slice(lead)
  if (rest.startsWith("{")) {
    return { form: "dsl", body: rest.trim(), offset: lead }
  }
  const prefix = prefixOf(rest)
  const form = prefix?.form ?? language
  const afterPrefix = rest.slice(prefix?.length ?? 0)
  const skipped = whitespace.exec(afterPrefix)?.[0].length ?? 0
  return {
    form,
    body: afterPrefix.trim(),
    offset: lead + (prefix?.length ?? 0) + skipped,
  }
}

export function formOf(
  text: string,
  language: QueryLanguage = "kql"
): QueryForm {
  return splitForm(text, language).form
}

export function withForm(
  text: string,
  form: QueryForm,
  language: QueryLanguage = "kql"
): string {
  const { form: current, body } = splitForm(text, language)
  if (form === "dsl") return body === "" ? dslSkeleton : text
  if (current === "dsl") return text
  return form === language ? body : `${form}: ${body}`
}

function namesNoForm(text: string): boolean {
  const rest = text.trimStart()
  return !rest.startsWith("{") && prefixOf(rest) === null
}

function matchesEverything(text: string): boolean {
  return ["", "*"].includes(text.trim())
}

export function carriedQuery(
  text: string,
  from: QueryLanguage,
  to: QueryLanguage
): string {
  return from === to || matchesEverything(text) || !namesNoForm(text)
    ? text
    : `${from}: ${text}`
}

export function editableQuery(text: string, language: QueryLanguage): string {
  return language === "lucene" && matchesEverything(text)
    ? `kql: ${text}`
    : carriedQuery(text, language, "kql")
}

export function looksLikeLucene(text: string): boolean {
  return luceneSignals.some((signal) => signal.test(text))
}

function lowerOperators(segment: string): string {
  return segment.replace(/(?<=^|[\s)])(AND|OR|NOT)(?=[\s(]|$)/g, (word) =>
    word.toLowerCase()
  )
}

function kqlSegment(segment: string): string {
  return lowerOperators(
    segment
      .replace(/(^|[\s(])\+(?=[^\s)])/g, "$1")
      .replace(/(^|[\s(])-(?=[^\s)])/g, "$1not ")
      .replace(/~\d*(?=[\s)]|$)/g, "")
  )
}

export function kqlFromLucene(text: string): string | null {
  const { form, body } = splitForm(text)
  if (form === "dsl") return null
  const pieces = body.split(new RegExp(`(${quotedValue.source})`))
  const unquoted = pieces.filter((_, index) => index % 2 === 0)
  if (unquoted.some((piece) => luceneOnly.test(piece))) return null
  const converted = pieces
    .map((piece, index) => (index % 2 === 0 ? kqlSegment(piece) : piece))
    .join("")
  return converted === body ? null : converted
}
