import { createContext, useContext, type ReactNode } from "react"
import { createPortal } from "react-dom"

export const topRowTitleClass = "min-w-0 truncate text-sm font-semibold"

export const topRowCrumbClass = "min-w-[2em] shrink-[1000] truncate"

export const TitleHostContext = createContext<HTMLElement | null>(null)

export function TopRowTitle({ children }: { children: ReactNode }) {
  const host = useContext(TitleHostContext)
  if (!host) return null
  return createPortal(children, host)
}
