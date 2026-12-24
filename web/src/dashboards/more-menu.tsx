import { Fragment, type ReactNode } from "react"
import {
  BookOpenIcon,
  BracesIcon,
  CopyIcon,
  DownloadIcon,
  EllipsisIcon,
  PencilIcon,
  PlusIcon,
  TvIcon,
  TvMinimalPlayIcon,
  Trash2Icon,
} from "lucide-react"

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { docsPageUrl } from "@/lib/docs"
import { pendingPaneHeading } from "@/components/dock/dock-focus"
import { focusMovedOutOfMenu } from "@/lib/focus"
import { modChordLabel } from "@/lib/shortcuts"
import type { CursorSync } from "@/panels/shared-cursor"

import { useCloseControls } from "./controls-sheet"
import { cursorSyncOptions, isCursorSync } from "./cursor-sync"
import { HomeDashboardItem } from "./home-dashboard-item"
import { useMovedTools } from "./moved-tools"
import { moreMenuButtonId } from "./pane-openers"
import { ExportItems } from "./print/export-items"

function moreLabel(menu: {
  moved: readonly string[]
  annotations: readonly string[]
  mayEdit: boolean
  mayDelete: boolean
  canAddPanel: boolean
  canDuplicate: boolean
  folderTv: boolean
}): string {
  const items = [
    ...menu.moved,
    ...menu.annotations,
    menu.mayEdit ? "edit details" : null,
    menu.mayEdit && menu.canAddPanel ? "add panel" : null,
    menu.mayEdit ? "edit Spec JSON" : null,
    "open on sign-in",
    "export",
    "dashboards as code",
    "print",
    "image",
    menu.canDuplicate ? "duplicate" : null,
    "TV mode",
    menu.folderTv ? "TV mode for this folder" : null,
    "chart hover",
    menu.mayDelete ? "delete" : null,
  ]
  return `More: ${items.filter((item) => item !== null).join(", ")}`
}

export type AnnotationItems = { items: ReactNode; names: readonly string[] }

type Props = {
  dashboardId: string
  annotations: AnnotationItems | null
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
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        id={moreMenuButtonId}
        render={
          <button
            type="button"
            aria-label={moreLabel({
              moved: moved.map((tool) => tool.name),
              annotations: annotations?.names ?? [],
              mayEdit,
              mayDelete,
              canAddPanel: onAddPanel !== null,
              canDuplicate: onDuplicate !== null,
              folderTv: onTvModeFolder !== null,
            })}
            className="grid size-8 place-items-center rounded-control outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring aria-expanded:bg-muted"
          />
        }
      >
        <EllipsisIcon aria-hidden="true" className="size-4" strokeWidth={2.4} />
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        className="min-w-max"
        finalFocus={() =>
          pendingPaneHeading() ??
          !focusMovedOutOfMenu(document.activeElement, document.body)
        }
      >
        {moved.length > 0 ? (
          <>
            <DropdownMenuGroup>
              {moved.map((tool) => (
                <Fragment key={tool.key}>{tool.item}</Fragment>
              ))}
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
          </>
        ) : null}
        {annotations === null ? null : (
          <>
            <DropdownMenuGroup>{annotations.items}</DropdownMenuGroup>
            <DropdownMenuSeparator />
          </>
        )}
        {mayEdit ? (
          <DropdownMenuItem
            disabled={detailsBlockedBy !== null}
            onClick={onEditDetails}
          >
            <PencilIcon aria-hidden="true" />
            {detailsBlockedBy === null
              ? "Edit details"
              : `Edit details (${detailsBlockedBy})`}
          </DropdownMenuItem>
        ) : null}
        {mayEdit && onAddPanel !== null ? (
          <DropdownMenuItem
            disabled={detailsBlockedBy !== null}
            onClick={() => {
              closeControls()
              onAddPanel()
            }}
          >
            <PlusIcon aria-hidden="true" />
            {detailsBlockedBy === null
              ? "Add panel"
              : `Add panel (${detailsBlockedBy})`}
          </DropdownMenuItem>
        ) : null}
        {mayEdit ? (
          <DropdownMenuItem
            disabled={detailsBlockedBy !== null}
            onClick={() => {
              closeControls()
              onEditJson()
            }}
          >
            <BracesIcon aria-hidden="true" />
            {detailsBlockedBy === null
              ? "Edit Spec JSON"
              : `Edit Spec JSON (${detailsBlockedBy})`}
          </DropdownMenuItem>
        ) : null}
        <HomeDashboardItem dashboardId={dashboardId} />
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
        <ExportItems blockedBy={exportBlockedBy} />
        {onDuplicate !== null ? (
          <DropdownMenuItem
            disabled={duplicateBlockedBy !== null}
            onClick={onDuplicate}
          >
            <CopyIcon aria-hidden="true" />
            {duplicateBlockedBy === null
              ? "Duplicate..."
              : `Duplicate (${duplicateBlockedBy})`}
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuSeparator />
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
        <DropdownMenuGroup>
          <DropdownMenuLabel className="flex items-center gap-4">
            Chart hover
            <DropdownMenuShortcut>
              {modChordLabel(navigator.userAgent, "O")}
            </DropdownMenuShortcut>
          </DropdownMenuLabel>
          <DropdownMenuRadioGroup
            value={cursorSync}
            onValueChange={(value) => {
              if (isCursorSync(value)) onCursorSyncChange(value)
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
        {mayDelete ? (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              variant="destructive"
              disabled={deleteBlockedBy !== null}
              onClick={onDelete}
            >
              <Trash2Icon aria-hidden="true" />
              {deleteBlockedBy === null
                ? "Delete dashboard..."
                : `Delete dashboard (${deleteBlockedBy})`}
            </DropdownMenuItem>
          </>
        ) : null}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
