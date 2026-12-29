import {
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type RefObject,
} from "react"

import { foldPage, rowId } from "./fold"
import { rowHeight } from "./trace-rows"
import { rowSelector } from "./use-open-span-scroll"
import type { TraceRows } from "./use-trace-rows"
import type { TraceState } from "./use-trace-state"

function isFormField(target: EventTarget | null): boolean {
  return (
    target instanceof HTMLElement &&
    target.closest("input, textarea, select, [contenteditable]") !== null
  )
}

export function useRowFocus(
  listRef: RefObject<HTMLDivElement | null>,
  {
    openId,
    setOpenId,
    collapsed,
    toggle,
    showFold,
    foldOpen,
    toggleFold,
  }: TraceState,
  { rows, range, windowed }: TraceRows,
  height: number
) {
  const [focusedId, setFocusedId] = useState<string | null>(null)
  const focusPending = useRef(false)

  useEffect(() => {
    const list = listRef.current
    if (!list || !focusPending.current || focusedId === null) return
    const row = list.querySelector<HTMLElement>(rowSelector(focusedId))
    if (row) {
      focusPending.current = false
      row.focus()
      row.scrollIntoView({ block: "nearest" })
    }
  }, [listRef, focusedId, range.start, range.end])

  const open = (id: string) => {
    setFocusedId(id)
    setOpenId(openId === id ? null : id)
  }
  const focusRow = (index: number) => {
    const row = rows[Math.min(Math.max(index, 0), rows.length - 1)]
    if (!row) return
    focusPending.current = true
    setFocusedId(rowId(row))
    if (windowed) {
      const top = index * rowHeight
      const list = listRef.current
      if (
        list &&
        (top < list.scrollTop || top + rowHeight > list.scrollTop + height)
      ) {
        list.scrollTop = Math.max(top - height / 2, 0)
      }
    }
  }
  const tabStopId =
    [focusedId, openId].find(
      (id) => id !== null && rows.some((row) => rowId(row) === id)
    ) ?? (rows[0] ? rowId(rows[0]) : null)

  function onKeyDown(event: KeyboardEvent<HTMLUListElement>) {
    if (event.metaKey || event.ctrlKey || event.altKey) return
    if (isFormField(event.target)) return
    const target = event.target
    if (!(target instanceof Element)) return
    const currentId =
      target.closest<HTMLElement>("[data-span-id]")?.dataset.spanId
    const current = rows.findIndex((row) => rowId(row) === currentId)
    const row = current >= 0 ? rows[current] : undefined
    const span = row?.kind === "span" ? row.span : undefined
    switch (event.key) {
      case "j":
      case "ArrowDown":
        focusRow(current + 1)
        break
      case "k":
      case "ArrowUp":
        focusRow(current <= 0 ? 0 : current - 1)
        break
      case "Enter":
        if (!row || target.getAttribute("role") !== "treeitem") return
        if (row.kind === "span") open(row.span.id)
        else if (row.kind === "fold") toggleFold(row.group)
        else showFold(row.group, row.shown + foldPage)
        break
      case "Escape":
        if (openId === null) return
        setOpenId(null)
        break
      case "ArrowLeft":
        if (row?.kind === "fold") {
          if (!foldOpen(row.group)) return
          showFold(row.group, 0)
          break
        }
        if (!span?.hasChildren || collapsed.has(span.id)) return
        toggle(span.id)
        break
      case "ArrowRight":
        if (row?.kind === "fold") {
          if (foldOpen(row.group)) return
          showFold(row.group, foldPage)
          break
        }
        if (!span?.hasChildren || !collapsed.has(span.id)) return
        toggle(span.id)
        break
      default:
        return
    }
    event.preventDefault()
  }

  return { tabStopId, open, onKeyDown }
}
