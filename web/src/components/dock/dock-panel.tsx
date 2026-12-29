import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
} from "react"

import { useViewportWidth } from "@/activity/activity-store"
import { closeInboxIfOpen, useInboxPanelOpen } from "@/inbox/inbox-panel-store"
import { cn } from "@/lib/utils"

import { isNarrow } from "./card-width"
import { panelLeft, panelShown } from "./open-panels"
import type { PanelSize } from "./panel-width"
import { ResizeHandle } from "./resize-handle"
import { useDockRoom } from "./use-dock-room"

type DockStacking = boolean | "container" | "sheet" | "beside" | "screen"

type Props = {
  panelKey: string
  labelledBy: string
  id?: string
  size: PanelSize
  stacked: DockStacking
  hidden?: boolean | undefined
  isInbox?: boolean
  isConversation?: boolean
  onKeyDown?: (event: KeyboardEvent<HTMLElement>) => void
  ref?: Ref<HTMLElement>
  children: ReactNode
}

const frameClass =
  "relative flex min-h-0 min-w-0 flex-col bg-background ease-panel motion-safe:animate-in motion-safe:animation-duration-(--duration-panel) motion-safe:fade-in-0"

const modeClass = {
  screen: "fixed inset-0 z-40",
  sheet:
    "motion-safe:slide-in-from-bottom-2 fixed inset-x-0 bottom-0 z-40 h-[85svh] rounded-t-card border-t data-[peek]:h-14 data-[peek]:overflow-hidden data-[peek]:[&>:not([data-slot^=dock])]:invisible",
  stacked:
    "motion-safe:slide-in-from-right-2 h-[70svh] w-full flex-none border-t",
  docked:
    "motion-safe:slide-in-from-right-2 max-h-full max-w-full flex-[0_0_var(--dock-w)] border-l",
  beside:
    "motion-safe:slide-in-from-right-2 order-3 max-h-full flex-[0_0_min(var(--dock-w),calc(100cqw_-_560px_-_var(--dock-others)))] border-l",
  container:
    "motion-safe:slide-in-from-right-2 max-h-full max-w-full flex-[0_0_min(var(--dock-w),calc(100cqw_-_560px_-_var(--dock-others)))] border-l @max-[1000px]:max-h-none @max-[1000px]:flex-[1_1_100%] @max-[1000px]:border-t @max-[1000px]:border-l-0",
}

const conversationOrder = "order-2"
const traceOrder = "order-5"
const besideMainChatOrder =
  "order-4 [body:has(aside[data-conversation]:not([hidden]))_&]:order-1"

function dockMode(stacked: DockStacking, narrow: boolean) {
  if (stacked === "screen") return "screen"
  if (narrow || stacked === "sheet") return "sheet"
  if (stacked === "container" || stacked === "beside") return stacked
  return stacked ? "stacked" : "docked"
}

function frameLook(
  mode: keyof typeof modeClass,
  peek: boolean,
  isConversation: boolean,
  isTrace: boolean
) {
  return {
    "data-sheet": mode === "sheet" ? "" : undefined,
    "data-peek": mode === "sheet" && peek ? "" : undefined,
    "data-conversation": isConversation ? "" : undefined,
    "data-drops": mode === "container" ? "" : undefined,
    className: cn(
      "group/dock",
      frameClass,
      modeClass[mode],
      isConversation
        ? conversationOrder
        : mode === "container" && besideMainChatOrder,
      isTrace && traceOrder
    ),
  }
}

function useInboxClosesFor(panelKey: string, shown: boolean) {
  const unmounting = useRef(false)
  useEffect(() => {
    unmounting.current = false
    return () => {
      unmounting.current = true
    }
  }, [])
  useEffect(() => {
    if (!shown) return
    if (panelShown(panelKey)) closeInboxIfOpen()
    return () => panelLeft(panelKey, unmounting.current)
  }, [shown, panelKey])
}

function SheetGrab({
  peek,
  onToggle,
}: {
  peek: boolean
  onToggle: () => void
}) {
  return (
    <button
      type="button"
      data-slot="dock-grab"
      aria-label={peek ? "Expand panel" : "Collapse panel"}
      onClick={onToggle}
      className="grid h-5 w-full flex-none cursor-pointer place-items-center rounded-t-card outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
    >
      <span
        aria-hidden="true"
        className="h-1 w-9 rounded-sm bg-muted-foreground/45"
      />
    </button>
  )
}

export function DockPanel({
  panelKey,
  labelledBy,
  id,
  size,
  stacked,
  hidden,
  isInbox = false,
  isConversation = false,
  onKeyDown,
  ref,
  children,
}: Props) {
  const yieldsToInbox = useInboxPanelOpen() && !isInbox
  useInboxClosesFor(panelKey, !hidden && !isInbox)
  const [frame, setFrame] = useState<HTMLElement | null>(null)
  const attach = useCallback(
    (node: HTMLElement | null) => {
      setFrame(node)
      if (typeof ref === "function") ref(node)
      else if (ref) ref.current = node
    },
    [ref]
  )
  const viewport = useViewportWidth()
  const [peek, setPeek] = useState(false)
  const mode = dockMode(stacked, isNarrow(viewport))
  const resizable =
    mode === "docked" || mode === "container" || mode === "beside"

  const { width, bounds, others, resize, storageKey } = useDockRoom({
    frame,
    size,
    viewport,
    besideDashboard: stacked === "container" || stacked === "beside",
    claimsRoom: resizable && !hidden && !yieldsToInbox,
  })

  return (
    <aside
      ref={attach}
      id={id}
      hidden={hidden || yieldsToInbox}
      aria-labelledby={labelledBy}
      onKeyDown={onKeyDown}
      {...frameLook(mode, peek, isConversation, size.kind === "run")}
      style={{ "--dock-w": `${width}px`, "--dock-others": `${others}px` }}
    >
      {mode === "sheet" ? (
        <SheetGrab
          peek={peek}
          onToggle={() => setPeek((current) => !current)}
        />
      ) : null}
      {resizable ? (
        <ResizeHandle
          width={width}
          bounds={bounds}
          onChange={resize}
          storageKey={storageKey}
          label={`Resize ${size.name}`}
          className={mode === "container" ? "@max-[1000px]:hidden" : undefined}
        />
      ) : null}
      {children}
    </aside>
  )
}
