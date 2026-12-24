import { createContext, useContext } from "react"

const Context = createContext(true)

export const AppLinksProvider = Context.Provider

export function useAppLinks(): boolean {
  return useContext(Context)
}
