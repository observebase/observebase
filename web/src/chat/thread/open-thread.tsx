import {
  useCallback,
  useContext,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type Ref,
  type RefObject,
} from "react"
import { createPortal } from "react-dom"

import { announcePaneOpening, useDockFocus } from "@/components/dock/dock-focus"
import { DockPanel } from "@/components/dock/dock-panel"
import type { ObservebaseRequest } from "@/observebase/queries"
import { PanelHostContext } from "@/shell/side-panel"

import { useThreadBehindTrace } from "../run-panel/trace-holder"
import { useTracePanel } from "../run-panel/use-trace-panel"
import { threadLineOf } from "./thread-line-element"
import {
  closeThreadList,
  useCoversThreadList,
  useIsThreadListOpen,
} from "./thread-list-store"
import type { ThreadPlace } from "./thread-place"
import type { ThreadPlacement } from "./thread-placement"
import type { PanelToggle } from "./thread-menu"
import { ThreadView } from "./thread-view"

const initialWidth = 400

export function useThreadHome(): HTMLElement {
  const [home] = useState(() => {
    const element = document.createElement("div")
    element.className = "contents"
    return element
  })
  return home
}

export function ThreadSlot({ home }: { home: HTMLElement }) {
  const slot = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    slot.current?.append(home)
    return () => home.remove()
  }, [home])
  return <div ref={slot} className="contents" />
}

type Props = {
  chatId: string
  threadId: string
  place: ThreadPlace
  placement: ThreadPlacement
  parentLabel: string
  quote?: ReactNode
  panel?: PanelToggle | undefined
  wake?: ((request: ObservebaseRequest | undefined) => ReactNode) | undefined
  ask?: ((runId: string) => ReactNode) | undefined
  phoneBar?: boolean
  hidden?: boolean
  card?: {
    home: HTMLElement
    back: { label: string; onBack: () => void }
    headingId: string
    headingRef: Ref<HTMLHeadingElement>
  }
  onClose: () => void
}

function dockBack(label: string | undefined, onClose: () => void) {
  if (label === undefined) return {}
  return {
    back: {
      label,
      onBack: () => {
        announcePaneOpening()
        onClose()
      },
    },
  }
}

function cardHeader(card: Props["card"], backLabel: string | undefined) {
  if (card === undefined) return {}
  return {
    headingId: card.headingId,
    headingRef: card.headingRef,
    back: { ...card.back, label: backLabel ?? card.back.label },
  }
}

function placeOnPage(at: ThreadPlacement["at"], phoneBar: boolean) {
  if (at === "beside") return "pane"
  return at === "phone" && phoneBar ? "phone" : "centre"
}

export function OpenThread({
  placement: { at, foldsSidebar, canSwitch, trace },
  phoneBar = false,
  hidden = false,
  card,
  onClose,
  ...view
}: Props) {
  const { threadId } = view
  const host = useContext(PanelHostContext)
  const ownHome = useThreadHome()
  const home = card?.home ?? ownHome
  const dockHeadingId = useId()
  const dockHeading = useRef<HTMLHeadingElement>(null)
  const pane = useRef<HTMLElement>(null)
  const beside = at === "beside"
  const listed = useIsThreadListOpen()
  useCoversThreadList(onClose)
  const backLabel = listed ? "Back to threads" : undefined
  const { openTrace, tracePanel } = useTracePanel(trace, threadId, {
    foldsSidebar,
    hidden,
  })
  const line = useCallback(() => threadLineOf(threadId), [threadId])
  const { close } = useDockFocus({
    pane,
    heading: dockHeading,
    opener: line,
    onClose: useCallback(() => {
      closeThreadList()
      onClose()
    }, [onClose]),
    active: beside && !hidden,
    modeKey: threadId,
  })
  const header = beside
    ? {
        headingId: dockHeadingId,
        headingRef: dockHeading,
        onClose: close,
        ...dockBack(backLabel, onClose),
      }
    : cardHeader(card, backLabel)
  return (
    <>
      {beside ? (
        host === null ? null : (
          createPortal(
            <ThreadDock
              threadId={threadId}
              home={home}
              headingId={dockHeadingId}
              pane={pane}
              hidden={hidden}
            />,
            host
          )
        )
      ) : card === undefined ? (
        <ThreadSlot home={home} />
      ) : null}
      {createPortal(
        <ThreadView
          key={threadId}
          {...view}
          {...header}
          backLabel={backLabel}
          placement={card === undefined ? placeOnPage(at, phoneBar) : "pane"}
          split={canSwitch ? beside : undefined}
          onOpenTrace={openTrace}
        />,
        home
      )}
      {tracePanel}
    </>
  )
}

function ThreadDock({
  threadId,
  home,
  headingId,
  pane,
  hidden,
}: {
  threadId: string
  home: HTMLElement
  headingId: string
  pane: RefObject<HTMLElement | null>
  hidden: boolean
}) {
  const behindTrace = useThreadBehindTrace(threadId)
  return (
    <DockPanel
      ref={pane}
      panelKey="thread"
      labelledBy={headingId}
      size={{ kind: "thread", name: "the thread", initial: initialWidth }}
      stacked="beside"
      hidden={hidden || behindTrace}
    >
      <ThreadSlot home={home} />
    </DockPanel>
  )
}
