import { Fragment, type ReactNode } from "react"
import {
  BookOpenIcon,
  BracesIcon,
  CopyIcon,
  DownloadIcon,
  MonitorIcon,
  PencilIcon,
  PlusIcon,
  TvIcon,
  TvMinimalPlayIcon,
  Trash2Icon,
} from "lucide-react"

import { MoreActions } from "@/components/more-actions"
import {
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from "@/components/ui/dropdown-menu"
import { docsPageUrl } from "@/lib/docs"
import { PinItem } from "@/pins/pin-item"
import { modChordLabel } from "@/lib/shortcuts"
import type { CursorSync } from "@/panels/shared-cursor"

import { useCloseControls } from "./controls-sheet"
import { cursorSyncOptions, isCursorSync } from "./cursor-sync"
import { HomeDashboardItem } from "./home-dashboard-item"
import { useMovedTools } from "./moved-tools"
import { moreMenuButtonId } from "./pane-openers"
import { ExportItems } from "./print/export-items"

function blockable(label: string, blockedBy: string | null, more = "") {
  return blockedBy === null ? `${label}${more}` : `${label} (${blockedBy})`
}

type Props = {
  dashboardId: string
  annotations: ReactNode | null
  mayEdit: boolean
  mayDelete: boolean
  detailsBlockedBy: string | null
  onAddPanel: (() => void) | null
  onEditJson: () => void
  duplicateBlockedBy: string | null
  deleteBlockedBy: string | null
  exportBlockedBy: string | null
  onEditDetails: () => void
  onDuplicate: (() => void) | null
  onDelete: () => void
  onExport: () => void
  onTvMode: () => void
  onTvModeFolder: (() => void) | null
  cursorSync: CursorSync
  onCursorSyncChange: (mode: CursorSync) => void
}

function Submenu({
  icon,
  label,
  children,
}: {
  icon: ReactNode
  label: string
  children: ReactNode
}) {
  return (
    <DropdownMenuSub>
      <DropdownMenuSubTrigger>
        {icon}
        {label}
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="min-w-max">
        {children}
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  )
}

function ChartHoverItems({
  value,
  onChange,
}: {
  value: CursorSync
  onChange: (mode: CursorSync) => void
}) {
  return (
    <DropdownMenuGroup>
      <DropdownMenuLabel className="flex items-center gap-4">
        Chart hover
        <DropdownMenuShortcut>
          {modChordLabel(navigator.userAgent, "O")}
        </DropdownMenuShortcut>
      </DropdownMenuLabel>
      <DropdownMenuRadioGroup
        value={value}
        onValueChange={(next) => {
          if (isCursorSync(next)) onChange(next)
        }}
      >
        {cursorSyncOptions.map((option) => (
          <DropdownMenuRadioItem
            key={option.value}
            value={option.value}
            closeOnClick
            className="pl-7"
          >
            {option.label}
          </DropdownMenuRadioItem>
        ))}
      </DropdownMenuRadioGroup>
    </DropdownMenuGroup>
  )
}

export function MoreMenu({
  dashboardId,
  annotations,
  mayEdit,
  mayDelete,
  detailsBlockedBy,
  onAddPanel,
  onEditJson,
  duplicateBlockedBy,
  deleteBlockedBy,
  exportBlockedBy,
  onEditDetails,
  onDuplicate,
  onDelete,
  onExport,
  onTvMode,
  onTvModeFolder,
  cursorSync,
  onCursorSyncChange,
}: Props) {
  const closeControls = useCloseControls()
  const moved = useMovedTools()
  const mayAddPanel = mayEdit && onAddPanel !== null
  return (
    <MoreActions id={moreMenuButtonId}>
      {moved.length > 0 ? (
        <>
          {moved.map((tool) => (
            <Fragment key={tool.key}>{tool.item}</Fragment>
          ))}
          <DropdownMenuSeparator />
        </>
      ) : null}
      {mayAddPanel ? (
        <DropdownMenuItem
          disabled={detailsBlockedBy !== null}
          onClick={() => {
            closeControls()
            onAddPanel()
          }}
        >
          <PlusIcon aria-hidden="true" />
          {blockable("Add panel", detailsBlockedBy)}
        </DropdownMenuItem>
      ) : null}
      {annotations}
      {mayAddPanel || annotations !== null ? <DropdownMenuSeparator /> : null}
      {mayEdit ? (
        <DropdownMenuItem
          disabled={detailsBlockedBy !== null}
          onClick={onEditDetails}
        >
          <PencilIcon aria-hidden="true" />
          {blockable("Edit details", detailsBlockedBy)}
        </DropdownMenuItem>
      ) : null}
      {onDuplicate !== null ? (
        <DropdownMenuItem
          disabled={duplicateBlockedBy !== null}
          onClick={onDuplicate}
        >
          <CopyIcon aria-hidden="true" />
          {blockable("Duplicate", duplicateBlockedBy, "...")}
        </DropdownMenuItem>
      ) : null}
      <PinItem dashboardId={dashboardId} />
      <HomeDashboardItem dashboardId={dashboardId} />
      <DropdownMenuSeparator />
      <Submenu icon={<MonitorIcon aria-hidden="true" />} label="Display">
        <DropdownMenuItem onClick={onTvMode}>
          <TvIcon aria-hidden="true" />
          TV mode
          <DropdownMenuShortcut aria-hidden="true">d k</DropdownMenuShortcut>
        </DropdownMenuItem>
        {onTvModeFolder !== null ? (
          <DropdownMenuItem onClick={onTvModeFolder}>
            <TvMinimalPlayIcon aria-hidden="true" />
            TV mode for this folder
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuSeparator />
        <ChartHoverItems value={cursorSync} onChange={onCursorSyncChange} />
      </Submenu>
      <Submenu icon={<DownloadIcon aria-hidden="true" />} label="Export">
        <ExportItems blockedBy={exportBlockedBy} />
      </Submenu>
      <Submenu icon={<BracesIcon aria-hidden="true" />} label="Code">
        {mayEdit ? (
          <DropdownMenuItem
            disabled={detailsBlockedBy !== null}
            onClick={() => {
              closeControls()
              onEditJson()
            }}
          >
            <BracesIcon aria-hidden="true" />
            {blockable("Edit Spec JSON", detailsBlockedBy)}
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuItem onClick={onExport}>
          <DownloadIcon aria-hidden="true" />
          Export spec JSON
        </DropdownMenuItem>
        <DropdownMenuItem
          render={
            <a
              href={docsPageUrl("use/dashboards-as-code")}
              target="_blank"
              rel="noreferrer"
            />
          }
        >
          <BookOpenIcon aria-hidden="true" />
          Dashboards as code
        </DropdownMenuItem>
      </Submenu>
      {mayDelete ? (
        <>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            variant="destructive"
            disabled={deleteBlockedBy !== null}
            onClick={onDelete}
          >
            <Trash2Icon aria-hidden="true" />
            {blockable("Delete dashboard", deleteBlockedBy, "...")}
          </DropdownMenuItem>
        </>
      ) : null}
    </MoreActions>
  )
}
