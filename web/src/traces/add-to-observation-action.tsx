import { useRef, useState } from "react"
import { NotebookTextIcon } from "lucide-react"

import { AddToObservationPanel } from "@/observations/add-to-observation-panel"
import { useObservationOrigin } from "@/observations/origin"
import type { DataPanel } from "@/spec"

import { ActionButton } from "./action-button"

export function AddToObservationAction({
  panel,
  range,
  size = "sm",
  collapses = false,
}: {
  panel: DataPanel
  range: { from: string; to: string }
  size?: "sm" | "default"
  collapses?: boolean
}) {
  const trigger = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)
  const observation = useObservationOrigin()
  return (
    <>
      <ActionButton
        ref={trigger}
        size={size}
        collapses={collapses}
        label="Add to observation"
        icon={<NotebookTextIcon aria-hidden="true" />}
        onClick={() => setOpen(true)}
      />
      {open ? (
        <AddToObservationPanel
          panel={panel}
          from={range.from}
          to={range.to}
          onClose={() => setOpen(false)}
          trigger={trigger}
          defaultObservationId={observation}
        />
      ) : null}
    </>
  )
}
