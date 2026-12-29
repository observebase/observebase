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
import { useSidebarStore } from "@/shell/sidebar-store"

import { TracePanel } from "../run-panel/run-panel"
import { threadLineOf } from "./thread-line-element"
import {
  closeThreadList,
  useCoversThreadList,
  useIsThreadListOpen,
} from "./thread-list-store"
import type { ThreadPlace } from "./thread-place"
import type { ThreadPlacement } from "./thread-placement"
import { ThreadView, type PanelToggle } from "./thread-view"

const initialWidth = 400

export function useFoldSidebar(folds: boolean) {
  const setFolded = useSidebarStore((state) => state.setFoldedForPanels)
  useLayoutEffect(() => {
    if (!folds) return
    setFolded(true)
    return () => setFolded(false)
  }, [folds, setFolded])
}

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
  const [traced, setTraced] = useState<{ threadId: string; runId: string }>()
  const tracedRunId =
    trace.beside && traced?.threadId === threadId ? traced.runId : undefined
  useFoldSidebar(
    !hidden &&
      (foldsSidebar || (tracedRunId !== undefined && trace.foldsSidebar))
  )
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
        ...(backLabel === undefined
          ? {}
          : {
              back: {
                label: backLabel,
                onBack: () => {
                  announcePaneOpening()
                  onClose()
                },
              },
            }),
      }
    : card === undefined
      ? {}
      : {
          headingId: card.headingId,
          headingRef: card.headingRef,
          back: { ...card.back, label: backLabel ?? card.back.label },
        }
  return (
    <>
      {beside ? (
        host === null ? null : (
          createPortal(
            <ThreadDock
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
          placement={
            beside || card !== undefined
              ? "pane"
              : at === "phone" && phoneBar
                ? "phone"
                : "centre"
          }
          split={canSwitch ? beside : undefined}
          tracePanel={
            trace.beside
              ? {
                  runId: tracedRunId,
                  onOpen: (runId) => setTraced({ threadId, runId }),
                  onClose: () => setTraced(undefined),
                }
              : undefined
          }
        />,
        home
      )}
      {tracedRunId === undefined || hidden ? null : (
        <TracePanel
          key={tracedRunId}
          runId={tracedRunId}
          onClose={() => setTraced(undefined)}
        />
      )}
    </>
  )
}

function ThreadDock({
  home,
  headingId,
  pane,
  hidden,
}: {
  home: HTMLElement
  headingId: string
  pane: RefObject<HTMLElement | null>
  hidden: boolean
}) {
  return (
    <DockPanel
      ref={pane}
      panelKey="thread"
      labelledBy={headingId}
      size={{ kind: "thread", name: "the thread", initial: initialWidth }}
      stacked="beside"
      hidden={hidden}
    >
      <ThreadSlot home={home} />
    </DockPanel>
  )
}
