import { useSyncExternalStore } from "react"

const holders = new Set<symbol>()
let streamedRun: { id: string; readers: number } | null = null
const listeners = new Set<() => void>()

function notify() {
  for (const listener of listeners) listener()
}

export function holdPageStream(): () => void {
  const holder = Symbol()
  holders.add(holder)
  notify()
  return () => {
    holders.delete(holder)
    notify()
  }
}

export function holdPageStreamForRun(runId: string): (() => void) | null {
  streamedRun ??= { id: runId, readers: 0 }
  if (streamedRun.id !== runId) return null
  const held = streamedRun
  held.readers++
  notify()
  return () => {
    held.readers--
    if (held.readers > 0) return
    streamedRun = null
    notify()
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export function usePageStreamHeld(): boolean {
  return useSyncExternalStore(
    subscribe,
    () => holders.size > 0 || streamedRun !== null
  )
}

export function usePageStreamFreeForRun(runId: string): boolean {
  return useSyncExternalStore(
    subscribe,
    () =>
      holders.size === 0 && (streamedRun === null || streamedRun.id === runId)
  )
}
