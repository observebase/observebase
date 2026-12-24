import { insertPlan, type EditPlan } from "@/query-editor/edit-plan"

const plainPromName = /^[a-zA-Z_:][a-zA-Z0-9_:]*$/

function escapeWith(value: string, quote: string): string {
  return value
    .replaceAll("\\", "\\\\")
    .replaceAll(quote, `\\${quote}`)
    .replaceAll("\n", "\\n")
}

function promString(value: string): string {
  return `"${escapeWith(value, '"')}"`
}

export function metricInsert(type: string | undefined, name: string): string {
  if (type === "clickhouse") return `MetricName = '${escapeWith(name, "'")}'`
  return plainPromName.test(name) ? name : `{${promString(name)}}`
}

export function matcherInsert(
  type: string | undefined,
  label: string,
  value: string
): string {
  if (type === "clickhouse") return `${label} = '${escapeWith(value, "'")}'`
  const name = plainPromName.test(label) ? label : promString(label)
  return `${name}=${promString(value)}`
}

type Selector = { open: number; close: number }

const quotes = new Set(['"', "'", "`"])
const nameChar = /[A-Za-z0-9_:]/

function selectors(doc: string): Selector[] {
  const found: Selector[] = []
  let quote: string | null = null
  let open = -1
  for (let index = 0; index < doc.length; index++) {
    const char = doc.charAt(index)
    if (quote !== null) {
      if (char === "\\" && quote !== "`") index++
      else if (char === quote) quote = null
    } else if (quotes.has(char)) quote = char
    else if (char === "{") open = index
    else if (char === "}" && open !== -1) {
      found.push({ open, close: index })
      open = -1
    }
  }
  return found
}

function promMatcherPlan(matcher: string): EditPlan {
  return (doc, from, to) => {
    const selector = selectors(doc).find(
      ({ open, close }) => from >= open && from <= close + 1
    )
    if (selector !== undefined) {
      const start = selector.open + 1
      const inner = doc.slice(start, selector.close)
      if (inner.trim() === "") {
        return { from: start, to: selector.close, insert: matcher }
      }
      const end = start + inner.trimEnd().length
      const separator = doc.charAt(end - 1) === "," ? " " : ", "
      return { from: end, to: end, insert: separator + matcher }
    }
    const braced = `{${matcher}}`
    return nameChar.test(doc.charAt(from - 1))
      ? { from, to: from, insert: braced }
      : { from, to, insert: braced }
  }
}

export function matcherPlan(
  type: string | undefined,
  label: string,
  value: string
): EditPlan {
  const text = matcherInsert(type, label, value)
  return type === "clickhouse" ? insertPlan(text) : promMatcherPlan(text)
}
