import {
  createContext,
  useContext,
  useEffect,
  useId,
  useRef,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react"
import { createPortal } from "react-dom"

import { DockHeader, type PanelSource } from "@/components/dock/dock-header"
import { DockPanel } from "@/components/dock/dock-panel"
import { rightPanelWidth } from "@/components/dock/panel-width"
import { cn } from "@/lib/utils"

export const PanelHostContext = createContext<HTMLElement | null>(null)

type Props = {
  title: string
  source?: PanelSource
  panelKey?: string
  kind?: string
  initialWidth?: number
  description?: string | undefined
  controls?: ReactNode
  onClose?: () => void
  takesFocus?: boolean
  closeDisabled?: boolean
  hidden?: boolean
  footer?: ReactNode
  initialFocus?: RefObject<HTMLElement | null>
  trigger?: RefObject<HTMLElement | null> | undefined
  titleRef?: RefObject<HTMLHeadingElement | null>
  headless?: boolean
  stacked?: "container" | "beside" | "screen"
  isConversation?: boolean
  children: ReactNode
}

export function SidePanel(props: Props) {
  const host = useContext(PanelHostContext)
  if (!host) return null
  return createPortal(<PanelCard {...props} />, host)
}

function PanelCard({
  title,
  source,
  panelKey,
  kind = "side-panel",
  initialWidth = rightPanelWidth,
  description,
  controls,
  onClose,
  takesFocus = true,
  closeDisabled = false,
  hidden,
  footer,
  initialFocus,
  trigger,
  titleRef: titleRefProp,
  headless = false,
  stacked = "container",
  isConversation = false,
  children,
}: Props) {
  const titleId = useId()
  const asideRef = useRef<HTMLElement>(null)
  const ownTitleRef = useRef<HTMLHeadingElement>(null)
  const titleRef = titleRefProp ?? ownTitleRef

  useEffect(() => {
    if (!takesFocus) return
    const previous = document.activeElement
    const triggerElement = trigger?.current
    ;(initialFocus?.current ?? titleRef.current)?.focus()
    return () => {
      const active = document.activeElement
      if (
        active instanceof HTMLElement &&
        active !== document.body &&
        active.isConnected
      ) {
        return
      }
      const target =
        previous instanceof HTMLElement &&
        previous !== document.body &&
        previous.isConnected
          ? previous
          : triggerElement
      target?.focus()
    }
  }, [initialFocus, trigger, titleRef, takesFocus])

  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.key !== "Escape" || closeDisabled || !onClose) return
    if (!(event.target instanceof Node)) return
    if (!asideRef.current?.contains(event.target)) return
    onClose()
  }

  return (
    <DockPanel
      panelKey={panelKey ?? `side-panel:${title}`}
      ref={asideRef}
      hidden={hidden}
      labelledBy={titleId}
      onKeyDown={onKeyDown}
      size={{ kind, name: title, initial: initialWidth }}
      stacked={stacked}
      isConversation={isConversation}
    >
      {headless ? (
        <div className="sr-only">
          <h2 id={titleId} ref={titleRef} tabIndex={-1}>
            {title}
          </h2>
          {description ? <p>{description}</p> : null}
        </div>
      ) : (
        <DockHeader
          headingId={titleId}
          headingRef={titleRef}
          title={title}
          source={source}
          description={description}
          controls={controls}
          onClose={onClose}
          closeLabel="Close"
          closeDisabled={closeDisabled}
        />
      )}
      <div
        className={cn(
          "relative flex min-h-0 flex-1 flex-col gap-4 overflow-auto p-4",
          headless && "pt-0"
        )}
      >
        {children}
      </div>
      {footer ? (
        <div className="flex flex-none flex-wrap items-center justify-end gap-2 border-t px-4 pt-3 pb-3.5">
          {footer}
        </div>
      ) : null}
    </DockPanel>
  )
}
