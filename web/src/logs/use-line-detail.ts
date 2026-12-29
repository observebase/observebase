import { useId, useRef, useState } from "react"

import type { LogSelection } from "@/panels/logs/logs-panel"

import type { DetailTab } from "./workspace"

type HeldLine = { selection: LogSelection; tab: DetailTab; scope: string }

export function useLineDetail(scope: string, onOpen: () => void) {
  const drawerId = useId()
  const [held, setHeld] = useState<HeldLine | null>(null)
  const trigger = useRef<HTMLElement | null>(null)
  const current = held?.scope === scope ? held : null
  const selection = current?.selection ?? null
  const tab = current?.tab ?? "table"

  function select(next: LogSelection | null, nextTab?: DetailTab) {
    if (next === null) {
      setHeld(null)
      return
    }
    if (selection === null) {
      trigger.current =
        document.activeElement instanceof HTMLElement
          ? document.activeElement
          : null
    }
    onOpen()
    setHeld({ selection: next, tab: nextTab ?? tab, scope })
  }

  function setTab(next: DetailTab) {
    setHeld((line) => (line === null ? null : { ...line, tab: next }))
  }

  return { detail: { selection, tab, drawerId, select, setTab }, trigger }
}
