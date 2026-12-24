import { useId, useRef, type KeyboardEvent, type ReactNode } from "react"
import { CodeIcon, ListFilterIcon, SparklesIcon } from "lucide-react"

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { segmentedItem, segmentedTrack } from "@/components/ui/segmented"
import { cn } from "@/lib/utils"

import type { InputMode } from "./input-mode"

const shortcutText = "Switch input mode (Ctrl+I or Cmd+I)"
const noModelText = "Add a model key to ask in plain language"
const moveKeys = new Set(["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"])

const icons: Record<InputMode, ReactNode> = {
  ask: <SparklesIcon aria-hidden="true" />,
  builder: <ListFilterIcon aria-hidden="true" />,
  code: <CodeIcon aria-hidden="true" />,
}

export function InputModeToggle({
  mode,
  modes,
  labels,
  agentAvailable,
  blocked,
  onChange,
  onChosen,
}: {
  mode: InputMode
  modes: readonly InputMode[]
  labels: Record<InputMode, string>
  agentAvailable: boolean
  blocked?: Partial<Record<InputMode, string>> | undefined
  onChange: (mode: InputMode) => void
  onChosen?: (() => void) | undefined
}) {
  const reasonId = useId()
  const buttons = useRef<Record<InputMode, HTMLButtonElement | null>>({
    ask: null,
    builder: null,
    code: null,
  })

  function reasonFor(value: InputMode): string | undefined {
    if (value === "ask" && !agentAvailable) return noModelText
    return blocked?.[value]
  }

  function choose(next: InputMode, from: "click" | "key") {
    if (reasonFor(next) !== undefined) return
    onChange(next)
    if (from === "click" && onChosen !== undefined) onChosen()
    else buttons.current[next]?.focus()
  }

  function onKeyDown(event: KeyboardEvent<HTMLButtonElement>, from: InputMode) {
    if (!moveKeys.has(event.key)) return
    event.preventDefault()
    const step = event.key === "ArrowLeft" || event.key === "ArrowUp" ? -1 : 1
    const reachable = modes.filter((value) => reasonFor(value) === undefined)
    const index = reachable.indexOf(from)
    const next = reachable[(index + step + reachable.length) % reachable.length]
    if (next !== undefined) choose(next, "key")
  }

  function option(value: InputMode) {
    const selected = mode === value
    const reason = reasonFor(value)
    const unavailable = reason !== undefined
    return (
      <Tooltip key={value}>
        <TooltipTrigger
          render={
            <button
              ref={(element) => {
                buttons.current[value] = element
              }}
              type="button"
              role="radio"
              aria-checked={selected}
              aria-disabled={unavailable || undefined}
              aria-describedby={
                unavailable ? `${reasonId}-${value}` : undefined
              }
              tabIndex={selected ? 0 : -1}
              onClick={() => choose(value, "click")}
              onKeyDown={(event) => onKeyDown(event, value)}
              data-active={selected ? "" : undefined}
              className={cn(
                segmentedItem,
                unavailable && "cursor-not-allowed opacity-60"
              )}
            />
          }
        >
          {icons[value]}
          {labels[value]}
        </TooltipTrigger>
        <TooltipContent>{reason ?? shortcutText}</TooltipContent>
      </Tooltip>
    )
  }

  return (
    <div
      role="radiogroup"
      aria-label="Input mode"
      aria-keyshortcuts="Control+I Meta+I"
      className={segmentedTrack}
    >
      {modes.map(option)}
      {modes.map((value) => {
        const reason = reasonFor(value)
        return reason === undefined ? null : (
          <span key={value} id={`${reasonId}-${value}`} className="sr-only">
            {reason}
          </span>
        )
      })}
    </div>
  )
}
