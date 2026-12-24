import type { ComponentProps } from "react"
import { useStore, type StoreApi } from "zustand"

import { InspectPane, type InspectTarget } from "@/inspect/inspect-pane"

export function PublishedInspectPane({
  store,
  panelId,
  ...pane
}: Omit<ComponentProps<typeof InspectPane>, "target"> & {
  store: StoreApi<InspectTarget | null>
  panelId: string
}) {
  const target = useStore(store)
  return (
    <InspectPane
      {...pane}
      target={target?.panel.id === panelId ? target : null}
    />
  )
}
