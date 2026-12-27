import { useCallback, useId, useSyncExternalStore, type ReactNode } from "react"
import type { Editor } from "@tiptap/core"
import {
  ArrowDownIcon,
  ArrowUpIcon,
  GripVerticalIcon,
  MoreHorizontalIcon,
  MoveHorizontalIcon,
  MoveVerticalIcon,
  Trash2Icon,
} from "lucide-react"

import type { ThreadWithMessages } from "@/comments/thread-queries"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import type { MenuItem } from "@/dashboards/panel-menu"
import { cn } from "@/lib/utils"

import { widthSteps, type BlockWidth } from "../block-rows"
import { BlockThreadMarker } from "../block-thread-marker"
import { findRow, removeRow } from "./page-commands"
import { isBlank } from "./page-rows"
import { usePageScreen } from "./page-screen"
import { handleId, type ArrangedRow } from "./use-row-arrange"

export type RowShape = ArrangedRow & {
  width: BlockWidth
  height: number | null
  hasHeight: boolean
}

const noThreads: readonly ThreadWithMessages[] = []

const widthLabels: Record<BlockWidth, string> = {
  third: "Make one third width",
  half: "Make half width",
  two_thirds: "Make two thirds width",
  full: "Make full width",
}

const toolbarClass =
  "pointer-events-none absolute z-10 flex items-center gap-0.5 rounded-control border border-border bg-background p-0.5 opacity-0 select-none group-focus-within/block:pointer-events-auto group-focus-within/block:opacity-100 group-hover/block:pointer-events-auto group-hover/block:opacity-100 has-aria-expanded:pointer-events-auto has-aria-expanded:opacity-100"

type Place = "only" | "first" | "last" | "between"

function placeOf(editor: Editor, id: string): Place {
  const { doc } = editor.state
  const last = doc.lastChild
  const count = doc.childCount - (last !== null && isBlank(last) ? 1 : 0)
  const index = findRow(doc, id)?.index ?? 0
  if (index === 0) return count <= 1 ? "only" : "first"
  return index >= count - 1 ? "last" : "between"
}

function usePlace(editor: Editor, id: string): Place {
  const subscribe = useCallback(
    (changed: () => void) => {
      editor.on("transaction", changed)
      return () => {
        editor.off("transaction", changed)
      }
    },
    [editor]
  )
  return useSyncExternalStore(subscribe, () => placeOf(editor, id))
}

export function useRowActions(
  row: RowShape,
  { more = [], canRemove }: { more?: readonly MenuItem[]; canRemove: boolean }
): MenuItem[] {
  const { page, arrange } = usePageScreen()
  const { editor } = page.session
  const place = usePlace(editor, row.id)
  const actions: MenuItem[] = []
  if (place === "last" || place === "between") {
    actions.push({
      id: "move-up",
      label: "Move up",
      icon: <ArrowUpIcon aria-hidden="true" />,
      onSelect: () => arrange.moveBy(row, -1),
    })
  }
  if (place === "first" || place === "between") {
    actions.push({
      id: "move-down",
      label: "Move down",
      icon: <ArrowDownIcon aria-hidden="true" />,
      onSelect: () => arrange.moveBy(row, 1),
    })
  }
  for (const width of widthSteps) {
    if (width === row.width) continue
    actions.push({
      id: `width-${width}`,
      label: widthLabels[width],
      icon: <MoveHorizontalIcon aria-hidden="true" />,
      onSelect: () => arrange.setSize(row, { width }),
    })
  }
  if (row.hasHeight && row.height !== null) {
    actions.push({
      id: "reset-height",
      label: "Reset height",
      icon: <MoveVerticalIcon aria-hidden="true" />,
      onSelect: () => arrange.setSize(row, { height: null }),
    })
  }
  actions.push(...more)
  if (canRemove) {
    actions.push({
      id: "delete-block",
      label: "Delete block",
      icon: <Trash2Icon aria-hidden="true" />,
      onSelect: () => {
        const tr = removeRow(editor.state, row.id)
        if (tr === null) return
        editor.view.dispatch(tr)
        if (page.currentRemoval() === null) {
          requestAnimationFrame(() => editor.view.focus())
        }
      },
    })
  }
  return actions
}

function RowMenu({
  title,
  actions,
}: {
  title: string
  actions: readonly MenuItem[]
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={<Button size="icon-sm" aria-label={`Actions for ${title}`} />}
      >
        <MoreHorizontalIcon aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-48">
        {actions.map((action) => (
          <DropdownMenuItem
            key={action.id}
            disabled={action.disabled ?? false}
            onClick={action.onSelect}
          >
            {action.icon}
            {action.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function RowHandle({ row }: { row: RowShape }) {
  const { arrange } = usePageScreen()
  const hintId = useId()
  return (
    <>
      <Button
        id={handleId(row.id)}
        size="icon-sm"
        aria-label={`Move or resize ${row.title}`}
        aria-describedby={hintId}
        className="cursor-grab touch-none active:cursor-grabbing"
        onPointerDown={arrange.startDrag(row)}
        onPointerMove={arrange.moveDrag}
        onPointerUp={arrange.endDrag}
        onPointerCancel={arrange.cancelDrag}
        onKeyDown={arrange.onKeyDown(row)}
      >
        <GripVerticalIcon aria-hidden="true" />
      </Button>
      <span id={hintId} className="sr-only">
        Arrow keys move the block. Shift and left or right arrow change its
        width. Shift and up or down arrow change its height.
      </span>
    </>
  )
}

function ResizeGrip({ row }: { row: RowShape }) {
  const { arrange } = usePageScreen()
  return (
    <div
      aria-hidden="true"
      className={cn(
        "absolute right-0 z-10 flex size-5 cursor-nwse-resize touch-none items-end justify-end p-1 text-muted-foreground opacity-0 select-none group-focus-within/block:opacity-100 group-hover/block:opacity-100",
        row.hasHeight ? "bottom-7" : "bottom-0"
      )}
      onPointerDown={arrange.startResize(row)}
      onPointerMove={arrange.moveResize}
      onPointerUp={arrange.endResize}
      onPointerCancel={arrange.cancelResize}
    >
      <svg
        viewBox="0 0 10 10"
        className="size-2.5"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.25"
        strokeLinecap="round"
      >
        <path d="M9 3L3 9M9 6.5L6.5 9" />
      </svg>
    </div>
  )
}

export function RowChrome({
  row,
  blockId,
  actions,
  toolbar,
}: {
  row: RowShape
  blockId: string | undefined
  actions: readonly MenuItem[] | null
  toolbar: "above" | "top" | "corner"
}): ReactNode {
  const { threads, highlightedBlockId, onOpenThread } = usePageScreen()
  return (
    <>
      {blockId === undefined ? null : (
        <BlockThreadMarker
          title={row.title}
          threads={threads.get(blockId) ?? noThreads}
          highlighted={highlightedBlockId === blockId}
          onOpen={onOpenThread}
        />
      )}
      <div
        className={cn(
          toolbarClass,
          toolbar === "corner"
            ? "top-1.5 right-1.5"
            : "left-1/2 -translate-x-1/2",
          toolbar === "above" && "-top-5",
          toolbar === "top" && "top-1.5"
        )}
      >
        <RowHandle row={row} />
        {actions === null ? null : (
          <RowMenu title={row.title} actions={actions} />
        )}
      </div>
      <ResizeGrip row={row} />
    </>
  )
}
