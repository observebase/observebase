import { useCallback, useId, useState } from "react"

import { useDebouncedValue } from "@/lib/use-debounced-value"
import type { FieldKeyEvent } from "@/message-field/text-field"

import { rankThings, useThingOptions } from "./thing-sources"
import { hashTriggerAt, type Thing } from "./tokens"

const settleMs = 200

export type ThingPickerKey = "move-down" | "move-up" | "pick" | "close" | "pass"

export function thingPickerKey(input: {
  key: string
  shift: boolean
  composing: boolean
  count: number
}): ThingPickerKey {
  switch (input.key) {
    case "ArrowDown":
      return input.count > 0 ? "move-down" : "pass"
    case "ArrowUp":
      return input.count > 0 ? "move-up" : "pass"
    case "Tab":
      return input.count > 0 && !input.shift ? "pick" : "pass"
    case "Enter":
      return input.count > 0 && !input.shift && !input.composing
        ? "pick"
        : "pass"
    case "Escape":
      return "close"
    default:
      return "pass"
  }
}

function matchesText(count: number, loading: boolean): string {
  if (count === 0) {
    return loading ? "Searching." : "Nothing matches. Escape keeps the text."
  }
  return `${count === 1 ? "1 match" : `${count} matches`}. Up and down arrows to choose, Enter or Tab to insert, Escape to keep the text.`
}

function useHashTrigger(text: string, caret: number | null) {
  const trigger = caret === null ? null : hashTriggerAt(text, caret)
  const query =
    trigger === null || caret === null ? null : text.slice(trigger + 1, caret)
  const [dismissedAt, setDismissedAt] = useState<number | null>(null)
  if (trigger === null && dismissedAt !== null) setDismissedAt(null)
  return {
    trigger,
    query: dismissedAt === trigger ? null : query,
    dismiss: () => setDismissedAt(trigger),
  }
}

export function useThingPicker({
  enabled,
  text,
  caret,
  pageThings,
  onInsert,
}: {
  enabled: boolean
  text: string
  caret: number | null
  pageThings: readonly Thing[]
  onInsert: (from: number, to: number, thing: Thing) => void
}) {
  const listboxId = useId()
  const { trigger, query, dismiss } = useHashTrigger(
    text,
    enabled ? caret : null
  )
  const open = query !== null
  const settled = useDebouncedValue(
    open ? query : null,
    open ? `open:${query}` : "closed",
    settleMs
  )
  const term = open ? settled : null
  const options = useThingOptions(term, pageThings)
  const things = open ? rankThings(options.things, query) : []
  const loading = open && (term !== query || options.loading)
  const [moved, setMoved] = useState({ query: "", index: 0 })
  const stored = moved.query === query ? moved.index : 0
  const activeIndex =
    things.length === 0 ? -1 : Math.min(stored, things.length - 1)

  const optionId = useCallback(
    (index: number) => `${listboxId}-option-${index}`,
    [listboxId]
  )

  function insert(index: number) {
    const thing = things[index]
    if (thing === undefined || trigger === null || caret === null) return
    onInsert(trigger, caret, thing)
  }

  function handleKeyDown(event: FieldKeyEvent): boolean {
    if (!open) return false
    const step = thingPickerKey({
      key: event.key,
      shift: event.shiftKey,
      composing: event.nativeEvent.isComposing,
      count: things.length,
    })
    if (step === "pass") return false
    event.preventDefault()
    switch (step) {
      case "move-down":
      case "move-up": {
        const by = step === "move-down" ? 1 : -1
        const next =
          (Math.max(activeIndex, 0) + by + things.length) % things.length
        setMoved({ query, index: next })
        break
      }
      case "pick":
        insert(activeIndex)
        break
      case "close":
        event.stopPropagation()
        dismiss()
        break
    }
    return true
  }

  return {
    open,
    query: query ?? "",
    things,
    loading,
    activeIndex,
    listboxId,
    optionId,
    announcement: open ? matchesText(things.length, loading) : "",
    textareaAttributes: open
      ? {
          "aria-controls": listboxId,
          "aria-autocomplete": "list" as const,
          ...(activeIndex >= 0
            ? { "aria-activedescendant": optionId(activeIndex) }
            : {}),
        }
      : {},
    setActive: (index: number) => setMoved({ query: query ?? "", index }),
    insert,
    handleKeyDown,
  }
}
