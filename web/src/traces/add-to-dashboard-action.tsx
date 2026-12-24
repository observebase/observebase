import { useRef, useState } from "react"
import { LayoutDashboardIcon } from "lucide-react"

import { AddPanelToDashboard } from "@/dashboards/add-panel-to-dashboard"
import type { DataPanel } from "@/spec"

import { ActionButton } from "./action-button"
import { placedPanel } from "./trace-panel"

export function AddToDashboardAction({
  panel,
  size = "sm",
  collapses = false,
}: {
  panel: DataPanel
  size?: "sm" | "default"
  collapses?: boolean
}) {
  const trigger = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)
  const kind = panel.type === "table" ? "table" : "traces"
  return (
    <>
      <ActionButton
        ref={trigger}
        size={size}
        collapses={collapses}
        label="Add to dashboard"
        icon={<LayoutDashboardIcon aria-hidden="true" />}
        onClick={() => setOpen(true)}
      />
      {open ? (
        <AddPanelToDashboard
          idBase={panel.id}
          defaultTitle={panel.title}
          summary={`Add a ${kind} panel from the traces page`}
          panelFor={(slot) => placedPanel(panel, slot)}
          onClose={() => setOpen(false)}
          trigger={trigger}
        />
      ) : null}
    </>
  )
}
