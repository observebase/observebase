import { createContext, useContext } from "react"

import { useIsTraceOpen } from "./trace-holder"

const lineAttribute = "data-trace-line"
const threadAttribute = "data-trace-line-thread"

export const LinesInThread = createContext<string | null>(null)

export function useTraceLine(id: string) {
  const threadId = useContext(LinesInThread)
  return {
    isOpen: useIsTraceOpen(id, threadId),
    attributes: { [lineAttribute]: id, [threadAttribute]: threadId ?? "" },
  }
}

export function traceLineOf(
  id: string,
  threadId: string | null
): HTMLElement | null {
  const lines = [
    ...document.querySelectorAll<HTMLElement>(
      `[${lineAttribute}="${CSS.escape(id)}"]`
    ),
  ]
  return (
    lines.find(
      (line) => line.getAttribute(threadAttribute) === (threadId ?? "")
    ) ??
    lines[0] ??
    null
  )
}

export function goToTraceLine(id: string, threadId: string | null): void {
  requestAnimationFrame(() => {
    const line = traceLineOf(id, threadId)
    line?.scrollIntoView({ block: "center" })
    line?.focus({ preventScroll: true })
  })
}
