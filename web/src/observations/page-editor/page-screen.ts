import { createContext, useContext } from "react"

import type { ThreadWithMessages } from "@/comments/thread-queries"

import type { headerBlocks } from "../finding-header"
import type { Block, Observation } from "../queries"
import type { Suggestion } from "../suggestion-queries"
import type { KeptPage } from "./kept-pages"
import type { PageView } from "./page-session"
import type { RowArrange } from "./use-row-arrange"

export type PageScreen = {
  observation: Observation
  page: KeptPage
  view: PageView
  arrange: RowArrange
  headers: ReturnType<typeof headerBlocks>
  threads: ReadonlyMap<string, readonly ThreadWithMessages[]>
  highlightedBlockId: string | null
  canComment: boolean
  suggestions: ReadonlyMap<string, Suggestion>
  onSuggest: (block: Block) => void
  onOpenThread: (threadId: string) => void
  onAdded: (blockId: string) => void
  showBlock: (blockId: string, focus: boolean) => void
}

export const PageScreenContext = createContext<PageScreen | null>(null)

export function usePageScreen(): PageScreen {
  const screen = useContext(PageScreenContext)
  if (screen === null) throw new Error("This view belongs inside a page editor")
  return screen
}
