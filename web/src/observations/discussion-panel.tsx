import {
  useContext,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react"
import { createPortal } from "react-dom"

import { ThreadSlot } from "@/chat/thread/open-thread"
import { closeThreadList } from "@/chat/thread/thread-list-store"
import { DockHeader } from "@/components/dock/dock-header"
import { DockPanel } from "@/components/dock/dock-panel"
import { PanelHostContext } from "@/shell/side-panel"

import {
  DiscussionThreads,
  DiscussionThreadsButton,
  useDiscussionList,
  type DiscussionList,
} from "./discussion-list"

const discussionWidth = 440

function closeOnEscape(onClose: () => void) {
  return (event: KeyboardEvent<HTMLElement>) => {
    if (event.key !== "Escape" || event.defaultPrevented) return
    if (!(event.target instanceof Node)) return
    if (event.currentTarget.contains(event.target)) onClose()
  }
}

export function DiscussionPanel({
  isPrivate,
  hidden,
  headingId,
  headingRef,
  thread,
  list,
  onClose,
  children,
}: {
  isPrivate: boolean
  hidden: boolean
  headingId: string
  headingRef: RefObject<HTMLHeadingElement | null>
  thread: { home: HTMLElement; fillsScreen: boolean; onBack: () => void } | null
  list: DiscussionList
  onClose: () => void
  children: ReactNode
}) {
  const host = useContext(PanelHostContext)
  const { inPanel, isBeside } = useDiscussionList(list, headingRef)
  if (host === null) return null
  return createPortal(
    <>
      <DockPanel
        panelKey="observation-discussion"
        isConversation
        labelledBy={headingId}
        size={{
          kind: "observation-discussion",
          name: "the discussion",
          initial: discussionWidth,
        }}
        stacked={
          thread?.fillsScreen === true ||
          (inPanel && list.placement.at === "phone")
            ? "screen"
            : "container"
        }
        hidden={hidden}
        onKeyDown={closeOnEscape(
          inPanel ? closeThreadList : (thread?.onBack ?? onClose)
        )}
      >
        {inPanel ? (
          <DiscussionThreads
            list={list}
            panelHeading={{ headingId, headingRef }}
          />
        ) : thread === null ? (
          <>
            <DockHeader
              headingId={headingId}
              headingRef={headingRef}
              title="Discussion"
              description={isPrivate ? "Only you" : "Everyone with access"}
              controls={<DiscussionThreadsButton list={list} />}
              onClose={onClose}
              closeLabel="Close the discussion"
            />
            {children}
          </>
        ) : (
          <ThreadSlot home={thread.home} />
        )}
      </DockPanel>
      {isBeside && !hidden ? <DiscussionThreads list={list} /> : null}
    </>,
    host
  )
}
