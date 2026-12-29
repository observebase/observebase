import { json } from "@codemirror/lang-json"
import { sql, StandardSQL } from "@codemirror/lang-sql"
import type { Language } from "@codemirror/language"
import { highlightTree, tagHighlighter, tags } from "@lezer/highlight"
import { LanguageType, promQLLanguage } from "@prometheus-io/codemirror-promql"

export type ColoredPart = { text: string; className: string | null }

const colors = tagHighlighter([
  { tag: [tags.keyword, tags.operatorKeyword], class: "text-syntax-keyword" },
  { tag: tags.function(tags.variableName), class: "text-syntax-function" },
  {
    tag: [tags.string, tags.special(tags.string)],
    class: "text-syntax-string",
  },
  {
    tag: [tags.number, tags.bool, tags.null],
    class: "text-syntax-number",
  },
  { tag: tags.comment, class: "text-muted-foreground" },
])

const languages: Record<string, () => Language> = {
  sql: () => sql({ dialect: StandardSQL }).language,
  json: () => json().language,
  promql: () => promQLLanguage(LanguageType.PromQL),
}

const aliases: Record<string, string> = {
  clickhouse: "sql",
  prometheus: "promql",
  prom: "promql",
}

export type ColoredRange = { from: number; to: number; className: string }

export function coloredRanges(code: string, language: string): ColoredRange[] {
  const name = language.toLowerCase()
  const parser = languages[aliases[name] ?? name]?.().parser
  if (parser === undefined) return []
  const ranges: ColoredRange[] = []
  highlightTree(parser.parse(code), colors, (from, to, className) =>
    ranges.push({ from, to, className })
  )
  return ranges
}

export function coloredParts(code: string, language: string): ColoredPart[] {
  const parts: ColoredPart[] = []
  let at = 0
  for (const { from, to, className } of coloredRanges(code, language)) {
    if (from > at) parts.push({ text: code.slice(at, from), className: null })
    parts.push({ text: code.slice(from, to), className })
    at = to
  }
  if (at < code.length) parts.push({ text: code.slice(at), className: null })
  return parts
}
