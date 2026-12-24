import { useContext, useId, type KeyboardEvent } from "react"
import { createPortal } from "react-dom"
import { useNavigate } from "@tanstack/react-router"

import { DockPanel } from "@/components/dock/dock-panel"
import { chatLink } from "@/lib/links"
import { PanelHostContext } from "@/shell/side-panel"

import { ThreadView } from "./thread-view"

export function ThreadPane({
  chatId,
  threadId,
  chatTitle,
}: {
  chatId: string
  threadId: string
  chatTitle: string
}) {
  const host = useContext(PanelHostContext)
  const headingId = useId()
  const navigate = useNavigate()
  if (!host) return null
  const close = () => void navigate(chatLink(chatId))
  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    if (event.key === "Escape") close()
  }
  return createPortal(
    <DockPanel
      panelKey="thread"
      labelledBy={headingId}
      onKeyDown={onKeyDown}
      size={{ kind: "thread", name: "the thread" }}
      stacked="container"
    >
      <ThreadView
        chatId={chatId}
        threadId={threadId}
        placement="pane"
        place={{ kind: "chat", chatId, threadId }}
        parentLabel={chatTitle}
        headingId={headingId}
        onClose={close}
      />
    </DockPanel>,
    host
  )
}
