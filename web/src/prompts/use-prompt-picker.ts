import { useCallback, useId, useState } from "react"
import { useQuery, type UseQueryResult } from "@tanstack/react-query"

import { matchingCommands, type SlashCommand } from "@/chat/slash-commands"
import { couldNotLoad } from "@/lib/copy"
import type { FieldKeyEvent } from "@/message-field/text-field"

import { matchPrompts, pickerLimit, pickerQuery, stepIndex } from "./match"
import { promptsQuery, type SavedPrompt } from "./queries"

type PickerStatus = "loading" | "error" | "ready"

type TextareaAttributes = {
  "aria-autocomplete"?: "list"
  "aria-controls"?: string
  "aria-activedescendant"?: string
}

const howToChoose = "Up and down arrows to choose, Enter to fill."

function counted(count: number, one: string, many: string): string {
  return `${count} ${count === 1 ? one : many}`
}

function openAnnouncement(
  status: PickerStatus,
  total: number,
  commands: number
): string {
  if (commands > 0) {
    const offered = [
      counted(commands, "command", "commands"),
      ...(total === 0 ? [] : [counted(total, "saved prompt", "saved prompts")]),
    ]
    return `${offered.join(", ")}. ${howToChoose}`
  }
  if (status === "loading") return "Loading saved prompts."
  if (status === "error") return `${couldNotLoad("saved prompts")}.`
  if (total === 0) return "No saved prompts match."
  return `${counted(total, "saved prompt", "saved prompts")}. ${howToChoose}`
}

function statusOf(query: UseQueryResult<readonly SavedPrompt[]>): PickerStatus {
  if (query.data !== undefined) return "ready"
  return query.isError ? "error" : "loading"
}

type Active = { query: string; index: number }

function shownIndex(active: Active, query: string, count: number): number {
  if (count === 0) return -1
  return active.query === query ? Math.min(active.index, count - 1) : 0
}

function listAttributes(
  listboxId: string | null,
  activeId: string | null
): TextareaAttributes {
  if (listboxId === null) return { "aria-autocomplete": "list" }
  return {
    "aria-autocomplete": "list",
    "aria-controls": listboxId,
    ...(activeId === null ? {} : { "aria-activedescendant": activeId }),
  }
}

export function usePromptPicker({
  enabled,
  commands: available = [],
  value,
  onFill,
  onCommand,
}: {
  enabled: boolean
  commands?: readonly SlashCommand[]
  value: string
  onFill: (body: string) => void
  onCommand?: (command: SlashCommand) => void
}) {
  const query = useQuery({ ...promptsQuery(), enabled })
  const listboxId = useId()
  const [dismissed, setDismissed] = useState(false)
  const [activeState, setActiveState] = useState<Active>({
    query: "",
    index: 0,
  })
  const [filledName, setFilledName] = useState<string | null>(null)

  const text = pickerQuery(value)
  const queryText = text ?? ""
  const commands = matchingCommands(value, available)
  const offers = enabled || commands.length > 0
  const open = offers && text !== null && !dismissed
  const status = statusOf(query)
  const found = enabled ? matchPrompts(query.data ?? [], queryText) : []
  const matches: SavedPrompt[] = found.slice(0, pickerLimit)
  const total = found.length
  const optionCount = commands.length + matches.length
  const activeIndex = shownIndex(activeState, queryText, optionCount)

  const optionId = useCallback(
    (index: number) => `${listboxId}-option-${index}`,
    [listboxId]
  )

  function setActive(index: number) {
    setActiveState({ query: queryText, index })
  }

  function dismiss() {
    if (text !== null) setDismissed(true)
  }

  function fill(index: number) {
    const command = commands[index]
    if (command !== undefined) {
      onCommand?.(command)
      return
    }
    const prompt = matches[index - commands.length]
    if (prompt === undefined) return
    onFill(prompt.body)
    setDismissed(pickerQuery(prompt.body) !== null)
    setFilledName(prompt.name)
  }

  function onValueChange(next: string) {
    setFilledName(null)
    if (pickerQuery(next) === null) setDismissed(false)
  }

  function handleKeyDown(event: FieldKeyEvent): boolean {
    if (!offers || text === null) return false
    if (!open) {
      if (event.key !== "ArrowDown") return false
      event.preventDefault()
      setDismissed(false)
      return true
    }
    switch (event.key) {
      case "ArrowDown":
      case "ArrowUp":
        event.preventDefault()
        setActive(
          stepIndex(
            Math.max(activeIndex, 0),
            optionCount,
            event.key === "ArrowDown" ? 1 : -1
          )
        )
        return true
      case "Enter":
        if (event.shiftKey || event.nativeEvent.isComposing) return false
        event.preventDefault()
        if (activeIndex >= 0) fill(activeIndex)
        return true
      case "Escape":
        event.preventDefault()
        event.stopPropagation()
        dismiss()
        return true
      default:
        return false
    }
  }

  const textareaAttributes: TextareaAttributes =
    enabled || available.length > 0
      ? listAttributes(
          open ? listboxId : null,
          activeIndex < 0 ? null : optionId(activeIndex)
        )
      : {}

  const announcement = open
    ? openAnnouncement(status, total, commands.length)
    : filledName !== null
      ? `Filled "${filledName}". Edit it or press Enter to send.`
      : ""

  return {
    open,
    status,
    hasPrompts: (query.data ?? []).length > 0,
    commands,
    matches,
    total,
    activeIndex,
    listboxId,
    optionId,
    announcement,
    textareaAttributes,
    setActive,
    fill,
    onValueChange,
    dismiss,
    handleKeyDown,
  }
}
