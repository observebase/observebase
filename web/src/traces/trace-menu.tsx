import { useRef, useState } from "react"
import { DownloadIcon, LayoutDashboardIcon, LinkIcon } from "lucide-react"

import { MoreActions } from "@/components/more-actions"
import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import { copyLink } from "@/lib/copy-link"
import type { DataPanel } from "@/spec"

import { AddTracePanelToDashboard } from "./add-to-dashboard-action"

export function TraceMenu({
  panel,
  link,
  onDownload,
}: {
  panel: DataPanel
  link: string | null
  onDownload: () => void
}) {
  const trigger = useRef<HTMLButtonElement>(null)
  const [adding, setAdding] = useState(false)
  return (
    <>
      <MoreActions ref={trigger}>
        <DropdownMenuItem onClick={() => setAdding(true)}>
          <LayoutDashboardIcon aria-hidden="true" />
          Add to dashboard
        </DropdownMenuItem>
        {link === null ? null : (
          <DropdownMenuItem onClick={() => void copyLink(link)}>
            <LinkIcon aria-hidden="true" />
            Copy link
          </DropdownMenuItem>
        )}
        <DropdownMenuItem onClick={onDownload}>
          <DownloadIcon aria-hidden="true" />
          Download JSON
        </DropdownMenuItem>
      </MoreActions>
      {adding ? (
        <AddTracePanelToDashboard
          panel={panel}
          trigger={trigger}
          onClose={() => setAdding(false)}
        />
      ) : null}
    </>
  )
}
