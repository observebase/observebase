import { useEffect, useRef } from "react"
import { useQueryClient, type QueryKey } from "@tanstack/react-query"

import type { ActivityEvent } from "./activity-match"
import { useActivitySubscription } from "./activity-stream"

const debounceMs = 1000

export function useLiveInvalidation(
  types: readonly ActivityEvent["type"][],
  keys: readonly QueryKey[]
) {
  const queryClient = useQueryClient()
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const keysRef = useRef(keys)
  useEffect(() => {
    keysRef.current = keys
  })
  useEffect(() => () => clearTimeout(timer.current), [])

  const refresh = () => {
    clearTimeout(timer.current)
    timer.current = setTimeout(() => {
      for (const queryKey of keysRef.current) {
        void queryClient.invalidateQueries({ queryKey })
      }
    }, debounceMs)
  }
  useActivitySubscription({
    types,
    onEvent: refresh,
    onGap: refresh,
  })
}
