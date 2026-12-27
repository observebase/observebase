import { byteLength } from "../brief/gofmt"
import { isRecord } from "../narrow"
import type { Fact, GroundingRecord } from "./record"

type StoredFact = Omit<Fact, "query" | "asked"> & {
  query?: number
  asked?: number
}

export type StoredRecord = Omit<GroundingRecord, "facts"> & {
  texts: string[]
  facts: StoredFact[]
}

export function isStoredRecord(value: unknown): value is StoredRecord {
  return (
    isRecord(value) &&
    Array.isArray(value["texts"]) &&
    Array.isArray(value["facts"])
  )
}

export function packRecord(r: GroundingRecord): StoredRecord {
  const texts: string[] = []
  const index = new Map<string, number>()
  const ref = (text: string | undefined): number | undefined => {
    if (text === undefined) {
      return undefined
    }
    let i = index.get(text)
    if (i === undefined) {
      i = texts.length
      texts.push(text)
      index.set(text, i)
    }
    return i
  }
  const facts = r.facts.map(({ query, asked, ...rest }): StoredFact => {
    const q = ref(query)
    const a = ref(asked)
    return {
      ...rest,
      ...(q === undefined ? {} : { query: q }),
      ...(a === undefined ? {} : { asked: a }),
    }
  })
  return { ...r, texts, facts }
}

function sizeOf(value: unknown): number {
  return byteLength(JSON.stringify(value))
}

export function packWithin(
  r: GroundingRecord,
  maxBytes: number,
  cited: ReadonlySet<string>
): StoredRecord | null {
  const whole = packRecord(r)
  if (sizeOf(whole) <= maxBytes) {
    return whole
  }
  const facts = whole.facts.map((fact) => {
    const rest = { ...fact }
    delete rest.query
    delete rest.asked
    return rest
  })
  const bare: StoredRecord = { ...r, texts: [], facts: [] }
  let room = maxBytes - sizeOf(bare)
  if (room < 0) {
    return null
  }
  const kept = new Set<string>()
  const byNeed = facts
    .toReversed()
    .sort((a, b) => Number(cited.has(b.id)) - Number(cited.has(a.id)))
  for (const fact of byNeed) {
    room -= sizeOf(fact) + 1
    if (room < 0) {
      break
    }
    kept.add(fact.id)
  }
  return { ...bare, facts: facts.filter((fact) => kept.has(fact.id)) }
}

export function unpackRecord(s: StoredRecord): GroundingRecord {
  const { texts, facts, ...rest } = s
  const text = (i: number | undefined): string | undefined =>
    i === undefined ? undefined : texts[i]
  return {
    ...rest,
    facts: facts.map(({ query, asked, ...f }): Fact => {
      const q = text(query)
      const a = text(asked)
      return {
        ...f,
        ...(q === undefined ? {} : { query: q }),
        ...(a === undefined ? {} : { asked: a }),
      }
    }),
  }
}
