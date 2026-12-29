import { useRef, useState, type RefObject } from "react"
import { LayoutDashboardIcon } from "lucide-react"

import { AddPanelToDashboard } from "@/dashboards/add-panel-to-dashboard"
import type { DataPanel } from "@/spec"

import { ActionButton } from "./action-button"
import { placedPanel } from "./trace-panel"

export function AddTracePanelToDashboard({
  panel,
  trigger,
  onClose,
}: {
  panel: DataPanel
  trigger: RefObject<HTMLButtonElement | null>
  onClose: () => void
}) {
  const kind = panel.type === "table" ? "table" : "traces"
  return (
    <AddPanelToDashboard
      idBase={panel.id}
      defaultTitle={panel.title}
      summary={`Add a ${kind} panel from the traces page`}
      panelFor={(slot) => placedPanel(panel, slot)}
      onClose={onClose}
      trigger={trigger}
    />
  )
}

export function AddToDashboardAction({ panel }: { panel: DataPanel }) {
  const trigger = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)
  return (
    <>
      <ActionButton
        ref={trigger}
        size="sm"
        label="Add to dashboard"
        icon={<LayoutDashboardIcon aria-hidden="true" />}
        onClick={() => setOpen(true)}
      />
      {open ? (
        <AddTracePanelToDashboard
          panel={panel}
          trigger={trigger}
          onClose={() => setOpen(false)}
        />
      ) : null}
    </>
  )
}
