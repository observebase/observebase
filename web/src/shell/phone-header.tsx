import { createContext, useContext, type ReactNode } from "react"
import { createPortal } from "react-dom"
import { useMatches } from "@tanstack/react-router"

export const PhoneHeaderHostContext = createContext<HTMLElement | null>(null)

export function useRouteHasPhoneHeader(): boolean {
  return useMatches({
    select: (matches) =>
      matches.some((match) => match.staticData.phoneHeader === true),
  })
}

export function PhoneHeader({ children }: { children: ReactNode }) {
  const host = useContext(PhoneHeaderHostContext)
  if (!host) return null
  return createPortal(children, host)
}
