import { useContext, useId, type ReactNode, type RefObject } from "react"
import { createPortal } from "react-dom"
import { FileTextIcon, XIcon } from "lucide-react"

import { DockPanel } from "@/components/dock/dock-panel"
import { ScrollPane } from "@/components/scroll-pane"
import { Button } from "@/components/ui/button"
import { PanelHostContext } from "@/shell/side-panel"

import {
  ObservationMenu,
  ShareButton,
  type RcaAction,
} from "./observation-menu"
import type { Observation } from "./queries"
import { StateAction, StateLabel } from "./state-control"

export function ObservationPanel({
  observation,
  hidden,
  headingRef,
  onClose,
  onMove,
  moreButtonRef,
  rca,
  footerRef,
  children,
}: {
  observation: Observation
  hidden: boolean
  headingRef: RefObject<HTMLHeadingElement | null>
  onClose: () => void
  onMove: () => void
  moreButtonRef: RefObject<HTMLButtonElement | null>
  rca: RcaAction | null
  footerRef: (node: HTMLDivElement | null) => void
  children: ReactNode
}) {
  const host = useContext(PanelHostContext)
  const headingId = useId()
  if (!host) return null
  return createPortal(
    <DockPanel
      panelKey="observation"
      labelledBy={headingId}
      size={{ kind: "observation", name: "the observation" }}
      stacked="container"
      hidden={hidden}
    >
      <header
        data-slot="dock-header"
        className="flex h-[50px] flex-none items-center gap-2 pr-3 pl-4"
      >
        <FileTextIcon
          aria-hidden="true"
          className="size-4 flex-none text-muted-foreground narrow:hidden"
        />
        <h2
          id={headingId}
          ref={headingRef}
          tabIndex={-1}
          className="text-[15px] font-semibold outline-none narrow:sr-only"
        >
          Observation
        </h2>
        <span className="text-13">
          <StateLabel observation={observation} />
        </span>
        <span className="flex-1" />
        <StateAction observation={observation} />
        <ShareButton observationId={observation.id} />
        <ObservationMenu
          observation={observation}
          onMove={onMove}
          moreButtonRef={moreButtonRef}
          rca={rca}
        />
        <Button
          size="icon-sm"
          className="narrow:size-11"
          aria-label="Hide the observation"
          title="Hide the observation"
          onClick={onClose}
        >
          <XIcon aria-hidden="true" className="size-[15px]" />
        </Button>
      </header>
      <ScrollPane className="flex-1">
        <div className="flex flex-col gap-8 px-4 pt-4 pb-6">{children}</div>
      </ScrollPane>
      <div
        ref={footerRef}
        className="flex-none overflow-hidden empty:hidden narrow:hidden"
      />
    </DockPanel>,
    host
  )
}
