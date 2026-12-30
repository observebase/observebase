import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react"

import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox"
import type { TextFieldRef } from "@/message-field/text-field"

import {
  inlineKeyStep,
  inlineMentionStep,
  insertMention,
  matchingOptions,
  mentionOptions,
  usersOptions,
  typedMentionEnd,
  type MentionAgent,
  type MentionOption,
  type MentionUser,
} from "./mentions"
import type { InlineMention } from "./use-inline-mention"
import { useMentionableUsers } from "./use-mentionable-users"

const searchDelayMs = 200

type MentionSuggestionsProps = {
  agents: readonly MentionAgent[]
  users: readonly MentionUser[]
  target: string | null
  onPick: (option: MentionOption) => string
  field: TextFieldRef
  value: string
  onChange: (next: string) => void
  mention: InlineMention
}

function offered(
  agents: readonly MentionAgent[],
  users: readonly MentionUser[],
  found: readonly MentionUser[],
  query: string
): MentionOption[] {
  const local = matchingOptions(mentionOptions(users, agents), query)
  const seen = new Set(local.map((option) => option.value))
  return [
    ...local,
    ...usersOptions(found).filter((option) => !seen.has(option.value)),
  ]
}

function typedAfter(value: string, trigger: number, caret: number): string {
  if (value[trigger] !== "@") return ""
  return value.slice(trigger + 1, Math.max(caret, trigger + 1))
}

type Moved = { query: string; index: number }

function activeIndex(moved: Moved | null, typed: string, count: number) {
  if (moved !== null && moved.query === typed) return moved.index
  return count === 0 ? -1 : 0
}

export function MentionSuggestions(props: MentionSuggestionsProps) {
  const { replaceFrom } = props.mention
  return replaceFrom === null ? null : (
    <OpenSuggestions {...props} trigger={replaceFrom} />
  )
}

function OpenSuggestions({
  agents,
  users,
  target,
  onPick,
  field,
  value,
  onChange,
  mention,
  trigger,
}: MentionSuggestionsProps & { trigger: number }) {
  const caret = field.current?.selectionStart ?? value.length
  const typed = typedAfter(value, trigger, caret)
  const [term, setTerm] = useState(typed)
  const [moved, setMoved] = useState<Moved | null>(null)
  useEffect(() => {
    const timer = setTimeout(() => setTerm(typed.trim()), searchDelayMs)
    return () => clearTimeout(timer)
  }, [typed])
  const found = useMentionableUsers(target, term, true)
  const options = offered(agents, users, found.users, typed)
  const searching = found.searching || term !== typed.trim()
  const step = inlineMentionStep({
    value,
    trigger,
    caret,
    matching: options.length,
    searching: target !== null && searching,
  })
  const active = activeIndex(moved, typed, options.length)
  const { close } = mention

  function insert(option: MentionOption) {
    const end = typedMentionEnd(
      value,
      trigger,
      field.current?.selectionStart ?? 0
    )
    const next = insertMention(value, trigger, end, onPick(option))
    onChange(next.value)
    requestAnimationFrame(() => {
      const target = field.current
      if (target === null) return
      target.focus()
      target.setSelectionRange(next.caret, next.caret)
    })
  }

  const stale = !step.open
  const keys = useRef({ options, active, insert, close, typed, searching })
  useEffect(() => {
    keys.current = { options, active, insert, close, typed, searching }
  })
  useEffect(() => {
    if (stale) keys.current.close()
  }, [stale])
  useEffect(() => {
    const element = field.current
    if (element === null) return
    function onFieldKey(event: globalThis.KeyboardEvent) {
      if (event.isComposing) return
      const now = keys.current
      const result = inlineKeyStep({
        key: event.key,
        active: now.active,
        count: now.options.length,
        modified:
          event.shiftKey || event.metaKey || event.ctrlKey || event.altKey,
        searching: now.searching,
      })
      if (result.kind === "pass") return
      event.preventDefault()
      event.stopPropagation()
      if (result.kind === "hold") return
      if (result.kind === "close") now.close()
      else if (result.kind === "move")
        setMoved({ query: now.typed, index: result.index })
      else {
        const option = now.options[result.index]
        if (option !== undefined) now.insert(option)
        now.close()
      }
    }
    element.addEventListener("keydown", onFieldKey, true)
    return () => element.removeEventListener("keydown", onFieldKey, true)
  }, [field])

  const listId = useId()
  const optionId = (option: MentionOption) => `${listId}-${option.value}`
  const chosen = options[active]
  const chosenId = chosen === undefined ? undefined : optionId(chosen)
  useEffect(() => {
    const element = field.current
    if (element === null) return
    element.setAttribute("aria-autocomplete", "list")
    element.setAttribute("aria-controls", listId)
    if (chosenId === undefined) element.removeAttribute("aria-activedescendant")
    else element.setAttribute("aria-activedescendant", chosenId)
    return () => {
      element.removeAttribute("aria-autocomplete")
      element.removeAttribute("aria-controls")
      element.removeAttribute("aria-activedescendant")
    }
  }, [field, listId, chosenId])

  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.key === "Escape") event.stopPropagation()
  }

  return (
    <Combobox<MentionOption>
      items={options}
      filter={null}
      value={null}
      open
      highlightItemOnHover={false}
      inputValue={typed}
      itemToStringLabel={(option) => option.label}
      onOpenChange={(next) => {
        if (!next) close()
      }}
      onValueChange={(next) => {
        if (next !== null) insert(next)
      }}
    >
      <ComboboxContent
        anchor={field}
        className="w-[min(360px,var(--anchor-width))] data-[chips=true]:min-w-56"
        finalFocus={field}
        initialFocus={false}
        onKeyDown={onKeyDown}
      >
        <ComboboxEmpty>No one found</ComboboxEmpty>
        <ComboboxList id={listId} aria-label="People and agents">
          {(option: MentionOption, index: number) => (
            <ComboboxItem
              key={option.value}
              render={<div id={optionId(option)} />}
              value={option}
              aria-selected={index === active}
              data-active={index === active ? "" : undefined}
              className="data-active:bg-accent data-active:text-accent-foreground"
            >
              <span className="truncate">{option.label}</span>
              {option.hint === null ? null : (
                <span className="ml-auto text-xs text-muted-foreground">
                  {option.hint}
                </span>
              )}
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}
