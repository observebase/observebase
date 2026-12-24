import { useRef, type KeyboardEvent } from "react"

import { segmentedItem, segmentedTrack } from "@/components/ui/segmented"
import type { EditorView } from "@/panel-editor/panel-editor"

const views: { view: EditorView; label: string }[] = [
  { view: "editor", label: "Editor" },
  { view: "json", label: "JSON" },
]

type Props = {
  view: EditorView
  onChange: (view: EditorView) => void
}

export function EditorViewSwitch({ view, onChange }: Props) {
  const buttons = useRef(new Map<EditorView, HTMLButtonElement>())

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const step =
      event.key === "ArrowRight" || event.key === "ArrowDown"
        ? 1
        : event.key === "ArrowLeft" || event.key === "ArrowUp"
          ? -1
          : 0
    if (step === 0) return
    event.preventDefault()
    const at = views.findIndex((item) => item.view === view)
    const next = views[(at + step + views.length) % views.length]?.view
    if (next === undefined) return
    onChange(next)
    buttons.current.get(next)?.focus()
  }

  return (
    <div
      role="radiogroup"
      aria-label="Editor view"
      onKeyDown={onKeyDown}
      className={segmentedTrack}
    >
      {views.map((item) => {
        const checked = item.view === view
        return (
          <button
            key={item.view}
            ref={(node) => {
              if (node) buttons.current.set(item.view, node)
              else buttons.current.delete(item.view)
            }}
            type="button"
            role="radio"
            aria-checked={checked}
            tabIndex={checked ? 0 : -1}
            onClick={() => onChange(item.view)}
            data-active={checked ? "" : undefined}
            className={segmentedItem}
          >
            {item.label}
          </button>
        )
      })}
    </div>
  )
}
