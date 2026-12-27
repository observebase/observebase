import { createHash } from "node:crypto"
import { isRecord } from "../narrow"
import { canonicalJSON } from "./key"

const maxSeen = 2000

const echoed = new Set([
  "query",
  "numerator_query",
  "denominator_query",
  "executed",
  "from",
  "to",
  "step_ms",
  "sampled",
])

export type Results = { fruitlessTurns: number; seen: string[] }

export function noResults(): Results {
  return { fruitlessTurns: 0, seen: [] }
}

function parsed(content: string): unknown {
  try {
    return JSON.parse(content)
  } catch {
    return undefined
  }
}

function holdsNothing(body: Record<string, unknown>): boolean {
  if (body["empty"] === true) {
    return true
  }
  const sizes = Object.values(body).flatMap((value) => {
    if (Array.isArray(value)) {
      return value.length
    }
    return isRecord(value) ? Object.keys(value).length : []
  })
  return Object.values(body).some(Array.isArray) && sizes.every((n) => n === 0)
}

function dataOf(content: string): string {
  const body = parsed(content)
  if (Array.isArray(body)) {
    return body.length === 0 ? "" : (canonicalJSON(content) ?? content)
  }
  if (!isRecord(body)) {
    return content.trim()
  }
  const own = Object.fromEntries(
    Object.entries(body).filter(([key]) => !echoed.has(key))
  )
  if (holdsNothing(own)) {
    return ""
  }
  const kept = JSON.stringify(own)
  return canonicalJSON(kept) ?? kept
}

export function bringsNew(
  results: Results,
  tool: string,
  content: string
): boolean {
  const data = dataOf(content)
  if (data === "") {
    return false
  }
  const key = createHash("sha256")
    .update(`${tool}\n${data}`)
    .digest("base64")
    .slice(0, 16)
  if (results.seen.includes(key)) {
    return false
  }
  results.seen = [...results.seen, key].slice(-maxSeen)
  return true
}
