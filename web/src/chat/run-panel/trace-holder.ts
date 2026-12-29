import { useCallback, useEffect, useId, useLayoutEffect } from "react"
import { create } from "zustand"

import type { TracePlacement } from "../thread/thread-placement"

type ShownTrace = { id: string; beside: boolean; insteadOfThread: boolean }

type Trace = {
  holder: string | null
  shown: ShownTrace | null
  threadOpenedLast: boolean
}

const useTrace = create<Trace>()(() => ({
  holder: null,
  shown: null,
  threadOpenedLast: false,
}))

export function useHoldTrace(): { held: boolean; hold: () => void } {
  const id = useId()
  const held = useTrace(({ holder }) => holder === id)
  const hold = useCallback(
    () => useTrace.setState({ holder: id, threadOpenedLast: false }),
    [id]
  )
  return { held, hold }
}

export function useHoldTraceWhileOpen(onReplaced: () => void) {
  const id = useId()
  useLayoutEffect(
    () => useTrace.setState({ holder: id, threadOpenedLast: false }),
    [id]
  )
  useEffect(
    () =>
      useTrace.subscribe((now, before) => {
        if (before.holder === id && now.holder !== id) onReplaced()
      }),
    [id, onReplaced]
  )
}

export function useGivesWayToThread({
  insteadOfThread,
}: TracePlacement): boolean {
  return useTrace(({ threadOpenedLast }) => threadOpenedLast) && insteadOfThread
}

export function useReportTrace(
  id: string,
  { beside, insteadOfThread }: TracePlacement
) {
  useLayoutEffect(() => {
    useTrace.setState({ shown: { id, beside, insteadOfThread } })
    return () => useTrace.setState({ shown: null })
  }, [id, beside, insteadOfThread])
}

export function useThreadBehindTrace(threadId: string): boolean {
  useLayoutEffect(() => {
    useTrace.setState({ threadOpenedLast: true })
    return () => useTrace.setState({ threadOpenedLast: false })
  }, [threadId])
  return useTrace(({ shown }) => shown?.insteadOfThread === true)
}

export function useIsTraceOpen(id: string): boolean {
  return useTrace(({ shown }) => shown?.id === id)
}

export function isTraceBeside(): boolean {
  return useTrace.getState().shown?.beside === true
}
