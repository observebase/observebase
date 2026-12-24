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
