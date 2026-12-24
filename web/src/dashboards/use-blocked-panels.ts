import { useCallback, useEffect, useRef } from "react"

import type { VariableState } from "./use-variables"

export function useBlockedPanels(blocking: VariableState | undefined) {
  const retryBlocking = useRef<(() => void) | undefined>(undefined)
  useEffect(() => {
    retryBlocking.current = blocking?.retry
  })
  const onRetryBlocked = useCallback(() => retryBlocking.current?.(), [])
  const blockedBy = blocking
    ? (blocking.variable.label ?? blocking.variable.name)
    : undefined
  return { blockedBy, onRetryBlocked }
}
