import { useEffect, useRef } from "react"
import {
  Columns2Icon,
  Maximize2Icon,
  PanelRightIcon,
  SquareIcon,
} from "lucide-react"

import { keepFocusThroughPaneSwitch } from "@/components/dock/dock-focus"
import { MoreActions } from "@/components/more-actions"
import {
  DropdownMenuItem,
  DropdownMenuLinkItem,
  DropdownMenuShortcut,
} from "@/components/ui/dropdown-menu"

import { bringThreadForward } from "../run-panel/trace-holder"
import { useThreadLayout } from "./thread-layout"
import { PlaceLink, type ThreadPlace } from "./thread-place"

export type PanelToggle = {
  label: string
  shown: boolean
  count?: number
  onToggle: () => void
}

export function PanelItem({ panel }: { panel: PanelToggle }) {
  return (
    <DropdownMenuItem onClick={panel.onToggle}>
      <PanelRightIcon aria-hidden="true" />
      {panel.shown ? "Hide" : "Show"} {panel.label.toLowerCase()}
      {panel.count ? (
        <DropdownMenuShortcut>{panel.count} waiting</DropdownMenuShortcut>
      ) : null}
    </DropdownMenuItem>
  )
}

let switching = false

export function ThreadMenu({
  split,
  place,
  panel,
  size,
}: {
  split: boolean | undefined
  place?: ThreadPlace
  panel?: PanelToggle | undefined
  size: "icon" | "icon-sm"
}) {
  const setLayout = useThreadLayout((state) => state.setLayout)
  const button = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (!switching) return
    switching = false
    button.current?.focus()
  }, [split])
  if (split === undefined && place === undefined && panel === undefined) {
    return null
  }
  return (
    <MoreActions
      label="Thread menu"
      ref={button}
      size={size}
      waiting={panel?.count ?? 0}
    >
      {panel === undefined ? null : <PanelItem panel={panel} />}
      {split === undefined ? null : (
        <DropdownMenuItem
          onClick={() => {
            switching = true
            keepFocusThroughPaneSwitch()
            bringThreadForward()
            setLayout(split ? "same" : "split")
          }}
        >
          {split ? (
            <SquareIcon aria-hidden="true" />
          ) : (
            <Columns2Icon aria-hidden="true" />
          )}
          {split ? "Open in same pane" : "Open in split pane"}
        </DropdownMenuItem>
      )}
      {place === undefined ? null : (
        <DropdownMenuLinkItem render={<PlaceLink place={place} to="expand" />}>
          <Maximize2Icon aria-hidden="true" />
          Open as a page
        </DropdownMenuLinkItem>
      )}
    </MoreActions>
  )
}
