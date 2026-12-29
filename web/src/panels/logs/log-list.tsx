import type { ReactNode } from "react"

import { cn } from "@/lib/utils"

import type { LogWindow } from "./use-log-window"

function rowButton(row: Element | null): HTMLButtonElement | null {
  return (
    Array.from(row?.children ?? []).find(
      (child): child is HTMLButtonElement => child instanceof HTMLButtonElement
    ) ?? null
  )
}

function siblingRowButton(
  target: EventTarget,
  step: 1 | -1
): HTMLElement | null | undefined {
  if (!(target instanceof HTMLButtonElement)) return undefined
  const row = target.parentElement
  if (row?.tagName !== "LI" || rowButton(row) !== target) return undefined
  const next = step === 1 ? row.nextElementSibling : row.previousElementSibling
  return rowButton(next)
}

export function LogList({
  label,
  count,
  lines,
  inGrid,
  onFocusRow,
  children,
}: {
  label: string
  count: number
  lines: LogWindow
  inGrid: boolean
  onFocusRow: (key: string) => void
  children: ReactNode
}) {
  const { windowed, range, listRef, setScrollElement, setScrollTop } = lines
  const padding = windowed
    ? { paddingTop: range.before, paddingBottom: range.after }
    : undefined
  return (
    <div
      ref={setScrollElement}
      className={cn(
        "min-h-0 min-w-0 flex-1 overflow-auto",
        inGrid && "[scrollbar-gutter:stable]"
      )}
      onScroll={
        windowed
          ? (event) => setScrollTop(event.currentTarget.scrollTop)
          : undefined
      }
    >
      <ul
        ref={listRef}
        role="list"
        aria-label={label}
        data-logs-count={count}
        className="@container m-0 list-none p-0"
        onFocus={(event) => {
          const target = event.target
          if (!(target instanceof Element)) return
          const key = target.closest("li")?.getAttribute("data-key")
          if (key) onFocusRow(key)
        }}
        onKeyDown={(event) => {
          if (event.ctrlKey || event.metaKey || event.altKey) return
          const step = event.key === "j" ? 1 : event.key === "k" ? -1 : 0
          if (step === 0) return
          const sibling = siblingRowButton(event.target, step)
          if (sibling === undefined) return
          event.preventDefault()
          sibling?.focus()
        }}
        style={padding}
      >
        {children}
      </ul>
    </div>
  )
}
