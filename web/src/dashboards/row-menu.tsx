import { Fragment, useEffect, useRef, useState, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { EllipsisIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { NewFolderDialog } from "@/folders/new-folder-dialog"
import { moveChoices, moveLabel } from "@/folders/move-targets"
import { foldersQuery } from "@/folders/queries"
import { roleAtLeast } from "@/lib/roles"

import type { DashboardSummary } from "./dashboard-columns"
import { DeleteDashboardDialog } from "./delete-dashboard-dialog"
import { neighbourAfterDelete } from "./delete-dashboard"
import { toastDashboardDeleted } from "./deleted-toast"
import { duplicateTargets } from "./duplicate"
import { DuplicateDashboardDialog } from "./duplicate-dashboard-dialog"
import { useMoveDashboard } from "./queries"

type Target = { id: string; title: string }

function gridOf(trigger: HTMLElement | null): ParentNode {
  return trigger?.closest('[role="grid"]') ?? document
}

function listedDashboardIds(grid: ParentNode): string[] {
  return Array.from(grid.querySelectorAll<HTMLElement>('[role="row"][row-id]'))
    .filter((row) => !row.getAttribute("row-id")?.includes(":"))
    .sort(
      (a, b) =>
        Number(a.getAttribute("row-index")) -
        Number(b.getAttribute("row-index"))
    )
    .map((row) => row.getAttribute("row-id") ?? "")
}

function focusNeighbour(neighbour: string | null, grid: ParentNode) {
  const target =
    neighbour === null
      ? document.querySelector<HTMLElement>("main h1")
      : grid.querySelector<HTMLElement>(`[role="row"][row-id="${neighbour}"] a`)
  if (target === null) return
  if (neighbour === null && !target.hasAttribute("tabindex")) {
    target.tabIndex = -1
  }
  target.focus()
}

function useRowFocus(dashboardId: string, folderId: string) {
  const trigger = useRef<HTMLButtonElement>(null)
  const refocus = useRef(false)
  const neighbour = useRef<string | null>(null)
  const grid = useRef<ParentNode>(document)

  useEffect(() => {
    if (!refocus.current) return
    refocus.current = false
    trigger.current?.focus()
  }, [folderId])

  useEffect(
    () => () => {
      const active = document.activeElement
      if (refocus.current && (active === null || active === document.body)) {
        focusNeighbour(neighbour.current, grid.current)
      }
    },
    []
  )

  function rememberNeighbour() {
    grid.current = gridOf(trigger.current)
    neighbour.current = neighbourAfterDelete(
      listedDashboardIds(grid.current),
      dashboardId
    )
  }

  return {
    trigger,
    rememberNeighbour,
    startMove: () => {
      refocus.current = true
      rememberNeighbour()
    },
    cancelMove: () => {
      refocus.current = false
    },
    toNeighbour: () => focusNeighbour(neighbour.current, grid.current),
  }
}

function MoveChoices({
  label,
  choices,
  current,
  onMove,
}: {
  label: string
  choices: readonly Target[]
  current: string
  onMove: (target: Target) => void
}) {
  return (
    <DropdownMenuGroup>
      <DropdownMenuLabel>{label}</DropdownMenuLabel>
      <DropdownMenuRadioGroup
        value={current}
        onValueChange={(id) => {
          const target = choices.find((folder) => folder.id === id)
          if (target !== undefined) onMove(target)
        }}
      >
        {choices.map((folder) => (
          <DropdownMenuRadioItem closeOnClick key={folder.id} value={folder.id}>
            {folder.title}
            {folder.id === current ? (
              <span className="ml-auto text-xs text-muted-foreground">
                Current
              </span>
            ) : null}
          </DropdownMenuRadioItem>
        ))}
      </DropdownMenuRadioGroup>
    </DropdownMenuGroup>
  )
}

function RowMenuItems({
  onDuplicate,
  moves,
  onNewFolder,
  onDelete,
}: {
  onDuplicate: (() => void) | null
  moves: ReactNode
  onNewFolder: (() => void) | null
  onDelete: (() => void) | null
}) {
  const sections = [
    {
      name: "duplicate",
      items: onDuplicate && (
        <DropdownMenuItem onClick={onDuplicate}>Duplicate...</DropdownMenuItem>
      ),
    },
    { name: "move", items: moves },
    {
      name: "new folder",
      items: onNewFolder && (
        <DropdownMenuItem onClick={onNewFolder}>New folder</DropdownMenuItem>
      ),
    },
    {
      name: "delete",
      items: onDelete && (
        <DropdownMenuItem variant="destructive" onClick={onDelete}>
          Delete dashboard...
        </DropdownMenuItem>
      ),
    },
  ]
  return sections
    .filter(({ items }) => items !== null)
    .map(({ name, items }, index) => (
      <Fragment key={name}>
        {index > 0 ? <DropdownMenuSeparator /> : null}
        {items}
      </Fragment>
    ))
}

export function DashboardRowMenu({
  dashboard,
}: {
  dashboard: DashboardSummary
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const queryClient = useQueryClient()
  const folders = useQuery(foldersQuery()).data ?? []
  const move = useMoveDashboard(dashboard.id)
  const leaveFocusAlone = useRef(false)
  const deleted = useRef(false)
  const [creating, setCreating] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [duplicating, setDuplicating] = useState(false)
  const current = dashboard.folder.id
  const canEdit = dashboard.permissions.edit
  const canDelete = dashboard.can_delete
  const focus = useRowFocus(dashboard.id, current)
  const { trigger } = focus
  const publishing = dashboard.folder.personal
  const movedVerb = publishing ? "Published" : "Moved"
  const targets = duplicateTargets(folders, current)
  const canDuplicate = targets.choices.length > 0
  const choices = moveChoices(folders, current)
  const movable = canEdit && choices.some((folder) => folder.id !== current)
  const offersNewFolder = canEdit && roleAtLeast(principal.role, "editor")

  function moveTo(target: Target) {
    focus.startMove()
    move.mutateAsync({ id: dashboard.id, folderId: target.id }).then(
      () => toast.success(`${movedVerb} to ${target.title}`),
      (error: unknown) => {
        focus.cancelMove()
        toast.error(
          `Could not move ${dashboard.title}. ${loadProblemText(error)}`
        )
      }
    )
  }

  function startDelete() {
    leaveFocusAlone.current = true
    deleted.current = false
    focus.rememberNeighbour()
    setDeleting(true)
  }

  function finishDelete(alreadyGone: boolean) {
    deleted.current = true
    toastDashboardDeleted(queryClient, dashboard, alreadyGone)
    setDeleting(false)
    focus.toNeighbour()
  }

  if (!canDelete && !canDuplicate) return null

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              ref={trigger}
              size="icon-sm"
              aria-label={`More for ${dashboard.title}`}
            />
          }
        >
          <EllipsisIcon aria-hidden="true" />
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align="end"
          className="min-w-60 wrap-anywhere"
          finalFocus={() => {
            const leave = leaveFocusAlone.current
            leaveFocusAlone.current = false
            return !leave
          }}
        >
          <RowMenuItems
            onDuplicate={
              canDuplicate
                ? () => {
                    leaveFocusAlone.current = true
                    setDuplicating(true)
                  }
                : null
            }
            moves={
              movable ? (
                <MoveChoices
                  label={moveLabel(publishing)}
                  choices={choices}
                  current={current}
                  onMove={moveTo}
                />
              ) : null
            }
            onNewFolder={
              offersNewFolder
                ? () => {
                    leaveFocusAlone.current = true
                    setCreating(true)
                  }
                : null
            }
            onDelete={canDelete ? startDelete : null}
          />
        </DropdownMenuContent>
      </DropdownMenu>
      <DuplicateDashboardDialog
        source={{
          id: dashboard.id,
          title: dashboard.title,
          version: dashboard.latest_version,
        }}
        targets={targets}
        open={duplicating}
        onOpenChange={setDuplicating}
        finalFocus={() => trigger.current ?? true}
      />
      <NewFolderDialog
        open={creating}
        onOpenChange={setCreating}
        onCreated={moveTo}
        finalFocus={trigger}
      />
      <DeleteDashboardDialog
        dashboard={{
          id: dashboard.id,
          title: dashboard.title,
          versions: dashboard.latest_version,
        }}
        open={deleting}
        onOpenChange={setDeleting}
        onDeleted={finishDelete}
        finalFocus={() => (deleted.current ? false : (trigger.current ?? true))}
      />
    </>
  )
}
