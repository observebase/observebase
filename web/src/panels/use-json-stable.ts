import { useState } from "react"

import { stableJson } from "@/lib/json"

export function useJsonStable<T>(value: T): T {
  const key = stableJson(value)
  const [kept, setKept] = useState({ key, value })
  if (kept.key === key) return kept.value
  setKept({ key, value })
  return value
}
