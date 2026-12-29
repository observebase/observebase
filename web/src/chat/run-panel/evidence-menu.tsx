import { useRef, useState } from "react"
import {
  CopyIcon,
  EllipsisIcon,
  LayoutDashboardIcon,
  NotebookTextIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { AddPanelToDashboard } from "@/dashboards/add-panel-to-dashboard"
import { writeClipboard } from "@/lib/clipboard"
import { AddToObservationPanel } from "@/observations/add-to-observation-panel"
import type { EvidenceItem } from "@/runs/claims-model"
import { firstQueryText, slotPanel } from "@/runs/evidence-model"
import type { DataPanel } from "@/spec"

async function copyQuery(text: string) {
  try {
    await writeClipboard(navigator.clipboard, text)
    toast.success("Copied the query")
  } catch {
    toast.error("Could not copy the query")
  }
}

export function EvidenceMenu({
  item,
  panel,
  observationId,
}: {
  item: EvidenceItem
  panel: DataPanel
  observationId: string | null
}) {
  const trigger = useRef<HTMLButtonElement>(null)
  const [adding, setAdding] = useState<"dashboard" | "observation" | null>(null)
  const query = firstQueryText(panel)
  const close = () => setAdding(null)
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              ref={trigger}
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={`Evidence actions: ${item.label} ${item.title}`}
              className="relative text-muted-foreground after:absolute after:-inset-1 narrow:after:-inset-2.5"
            />
          }
        >
          <EllipsisIcon aria-hidden="true" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-max">
          <DropdownMenuItem onClick={() => setAdding("dashboard")}>
            <LayoutDashboardIcon aria-hidden="true" />
            Add to dashboard
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => setAdding("observation")}>
            <NotebookTextIcon aria-hidden="true" />
            Add to observation
          </DropdownMenuItem>
          {query === null ? null : (
            <DropdownMenuItem onClick={() => void copyQuery(query)}>
              <CopyIcon aria-hidden="true" />
              Copy query
            </DropdownMenuItem>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      {adding === "dashboard" ? (
        <AddPanelToDashboard
          idBase="evidence"
          defaultTitle={item.title}
          summary="Add a panel from the evidence of an answer"
          panelFor={(slot) => slotPanel(panel, slot)}
          onClose={close}
          trigger={trigger}
        />
      ) : adding === "observation" ? (
        <AddToObservationPanel
          panel={slotPanel(panel, { id: "evidence", y: 0, title: item.title })}
          from={item.from}
          to={item.to}
          defaultObservationId={observationId ?? undefined}
          onClose={close}
          trigger={trigger}
        />
      ) : null}
    </>
  )
}
