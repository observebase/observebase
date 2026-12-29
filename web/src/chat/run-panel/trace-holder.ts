import { useCallback, useEffect, useId, useLayoutEffect } from "react"
import { create } from "zustand"

import type { TracePlacement } from "../thread/thread-placement"

type ShownTrace = {
  id: string
  threadId: string | null
  beside: boolean
  insteadOfThread: boolean
}

type Trace = {
  holder: string | null
  shown: ShownTrace | null
  threadOpenedLast: boolean
  threadBeside: boolean
}

const runInAddress = "run in the address"

const useTrace = create<Trace>()(() => ({
  holder: null,
  shown: null,
  threadOpenedLast: false,
  threadBeside: false,
}))

export function bringTraceForward(): void {
  useTrace.setState({ threadOpenedLast: false })
}

export function bringThreadForward(): void {
  useTrace.setState({ threadOpenedLast: true })
}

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
  useLayoutEffect(() => useTrace.setState({ holder: runInAddress }), [])
  useEffect(
    () =>
      useTrace.subscribe((now, before) => {
        if (before.holder === runInAddress && now.holder !== runInAddress) {
          onReplaced()
        }
      }),
    [onReplaced]
  )
}

export function useGivesWayToThread({
  insteadOfThread,
}: TracePlacement): boolean {
  return useIsThreadOpenedLast() && insteadOfThread
}

export function useIsThreadOpenedLast(): boolean {
  return useTrace(({ threadOpenedLast }) => threadOpenedLast)
}

export function useIsThreadBeside(): boolean {
  return useTrace(({ threadBeside }) => threadBeside)
}

export function useReportTrace(
  id: string,
  threadId: string | null,
  { beside, insteadOfThread }: TracePlacement
) {
  useLayoutEffect(() => {
    const shown = { id, threadId, beside, insteadOfThread }
    useTrace.setState({ shown })
    return () =>
      useTrace.setState((now) => (now.shown === shown ? { shown: null } : now))
  }, [id, threadId, beside, insteadOfThread])
}

export function useReportThread(threadId: string): void {
  useLayoutEffect(() => {
    bringThreadForward()
    return bringTraceForward
  }, [threadId])
}

export function useThreadBehindTrace(): boolean {
  useLayoutEffect(() => {
    useTrace.setState({ threadBeside: true })
    return () => useTrace.setState({ threadBeside: false })
  }, [])
  return useTrace(({ shown }) => shown?.insteadOfThread === true)
}

export function useIsTraceOpen(id: string, threadId: string | null): boolean {
  return useTrace(
    ({ shown }) => shown?.id === id && shown.threadId === threadId
  )
}

export function isTraceBeside(): boolean {
  return useTrace.getState().shown?.beside === true
}
