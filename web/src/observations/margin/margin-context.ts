import { createContext, useContext } from "react"

import type { CanvasSubject } from "@/comments/canvas-host"
import type { GateInput } from "@/conversation/delivery"

export type MarginHost = {
  subject: CanvasSubject
  gate: GateInput
  mayChangePage: boolean
  beforeWrite: () => Promise<void>
  onOpenThread: (threadId: string) => void
  onReturn: (blockId: string) => void
}

const MarginContext = createContext<MarginHost | null>(null)

export const MarginProvider = MarginContext.Provider

export function useMarginHost(): MarginHost {
  const host = useContext(MarginContext)
  if (host === null) throw new Error("This card belongs beside a page")
  return host
}
