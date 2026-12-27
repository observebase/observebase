import {
  useContext,
  useId,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react"
import { createPortal } from "react-dom"

import { ThreadView } from "@/chat/thread/thread-view"
import { plainTitle } from "@/comments/plain-title"
import { DockHeader } from "@/components/dock/dock-header"
import { DockPanel } from "@/components/dock/dock-panel"
import { PanelHostContext } from "@/shell/side-panel"

import type { Observation } from "./queries"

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
  headingRef,
  onClose,
  children,
}: {
  isPrivate: boolean
  hidden: boolean
  headingRef: RefObject<HTMLHeadingElement | null>
  onClose: () => void
  children: ReactNode
}) {
  const host = useContext(PanelHostContext)
  const headingId = useId()
  if (host === null) return null
  return createPortal(
    <DockPanel
      panelKey="observation-discussion"
      labelledBy={headingId}
      size={{
        kind: "observation-discussion",
        name: "the discussion",
        initial: discussionWidth,
      }}
      stacked="container"
      hidden={hidden}
      onKeyDown={closeOnEscape(onClose)}
    >
      <DockHeader
        headingId={headingId}
        headingRef={headingRef}
        title="Discussion"
        description={isPrivate ? "Only you" : "Everyone with access"}
        onClose={onClose}
        closeLabel="Close the discussion"
      />
      {children}
    </DockPanel>,
    host
  )
}

export function ThreadPanel({
  chatId,
  threadId,
  observation,
  hidden,
  quote,
  onClose,
}: {
  chatId: string
  threadId: string
  observation: Observation
  hidden: boolean
  quote: ReactNode
  onClose: () => void
}) {
  const host = useContext(PanelHostContext)
  const headingId = useId()
  if (host === null) return null
  return createPortal(
    <DockPanel
      panelKey="observation-thread"
      labelledBy={headingId}
      size={{
        kind: "observation-discussion",
        name: "the thread",
        initial: discussionWidth,
      }}
      stacked="container"
      hidden={hidden}
      onKeyDown={closeOnEscape(onClose)}
    >
      <ThreadView
        chatId={chatId}
        threadId={threadId}
        placement="pane"
        place={{ kind: "observation", observationId: observation.id }}
        parentLabel={plainTitle(observation.title)}
        headingId={headingId}
        quote={quote}
        onClose={onClose}
      />
    </DockPanel>,
    host
  )
}
