import { createContext, useContext, type ReactNode } from "react"
import { createPortal } from "react-dom"

export const LeadHostContext = createContext<HTMLElement | null>(null)

export function TopRowLead({ children }: { children: ReactNode }) {
  const host = useContext(LeadHostContext)
  if (!host) return null
  return createPortal(children, host)
}
