import { useState } from "react"

import { mentionTriggerAt } from "./mentions"

export type InlineMention = {
  replaceFrom: number | null
  close: () => void
  typed: (previous: string, value: string, caret: number) => void
}

export function useInlineMention(): InlineMention {
  const [replaceFrom, setReplaceFrom] = useState<number | null>(null)

  function typed(previous: string, value: string, caret: number) {
    if (value.length <= previous.length) return
    const trigger = mentionTriggerAt(value, caret)
    if (trigger !== null) setReplaceFrom(trigger)
  }

  return { replaceFrom, close: () => setReplaceFrom(null), typed }
}
