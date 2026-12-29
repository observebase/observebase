import { useEffect, useRef, useState, type KeyboardEvent } from "react"
import { AtSignIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  ComboboxTrigger,
} from "@/components/ui/combobox"
import { cn } from "@/lib/utils"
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
import { useMentionableUsers } from "./use-mentionable-users"

const searchDelayMs = 200

type MentionButtonProps = {
  agents: readonly MentionAgent[]
  users: readonly MentionUser[]
  target: string | null
  onPick: (option: MentionOption) => string
  field: TextFieldRef
  value: string
  onChange: (next: string) => void
  open: boolean
  onOpenChange: (open: boolean) => void
  replaceFrom: number | null
  disabled?: boolean
  className?: string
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
  return typed === "" || count === 0 ? -1 : 0
}

export function MentionButton({
  agents,
  users,
  target,
  onPick,
  field,
  value,
  onChange,
  open,
  onOpenChange,
  replaceFrom,
  disabled,
  className,
}: MentionButtonProps) {
  const [query, setQuery] = useState("")
  const [term, setTerm] = useState("")
  const [moved, setMoved] = useState<Moved | null>(null)
  const inline = open && replaceFrom !== null
  const caret = field.current?.selectionStart ?? value.length
  const typed = inline ? typedAfter(value, replaceFrom, caret) : ""
  const search = inline ? typed : query
  useEffect(() => {
    const timer = setTimeout(() => setTerm(search.trim()), searchDelayMs)
    return () => clearTimeout(timer)
  }, [search])
  const found = useMentionableUsers(target, term, open)
  const options = offered(agents, users, found.users, search)
  const searching = found.searching || term !== search.trim()
  const step = inline
    ? inlineMentionStep({
        value,
        trigger: replaceFrom,
        caret,
        matching: options.length,
        searching: target !== null && searching,
      })
    : null
  const active = activeIndex(moved, typed, options.length)

  function close() {
    setQuery("")
    setMoved(null)
    onOpenChange(false)
  }

  function insert(option: MentionOption) {
    const element = field.current
    const start = replaceFrom ?? element?.selectionStart ?? value.length
    const end =
      replaceFrom === null
        ? (element?.selectionEnd ?? value.length)
        : typedMentionEnd(value, replaceFrom, element?.selectionStart ?? 0)
    const next = insertMention(value, start, end, onPick(option))
    onChange(next.value)
    requestAnimationFrame(() => {
      const target = field.current
      if (target === null) return
      target.focus()
      target.setSelectionRange(next.caret, next.caret)
    })
  }

  const stale = step !== null && !step.open
  const keys = useRef({ options, active, insert, close, typed, searching })
  useEffect(() => {
    keys.current = { options, active, insert, close, typed, searching }
  })
  useEffect(() => {
    if (stale) keys.current.close()
  }, [stale])
  useEffect(() => {
    const element = field.current
    if (!inline || element === null) return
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
  }, [inline, field])

  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.key === "Escape" && open) event.stopPropagation()
  }

  return (
    <Combobox<MentionOption>
      items={options}
      filter={null}
      value={null}
      open={open}
      highlightItemOnHover={!inline}
      inputValue={search}
      disabled={disabled}
      itemToStringLabel={(option) => option.label}
      onOpenChange={(next) => {
        if (!next) setQuery("")
        onOpenChange(next)
      }}
      onInputValueChange={(text, details) =>
        setQuery(details.reason === "item-press" ? "" : text)
      }
      onValueChange={(next) => {
        if (next !== null) insert(next)
      }}
    >
      <ComboboxTrigger
        aria-label="Mention a user or an agent"
        disabled={disabled}
        className={cn("[&>svg:last-child]:hidden", className)}
        onKeyDown={onKeyDown}
        render={<Button size="icon-sm" />}
      >
        <AtSignIcon aria-hidden="true" />
      </ComboboxTrigger>
      <ComboboxContent
        anchor={inline ? field : undefined}
        className={
          inline
            ? "w-[min(360px,var(--anchor-width))] data-[chips=true]:min-w-56"
            : "min-w-56"
        }
        finalFocus={field}
        initialFocus={!inline}
        onKeyDown={onKeyDown}
      >
        {inline ? null : (
          <ComboboxInput
            aria-label="Search users and agents"
            placeholder="Search users and agents"
            showTrigger={false}
          />
        )}
        <ComboboxEmpty>No one found</ComboboxEmpty>
        <ComboboxList>
          {(option: MentionOption, index: number) => (
            <ComboboxItem
              key={option.value}
              value={option}
              data-active={inline && index === active ? "" : undefined}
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
