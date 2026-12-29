import {
  useCallback,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
} from "react"
import type { Editor } from "@tiptap/core"
import type { Transaction } from "@tiptap/pm/state"

import {
  blockHeight,
  singleColumnBelow,
  snapHeight,
  snapWidth,
  stepHeight,
  stepWidth,
  type BlockWidth,
} from "../block-rows"
import { findRow, moveRow, moveRowBy } from "./page-commands"
import { heightOf, isBlank, isTextRow, widthOf } from "./page-rows"
import { dropPlace, dropRows, type DropPlace } from "./row-drop"

export type ArrangedRow = { id: string; title: string }

type Size = { width: BlockWidth; height: number | null }

type Resizing = {
  id: string
  title: string
  startX: number
  startY: number
  startWidth: number
  startHeight: number
  before: Size
}

const widthWords: Record<BlockWidth, string> = {
  third: "one third",
  half: "half",
  two_thirds: "two thirds",
  full: "full",
}

function describeSize(size: Size, hasHeight: boolean): string {
  const width = `${widthWords[size.width]} width`
  return hasHeight ? `${width}, ${blockHeight(size)} pixels high` : width
}

export function handleId(rowId: string): string {
  return `block-handle-${rowId}`
}

function focusHandle(rowId: string) {
  requestAnimationFrame(() =>
    document.getElementById(handleId(rowId))?.focus({ preventScroll: true })
  )
}

function isUndoKey(event: KeyboardEvent): boolean {
  return (
    (event.metaKey || event.ctrlKey) &&
    !event.altKey &&
    event.key.toLowerCase() === "z"
  )
}

function holdPointer(element: HTMLElement, pointerId: number) {
  if (typeof element.setPointerCapture === "function") {
    element.setPointerCapture(pointerId)
  }
}

function resized(editor: Editor, id: string, size: Size): Transaction | null {
  const found = findRow(editor.state.doc, id)
  if (found === null) return null
  return editor.state.tr.setNodeMarkup(found.pos, null, {
    ...found.row.attrs,
    ...size,
  })
}

