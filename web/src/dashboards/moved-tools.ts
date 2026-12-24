import { createContext, useContext, type ReactNode } from "react"

export type MovedTool = { key: string; name: string; item: ReactNode }

const MovedTools = createContext<readonly MovedTool[]>([])

export const MovedToolsProvider = MovedTools.Provider

export function useMovedTools(): readonly MovedTool[] {
  return useContext(MovedTools)
}
