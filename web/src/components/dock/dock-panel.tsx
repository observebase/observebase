import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
} from "react"

import { useViewportWidth } from "@/activity/activity-store"
import { closeInboxIfOpen, useInboxPanelOpen } from "@/inbox/inbox-panel-store"
import { cn } from "@/lib/utils"

import { clampWidth, isNarrow } from "./card-width"
import { panelLeft, panelShown } from "./open-panels"
import {
  claimRoom,
  claimRoomFirst,
  mostWidth,
  releaseRoom,
  sharedWidths,
  useRoomClaims,
} from "./panel-room"
import {
  dashboardColumnMin,
  sizeBounds,
  useAreaWidth,
  usePanelWidth,
  type PanelSize,
} from "./panel-width"
import { ResizeHandle } from "./resize-handle"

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
  const shown = !hidden && !isInbox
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
  const narrow = isNarrow(viewport)
  const [peek, setPeek] = useState(false)
  const mode =
    stacked === "screen"
      ? "screen"
      : narrow || stacked === "sheet"
        ? "sheet"
        : stacked === "container" || stacked === "beside"
          ? stacked
          : stacked
            ? "stacked"
            : "docked"
  const resizable =
    mode === "docked" || mode === "container" || mode === "beside"

  const roomId = useId()
  const area = useAreaWidth(frame)
  const claims = useRoomClaims()
  const claimsRoom = resizable && !hidden && !yieldsToInbox
  const sharesRoom = claimsRoom && claims.some(({ id }) => id !== roomId)
  const alone = sizeBounds(
    size,
    area,
    stacked === "container" || stacked === "beside" ? dashboardColumnMin : 0
  )
  const bounds = sharesRoom
    ? {
        ...alone,
        max: Math.max(
          alone.min,
          Math.min(alone.max, mostWidth(area, claims, roomId))
        ),
      }
    : alone
  const remembered = usePanelWidth(size.kind, bounds)
  const wanted = clampWidth(remembered.width, bounds, viewport)
  const widths = sharedWidths(area, claims)
  const width = sharesRoom ? (widths.get(roomId) ?? wanted) : wanted
  const others = sharesRoom
    ? [...widths].reduce(
        (total, [id, other]) => (id === roomId ? total : total + other),
        0
      )
    : 0
  useLayoutEffect(() => {
    if (claimsRoom)
      claimRoom({ id: roomId, min: bounds.min, wanted, kind: size.kind })
  }, [claimsRoom, roomId, bounds.min, wanted, size.kind])
  useLayoutEffect(() => {
    if (!claimsRoom) return
    return () => releaseRoom(roomId)
  }, [claimsRoom, roomId])

  return (
    <aside
      ref={attach}
      id={id}
      hidden={hidden || yieldsToInbox}
      aria-labelledby={labelledBy}
      onKeyDown={onKeyDown}
      data-sheet={mode === "sheet" ? "" : undefined}
      data-peek={mode === "sheet" && peek ? "" : undefined}
      data-conversation={isConversation ? "" : undefined}
      data-drops={mode === "container" ? "" : undefined}
      style={{ "--dock-w": `${width}px`, "--dock-others": `${others}px` }}
      className={cn(
        "group/dock",
        frameClass,
        modeClass[mode],
        isConversation
          ? conversationOrder
          : mode === "container" && besideMainChatOrder,
        size.kind === "run" && traceOrder
      )}
    >
      {mode === "sheet" ? (
        <button
          type="button"
          data-slot="dock-grab"
          aria-label={peek ? "Expand panel" : "Collapse panel"}
          onClick={() => setPeek((current) => !current)}
          className="grid h-5 w-full flex-none cursor-pointer place-items-center rounded-t-card outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
        >
          <span
            aria-hidden="true"
            className="h-1 w-9 rounded-sm bg-muted-foreground/45"
          />
        </button>
      ) : null}
      {resizable ? (
        <ResizeHandle
          width={width}
          bounds={bounds}
          onChange={(next) => {
            claimRoomFirst(roomId)
            remembered.setWidth(next)
          }}
          storageKey={remembered.storageKey}
          label={`Resize ${size.name}`}
          className={mode === "container" ? "@max-[1000px]:hidden" : undefined}
        />
      ) : null}
      {children}
    </aside>
  )
}
