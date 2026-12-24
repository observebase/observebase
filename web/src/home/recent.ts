import { useEffect, useState } from "react"
import * as z from "zod/mini"

import { parseJson, validItems } from "@/lib/parse"
import { scopedKey } from "@/lib/scoped-storage"

const recentKeys = {
  dashboard: "observebase-recent-dashboards",
  observation: "observebase-recent-observations",
} as const

export type RecentKind = keyof typeof recentKeys
const recentLimit = 20

export type RecentEntry = { id: string; title: string; viewed_at: string }

const recentEntry = z.object({
  id: z.string().check(z.minLength(1)),
  title: z.string(),
  viewed_at: z
    .string()
    .check(z.refine((value) => !Number.isNaN(Date.parse(value)))),
})

const storedRecent = validItems<RecentEntry>(recentEntry)

export function parseRecent(raw: string | null): RecentEntry[] {
  const seen = new Set<string>()
  return parseJson(storedRecent, raw, [])
    .filter((entry) => {
      if (seen.has(entry.id)) return false
      seen.add(entry.id)
      return true
    })
    .slice(0, recentLimit)
}

export function recordRecent(
  list: readonly RecentEntry[],
  entry: { id: string; title: string },
  now: Date
): RecentEntry[] {
  return [
    { id: entry.id, title: entry.title, viewed_at: now.toISOString() },
    ...list.filter((recent) => recent.id !== entry.id),
  ].slice(0, recentLimit)
}

export function readRecent(kind: RecentKind): RecentEntry[] {
  const key = scopedKey(recentKeys[kind])
  if (key === null) return []
  try {
    return parseRecent(localStorage.getItem(key))
  } catch {
    return []
  }
}

function writeRecent(kind: RecentKind, list: readonly RecentEntry[]) {
  const key = scopedKey(recentKeys[kind])
  if (key === null) return
  try {
    localStorage.setItem(key, JSON.stringify(list))
  } catch {
    return
  }
}

export function useRecordRecent(
  kind: RecentKind,
  id: string,
  title: string | undefined
) {
  useEffect(() => {
    if (title === undefined) return
    writeRecent(kind, recordRecent(readRecent(kind), { id, title }, new Date()))
  }, [kind, id, title])
}

export function useRecent(kind: RecentKind): RecentEntry[] {
  const [recent] = useState(() => readRecent(kind))
  return recent
}