export function useRowArrange(editor: Editor) {
  const [dragging, setDragging] = useState<{
    id: string
    drop: DropPlace | null
  } | null>(null)
  const [isResizing, setIsResizing] = useState(false)
  const [announcement, setAnnouncement] = useState({ message: "", count: 0 })
  const resizing = useRef<Resizing | null>(null)
  const dragged = useRef<ArrangedRow | null>(null)

  const announce = useCallback((message: string) => {
    setAnnouncement(({ count }) => ({ message, count: count + 1 }))
  }, [])

  const actions = useMemo(() => {
    const pageWidth = () => editor.view.dom.clientWidth

    function announcePlace({ id, title }: ArrangedRow) {
      const { doc } = editor.state
      const last = doc.lastChild
      const count = doc.childCount - (last !== null && isBlank(last) ? 1 : 0)
      const index = findRow(doc, id)?.index ?? 0
      announce(`${title}: position ${index + 1} of ${count}`)
    }

    function dropAt(id: string, event: PointerEvent<HTMLElement>) {
      return dropPlace(
        dropRows(editor.view),
        { x: event.clientX, y: event.clientY },
        id,
        pageWidth()
      )
    }

    function sizeOf(id: string): (Size & { hasHeight: boolean }) | null {
      const found = findRow(editor.state.doc, id)
      if (found === null) return null
      const { row } = found
      return {
        width: widthOf(row),
        height: heightOf(row),
        hasHeight: !isTextRow(row),
      }
    }

    function preview(id: string, size: Size) {
      const now = sizeOf(id)
      if (now?.width === size.width && now.height === size.height) return
      const tr = resized(editor, id, size)
      if (tr !== null) editor.view.dispatch(tr.setMeta("addToHistory", false))
    }

    function setSize(row: ArrangedRow, change: Partial<Size>) {
      const now = sizeOf(row.id)
      if (now === null) return
      const next = { width: now.width, height: now.height, ...change }
      if (next.width === now.width && next.height === now.height) {
        announce(`${row.title}: can't resize further`)
        return
      }
      const tr = resized(editor, row.id, next)
      if (tr !== null) editor.view.dispatch(tr)
      announce(`${row.title}: ${describeSize(next, now.hasHeight)}`)
      focusHandle(row.id)
    }

    function moveBy(row: ArrangedRow, direction: -1 | 1) {
      const tr = moveRowBy(editor.state, row.id, direction)
      if (tr === null) {
        announce(`${row.title}: can't move further`)
        return
      }
      editor.view.dispatch(tr)
      announcePlace(row)
      focusHandle(row.id)
    }

    function stopResizing(): Resizing | null {
      const current = resizing.current
      resizing.current = null
      setIsResizing(false)
      return current
    }

    return {
      setSize,
      moveBy,
      startDrag: (row: ArrangedRow) => (event: PointerEvent<HTMLElement>) => {
        if (event.button !== 0) return
        event.preventDefault()
        holdPointer(event.currentTarget, event.pointerId)
        dragged.current = row
        setDragging({ id: row.id, drop: null })
      },
      moveDrag: (event: PointerEvent<HTMLElement>) => {
        const row = dragged.current
        if (row !== null)
          setDragging({ id: row.id, drop: dropAt(row.id, event) })
      },
      endDrag: (event: PointerEvent<HTMLElement>) => {
        const row = dragged.current
        dragged.current = null
        setDragging(null)
        if (row === null) return
        const place = dropAt(row.id, event)
        const tr =
          place === null ? null : moveRow(editor.state, row.id, place.pos)
        if (tr === null) return
        editor.view.dispatch(tr)
        announcePlace(row)
        focusHandle(row.id)
      },
      cancelDrag: () => {
        dragged.current = null
        setDragging(null)
      },
      startResize:
        ({ id, title }: ArrangedRow) =>
        (event: PointerEvent<HTMLElement>) => {
          if (event.button !== 0) return
          event.preventDefault()
          event.stopPropagation()
          const before = sizeOf(id)
          const found = findRow(editor.state.doc, id)
          const element = found === null ? null : editor.view.nodeDOM(found.pos)
          if (before === null || !(element instanceof HTMLElement)) return
          holdPointer(event.currentTarget, event.pointerId)
          resizing.current = {
            id,
            title,
            startX: event.clientX,
            startY: event.clientY,
            startWidth: element.getBoundingClientRect().width,
            startHeight: blockHeight(before),
            before: { width: before.width, height: before.height },
          }
          setIsResizing(true)
        },
      moveResize: (event: PointerEvent<HTMLElement>) => {
        const current = resizing.current
        const now = current === null ? null : sizeOf(current.id)
        if (current === null || now === null) return
        const rowPixels = pageWidth()
        preview(current.id, {
          width:
            rowPixels < singleColumnBelow
              ? now.width
              : snapWidth(
                  current.startWidth + event.clientX - current.startX,
                  rowPixels
                ),
          height: now.hasHeight
            ? snapHeight(current.startHeight + event.clientY - current.startY)
            : now.height,
        })
      },
      endResize: () => {
        const current = stopResizing()
        const size = current === null ? null : sizeOf(current.id)
        if (current === null || size === null) return
        const { width, height, hasHeight } = size
        const { before } = current
        if (before.width === width && before.height === height) return
        preview(current.id, before)
        const tr = resized(editor, current.id, { width, height })
        if (tr !== null) editor.view.dispatch(tr)
        announce(`${current.title}: ${describeSize(size, hasHeight)}`)
        focusHandle(current.id)
      },
      cancelResize: () => {
        const current = stopResizing()
        if (current !== null) preview(current.id, current.before)
      },
      onKeyDown: (row: ArrangedRow) => (event: KeyboardEvent<HTMLElement>) => {
        if (isUndoKey(event)) {
          event.preventDefault()
          event.stopPropagation()
          if (event.shiftKey) editor.commands.redo()
          else editor.commands.undo()
          focusHandle(row.id)
          return
        }
        if (event.altKey || event.ctrlKey || event.metaKey) return
        const horizontal =
          event.key === "ArrowLeft" || event.key === "ArrowRight"
        const vertical = event.key === "ArrowUp" || event.key === "ArrowDown"
        if (!horizontal && !vertical) return
        event.preventDefault()
        const direction =
          event.key === "ArrowRight" || event.key === "ArrowDown" ? 1 : -1
        if (!event.shiftKey) {
          moveBy(row, direction)
          return
        }
        const now = sizeOf(row.id)
        if (now === null) return
        if (horizontal) {
          setSize(row, { width: stepWidth(now.width, direction) })
        } else if (now.hasHeight) {
          setSize(row, { height: stepHeight(blockHeight(now), direction) })
        } else {
          announce(`${row.title}: has no height to change`)
        }
      },
    }
  }, [editor, announce])

  return useMemo(
    () => ({
      ...actions,
      dragging,
      announcement,
      arranging: dragging !== null || isResizing,
    }),
    [actions, dragging, announcement, isResizing]
  )
}

export type RowArrange = ReturnType<typeof useRowArrange>
