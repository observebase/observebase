import { scopedKey } from "@/lib/scoped-storage"

import type { Place } from "./delivery"

function storageKey(place: Place, key: string): string | null {
  return place.kind === "chat" && place.chatId !== null
    ? scopedKey(`observebase-unsent-${key}`)
    : null
}

export function unsentText(place: Place, key: string): string | undefined {
  const at = storageKey(place, key)
  if (at === null) return undefined
  try {
    return sessionStorage.getItem(at) ?? undefined
  } catch {
    return undefined
  }
}

export function holdUnsentText(place: Place, key: string, text: string) {
  const at = storageKey(place, key)
  if (at === null) return
  try {
    if (text === "") sessionStorage.removeItem(at)
    else sessionStorage.setItem(at, text)
  } catch {
    return
  }
}
