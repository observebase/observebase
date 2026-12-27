import { useEffect, useRef, type RefObject } from "react"

import { discussionCounts } from "@/chat/thread/discussion-counts"
import { OpenThreadList } from "@/chat/thread/open-thread-list"
import {
  useThreadListEndsWith,
  useThreadListOf,
} from "@/chat/thread/thread-list-store"
import type { ThreadPlacement } from "@/chat/thread/thread-placement"
import { ThreadsButton } from "@/chat/thread/threads-button"
import type { ThreadWithMessages } from "@/comments/thread-queries"

export type DiscussionList = {
  observationId: string
  chatId: string | null
  threads: readonly ThreadWithMessages[]
  shown: boolean
  beside: boolean
  placement: ThreadPlacement
  onOpen: (threadId: string) => void
}

export function useDiscussionList(
  { observationId, chatId, shown, beside }: DiscussionList,
  headingRef: RefObject<HTMLHeadingElement | null>
): { inPanel: boolean; isBeside: boolean } {
  useThreadListEndsWith(observationId)
  const open = useThreadListOf(chatId)
  const inPanel = open && shown && !beside
  const wasInPanel = useRef(false)
  useEffect(() => {
    if (wasInPanel.current && !open) headingRef.current?.focus()
    wasInPanel.current = inPanel
  }, [inPanel, open, headingRef])
  return { inPanel, isBeside: open && shown && beside }
}

export function DiscussionThreadsButton({ list }: { list: DiscussionList }) {
  if (list.chatId === null) return null
  return (
    <ThreadsButton chatId={list.chatId} {...discussionCounts(list.threads)} />
  )
}

export function DiscussionThreads({
  list,
  panelHeading,
}: {
  list: DiscussionList
  panelHeading?: {
    headingId: string
    headingRef: RefObject<HTMLHeadingElement | null>
  }
}) {
  return (
    <OpenThreadList
      source={{
        kind: "discussion",
        target: `observation:${list.observationId}`,
        onOpen: list.onOpen,
      }}
      look={
        panelHeading === undefined
          ? { at: "beside", foldsSidebar: list.placement.foldsSidebar }
          : { at: "card", ...panelHeading }
      }
      backLabel="Back to discussion"
    />
  )
}
