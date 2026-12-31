import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react"
import type { Editor } from "@tiptap/core"

import {
  inlineKeyStep,
  matchingOptions,
  mentionOptions,
  usersOptions,
  type MentionOption,
} from "@/comments/mentions"
import { useMentionableAgents } from "@/comments/use-mentionable-agents"
import { useMentionableUsers } from "@/comments/use-mentionable-users"
import { cn } from "@/lib/utils"

import type { MentionMenu, MentionSearch } from "./mention-menu"

const searchDelayMs = 200
const gap = 4

export function MentionList({
  menu,
  editor,
  observationId,
}: {
  menu: MentionMenu
  editor: Editor
  observationId: string
}) {
  const search = useSyncExternalStore(menu.subscribe, menu.current)
  return search === null ? null : (
    <OpenList
      menu={menu}
      editor={editor}
      search={search}
      target={`observation:${observationId}`}
    />
  )
}

function useOptions(query: string, target: string) {
  const [term, setTerm] = useState(query)
  useEffect(() => {
    const timer = setTimeout(() => setTerm(query), searchDelayMs)
    return () => clearTimeout(timer)
  }, [query])
  const agents = useMentionableAgents(target)
  const found = useMentionableUsers(target, term, true)
  const options = [
    ...matchingOptions(mentionOptions([], agents), query),
    ...matchingOptions(usersOptions(found.users), query),
  ]
  return { options, searching: found.searching || term !== query }
}

function OpenList({
  menu,
  editor,
  search,
  target,
}: {
  menu: MentionMenu
  editor: Editor
  search: MentionSearch
  target: string
}) {
  const listId = useId()
  const list = useRef<HTMLUListElement>(null)
  const { query, place, pick } = search
  const { options, searching } = useOptions(query, target)
  const [moved, setMoved] = useState({ query, index: 0 })
  const active = moved.query === query ? moved.index : 0
  const chosen = options[active]

  useEffect(() =>
    menu.answerKeysWith((event) => {
      const step = inlineKeyStep({
        key: event.key,
        active,
        count: options.length,
        modified:
          event.shiftKey || event.metaKey || event.ctrlKey || event.altKey,
        searching,
      })
      if (step.kind === "pass" || step.kind === "close") return false
      if (step.kind === "move") setMoved({ query, index: step.index })
      if (step.kind === "pick") {
        const option = options[step.index]
        if (option !== undefined) pick(option)
      }
      return true
    })
  )

  useLayoutEffect(() => {
    const element = list.current
    const caret = place()
    if (element === null || caret === null) return
    const { width, height } = element.getBoundingClientRect()
    const below = caret.bottom + gap
    const fits = below + height <= window.innerHeight
    element.style.top = `${fits ? below : Math.max(gap, caret.top - gap - height)}px`
    element.style.left = `${Math.max(gap, Math.min(caret.left, window.innerWidth - width - gap))}px`
  })

  const activeId =
    chosen === undefined ? undefined : `${listId}-${chosen.value}`
  useEffect(() => {
    const field = editor.view.dom
    field.setAttribute("aria-controls", listId)
    if (activeId === undefined) field.removeAttribute("aria-activedescendant")
    else field.setAttribute("aria-activedescendant", activeId)
    return () => {
      field.removeAttribute("aria-controls")
      field.removeAttribute("aria-activedescendant")
    }
  }, [editor, listId, activeId])

  if (options.length === 0 && !searching) return null
  return (
    <ul
      ref={list}
      id={listId}
      role="listbox"
      aria-label="People and agents"
      className="fixed z-50 max-h-64 min-w-56 overflow-y-auto rounded-control border border-border bg-popover p-1 text-13 text-popover-foreground empty:hidden"
      onMouseDown={(event) => event.preventDefault()}
    >
      {options.map((option, index) => (
        <Option
          key={option.value}
          id={`${listId}-${option.value}`}
          option={option}
          active={index === active}
          onPick={() => pick(option)}
        />
      ))}
    </ul>
  )
}

function Option({
  id,
  option,
  active,
  onPick,
}: {
  id: string
  option: MentionOption
  active: boolean
  onPick: () => void
}) {
  const item = useRef<HTMLLIElement>(null)
  useEffect(() => {
    if (active) item.current?.scrollIntoView({ block: "nearest" })
  }, [active])
  return (
    <li
      ref={item}
      id={id}
      role="option"
      aria-selected={active}
      className={cn(
        "flex cursor-default items-center gap-4 rounded-chip px-2 py-1.5 hover:bg-accent",
        active && "bg-accent text-accent-foreground"
      )}
      onClick={onPick}
    >
      <span className="truncate">{option.label}</span>
      {option.hint === null ? null : (
        <span className="ml-auto text-xs text-muted-foreground">
          {option.hint}
        </span>
      )}
    </li>
  )
}
