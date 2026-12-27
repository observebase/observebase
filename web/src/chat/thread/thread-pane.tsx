import {
  useCallback,
  useContext,
  useId,
  useLayoutEffect,
  useRef,
  type ReactNode,
} from "react"
import { createPortal } from "react-dom"

import { useDockFocus } from "@/components/dock/dock-focus"
import { DockPanel } from "@/components/dock/dock-panel"
import { PanelHostContext } from "@/shell/side-panel"
import { useSidebarStore } from "@/shell/sidebar-store"

import { threadLineOf } from "./thread-line-element"
import type { ThreadPlace } from "./thread-place"
import { ThreadView } from "./thread-view"

const initialWidth = 400

function useFoldSidebar(folds: boolean) {
  const setFolded = useSidebarStore((state) => state.setFoldedForPanels)
  useLayoutEffect(() => {
    if (!folds) return
    setFolded(true)
    return () => setFolded(false)
  }, [folds, setFolded])
}

type Props = {
  chatId: string
  threadId: string
  place: ThreadPlace
  parentLabel: string
  foldsSidebar: boolean
  quote?: ReactNode
  onClose: () => void
}

export function ThreadPane(props: Props) {
  const host = useContext(PanelHostContext)
  useFoldSidebar(props.foldsSidebar)
  return host === null
    ? null
    : createPortal(<ThreadDock key={props.threadId} {...props} />, host)
}

function ThreadDock({
  chatId,
  threadId,
  place,
  parentLabel,
  quote,
  onClose,
}: Props) {
  const headingId = useId()
  const heading = useRef<HTMLHeadingElement>(null)
  const pane = useRef<HTMLElement>(null)
  const line = useCallback(() => threadLineOf(threadId), [threadId])
  const { close } = useDockFocus({ pane, heading, opener: line, onClose })
  return (
    <DockPanel
      ref={pane}
      panelKey="thread"
      labelledBy={headingId}
      size={{ kind: "thread", name: "the thread", initial: initialWidth }}
      stacked="beside"
    >
      <ThreadView
        chatId={chatId}
        threadId={threadId}
        placement="pane"
        place={place}
        parentLabel={parentLabel}
        headingId={headingId}
        headingRef={heading}
        quote={quote}
        onClose={close}
      />
    </DockPanel>
  )
}
