import { useState, useSyncExternalStore } from "react"
import * as z from "zod/mini"

import { parseJson } from "@/lib/parse"
import { scopedKey } from "@/lib/scoped-storage"
import type { FieldKeyEvent } from "@/message-field/text-field"

export type HistoryList = "prompts" | "comments"

const listKeys: Record<HistoryList, string> = {
  prompts: "observebase-prompt-history",
  comments: "observebase-comment-history",
}
const promptHistoryLimit = 20

export type HistoryCursor = { index: number; draft: string }

export const freshCursor: HistoryCursor = { index: -1, draft: "" }

const storedHistory = z.array(z.string())
const noEntries: readonly string[] = []

export function parseStoredHistory(raw: string | null): string[] {
  return parseJson(storedHistory, raw, []).slice(0, promptHistoryLimit)
}

export function pushPrompt(
  history: readonly string[],
  prompt: string
): string[] {
  const trimmed = prompt.trim()
  if (trimmed === "") return [...history]
  return [trimmed, ...history.filter((entry) => entry !== trimmed)].slice(
    0,
    promptHistoryLimit
  )
}

export function stepHistory(
  history: readonly string[],
  cursor: HistoryCursor,
  direction: "older" | "newer",
  text: string
): { cursor: HistoryCursor; text: string } | null {
  if (direction === "older") {
    const index = cursor.index + 1
    if (index >= history.length) return null
    const entry = history[index]
    if (entry === undefined) return null
    const draft = cursor.index === -1 ? text : cursor.draft
    return { cursor: { index, draft }, text: entry }
  }
  if (cursor.index === -1) return null
  const index = cursor.index - 1
  const entry = index === -1 ? cursor.draft : history[index]
  if (entry === undefined) return null
  return { cursor: { index, draft: cursor.draft }, text: entry }
}

export function historyStep(
  event: Pick<
    KeyboardEvent,
    "key" | "shiftKey" | "altKey" | "ctrlKey" | "metaKey"
  >,
  empty: boolean,
  browsing: boolean
): "older" | "newer" | null {
  if (event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) {
    return null
  }
  if (event.key === "ArrowUp" && (empty || browsing)) return "older"
  if (event.key === "ArrowDown" && browsing) return "newer"
  return null
}

const listeners = new Set<() => void>()
const unsaved = new Map<string, string>()
const parsed = new Map<string, { raw: string | null; entries: string[] }>()

function readRaw(key: string): string | null {
  const held = unsaved.get(key)
  if (held !== undefined) return held
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function writeRaw(key: string, raw: string) {
  try {
    localStorage.setItem(key, raw)
    unsaved.delete(key)
  } catch {
    unsaved.set(key, raw)
  }
}

function snapshot(list: HistoryList): readonly string[] {
  const key = scopedKey(listKeys[list])
  if (key === null) return noEntries
  const raw = readRaw(key)
  const known = parsed.get(key)
  if (known?.raw === raw) return known.entries
  const entries = parseStoredHistory(raw)
  parsed.set(key, { raw, entries })
  return entries
}

function announce() {
  for (const listener of listeners) listener()
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  window.addEventListener("storage", listener)
  return () => {
    listeners.delete(listener)
    window.removeEventListener("storage", listener)
  }
}

export function recordHistory(list: HistoryList, text: string) {
  const key = scopedKey(listKeys[list])
  if (key === null || text.trim() === "") return
  writeRaw(key, JSON.stringify(pushPrompt(snapshot(list), text)))
  announce()
}

export function useHistory(list: HistoryList): readonly string[] {
  return useSyncExternalStore(
    subscribe,
    () => snapshot(list),
    () => noEntries
  )
}

export function useRecall(
  list: HistoryList,
  text: string,
  setText: (text: string) => void
) {
  const entries = useHistory(list)
  const [cursor, setCursor] = useState(freshCursor)
  const browsing = cursor.index !== -1

  function onKeyDown(event: FieldKeyEvent): boolean {
    const direction = historyStep(event, text === "", browsing)
    if (direction === null) return false
    const step = stepHistory(entries, cursor, direction, text)
    if (step === null && !browsing) return false
    event.preventDefault()
    if (step !== null) {
      setCursor(step.cursor)
      setText(step.text)
    }
    return true
  }

  return {
    entries,
    onKeyDown,
    stopBrowsing: () => setCursor(freshCursor),
    record: (sent: string) => {
      recordHistory(list, sent)
      setCursor(freshCursor)
    },
  }
}
