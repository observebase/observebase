import { useRef, useState } from "react"
import { EllipsisIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { useDisabledReason } from "@/components/ui/disabled-reason"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { focusMovedOutOfMenu } from "@/lib/focus"
import type { TextFieldRef } from "@/message-field/text-field"
import { AddToObservationPanel } from "@/observations/add-to-observation-panel"
import { isDataPanel, panelTitle, type Variable } from "@/spec"

import { PanelHoverActions } from "./panel-hover-actions"
import { RemovePanelDialog } from "./panel-layout-actions"
import { leaveFocusToOpenedView, takeFocusAfterClose } from "./panel-menu-focus"
import {
  converses,
  usePanelMenuItems,
  type MenuItem,
  type PanelMenuInput,
} from "./panel-menu-items"

export type { BlockMenuHost, MenuItem } from "./panel-menu-items"

type Props = Omit<PanelMenuInput, "ownerId"> & {
  ownerId?: string | undefined
  composerRef: TextFieldRef
  inToolbar?: boolean | undefined
  observationVariables?: readonly Variable[] | undefined
}

function PanelMenuRow({ item }: { item: MenuItem }) {
  const { props, hint } = useDisabledReason(item.reason ?? null)
  return (
    <DropdownMenuItem
      {...props}
      {...(item.disabled === undefined ? {} : { disabled: item.disabled })}
      {...(item.destructive ? { variant: "destructive" } : {})}
      onClick={() => {
        if (item.opensPopup) leaveFocusToOpenedView()
        item.onSelect()
      }}
    >
      {item.icon}
      {item.reason === undefined ? (
        item.label
      ) : (
        <span className="flex max-w-56 flex-col">
          <span>{item.label}</span>
          <span aria-hidden="true" className="whitespace-normal">
            {hint}
          </span>
        </span>
      )}
      {item.shortcut ? (
        <DropdownMenuShortcut
          aria-hidden="true"
          className="max-sm:hidden pointer-coarse:hidden"
        >
          {item.shortcut}
        </DropdownMenuShortcut>
      ) : null}
    </DropdownMenuItem>
  )
}

export function PanelMenu({
  composerRef,
  inToolbar = false,
  observationVariables,
  ownerId,
  ...given
}: Props) {
  const { panel, layoutActions } = given
  const input = { ...given, ownerId: ownerId ?? panel.id }
  const menuButton = useRef<HTMLButtonElement>(null)
  const [addingToObservation, setAddingToObservation] = useState(false)
  const [removing, setRemoving] = useState(false)
  const items = usePanelMenuItems(input, {
    addToObservation: () => setAddingToObservation(true),
    remove: () => setRemoving(true),
  })
  return (
    <>
      {converses(input) && !inToolbar ? (
        <PanelHoverActions
          panel={panel}
          ownerId={input.ownerId}
          canComment={input.canComment}
          idle={input.idle}
          viewing={input.viewing}
          onCanvas={input.onCanvas}
        />
      ) : null}
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            inToolbar ? (
              <Button
                ref={menuButton}
                size="icon-sm"
                aria-label={`More actions for ${panelTitle(panel)}`}
              />
            ) : (
              <Button
                ref={menuButton}
                variant="ghost"
                className="size-[26px] text-muted-foreground"
                aria-label={`Panel menu: ${panelTitle(panel)}`}
                data-panel-menu={panel.id}
              />
            )
          }
        >
          <EllipsisIcon
            aria-hidden="true"
            className={inToolbar ? "size-4" : "size-3.5"}
          />
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align="end"
          className="min-w-max"
          finalFocus={() => {
            const next = takeFocusAfterClose()
            if (next === "composer") return composerRef.current ?? true
            if (next === "none") return false
            return !focusMovedOutOfMenu(document.activeElement, document.body)
          }}
        >
          {items.map((item) => (
            <PanelMenuRow key={item.id} item={item} />
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      {addingToObservation && isDataPanel(panel) ? (
        <AddToObservationPanel
          panel={panel}
          variables={observationVariables}
          from={input.range.from}
          to={input.range.to}
          trigger={menuButton}
          onClose={() => setAddingToObservation(false)}
        />
      ) : null}
      {removing && layoutActions ? (
        <RemovePanelDialog
          panel={panel}
          actions={layoutActions}
          onClose={() => setRemoving(false)}
        />
      ) : null}
    </>
  )
}
