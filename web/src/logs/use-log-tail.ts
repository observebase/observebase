import { useState } from "react"

import { rowCount } from "./frames"
import { useLiveTail } from "./use-live-tail"
import type { LogsWorkspace } from "./workspace"

export function useLogTail({
  uid,
  query,
  scope,
  results,
  page,
  announce,
}: {
  uid: string
  query: string | undefined
  scope: string
  results: LogsWorkspace["results"]
  page: number
  announce: (text: string) => void
}): LogsWorkspace["tail"] {
  const [session, setSession] = useState(0)
  const [on, setOn] = useState(false)
  const [shown, setShown] = useState(false)
  const [tailScope, setTailScope] = useState(scope)
  if (tailScope !== scope) {
    setTailScope(scope)
    setOn(false)
    setShown(false)
  }
  const liveTail = useLiveTail({
    uid,
    query: query ?? "",
    seed: page === 1 ? (results.data?.frames ?? []) : [],
    running: on,
    session,
    onFailed: () => setOn(false),
  })

  function lineCount(): number {
    if (shown) return rowCount(liveTail.buffer.frames)
    return results.data ? rowCount(results.data.frames) : 0
  }

  return {
    ...liveTail,
    on,
    shown,
    start: () => {
      setSession((current) => current + 1)
      setOn(true)
      setShown(true)
      announce("Live tail on")
    },
    stop: () => {
      if (!on) return
      setOn(false)
      announce(`Live tail stopped, ${lineCount().toLocaleString("en")} lines`)
    },
    leave: () => {
      setOn(false)
      setShown(false)
    },
  }
}
