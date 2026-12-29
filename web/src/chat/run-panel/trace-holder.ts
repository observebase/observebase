import { useCallback, useId, useLayoutEffect } from "react"
import { create } from "zustand"

type Trace = { holder: string | null; beside: boolean }

const useTrace = create<Trace>()(() => ({ holder: null, beside: false }))

export function useHoldTrace(): { held: boolean; hold: () => void } {
  const id = useId()
  const held = useTrace(({ holder }) => holder === id)
  const hold = useCallback(() => useTrace.setState({ holder: id }), [id])
  return { held, hold }
}

export function useReportTraceBeside(beside: boolean) {
  useLayoutEffect(() => {
    useTrace.setState({ beside })
    return () => useTrace.setState({ beside: false })
  }, [beside])
}

export function isTraceBeside(): boolean {
  return useTrace.getState().beside
}
