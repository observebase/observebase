import { useEffect, useLayoutEffect, useRef, useState } from "react"
import { LockIcon, UsersIcon } from "lucide-react"

import { commandHints } from "@/chat/slash-commands"
import { couldNotLoad } from "@/lib/copy"
import { cn } from "@/lib/utils"

import { scopeOf } from "./scope"
import type { usePromptPicker } from "./use-prompt-picker"

type Props = {
  picker: ReturnType<typeof usePromptPicker>
  principalId: string
}

function emptyText(
  status: Props["picker"]["status"],
  hasPrompts: boolean
): string {
  if (status === "loading") return "Loading saved prompts..."
  if (status === "error") return `${couldNotLoad("saved prompts")}.`
  return hasPrompts ? "No saved prompts match." : "No saved prompts yet."
}

const popupGap = 6

const optionClass =
  "flex cursor-pointer items-center gap-3 px-3 py-[9px] aria-selected:bg-muted"

function GroupLabel({ children }: { children: string }) {
  return (
    <li
      role="presentation"
      aria-hidden="true"
      className="px-3 pt-[9px] pb-1.5 text-xs text-muted-foreground"
    >
      {children}
    </li>
  )
}

function usePopupAbove(shape: string) {
  const popup = useRef<HTMLDivElement>(null)
  const [above, setAbove] = useState(false)
  useLayoutEffect(() => {
    const host = popup.current?.parentElement
    if (popup.current === null || !host) return
    const rect = host.getBoundingClientRect()
    const below = window.innerHeight - rect.bottom
    const needed = popup.current.offsetHeight + popupGap
    setAbove(below < needed && rect.top > below)
  }, [shape])
  return { popup, above }
}

export function PromptPicker({ picker, principalId }: Props) {
  const { activeIndex, optionId, commands, matches, status, total } = picker
  const showMessage =
    commands.length === 0 && (status !== "ready" || matches.length === 0)
  const showPrompts = showMessage || matches.length > 0
  const message = emptyText(status, picker.hasPrompts)
  const { popup, above } = usePopupAbove(
    `${status}:${commands.length}:${matches.length}:${total}`
  )

  useEffect(() => {
    if (activeIndex < 0) return
    document
      .getElementById(optionId(activeIndex))
      ?.scrollIntoView({ block: "nearest" })
  }, [activeIndex, optionId])

  return (
    <div
      ref={popup}
      className={cn(
        "absolute inset-x-0 z-20 flex flex-col overflow-hidden rounded-card border bg-background",
        above ? "bottom-[calc(100%+6px)]" : "top-[calc(100%+6px)]"
      )}
    >
      <ul
        id={picker.listboxId}
        role="listbox"
        aria-label={
          commands.length === 0 ? "Saved prompts" : "Commands and saved prompts"
        }
        className="max-h-[296px] overflow-y-auto"
      >
        {commands.length === 0 ? null : <GroupLabel>Commands</GroupLabel>}
        {commands.map((command, index) => (
          <li
            key={command}
            id={optionId(index)}
            role="option"
            aria-selected={index === activeIndex}
            className={optionClass}
            onMouseDown={(event) => event.preventDefault()}
            onMouseMove={() => picker.setActive(index)}
            onClick={() => picker.fill(index)}
          >
            <span className="flex min-w-0 flex-1 flex-col">
              <span className="truncate text-13 font-medium">/{command}</span>
              <span className="truncate text-xs text-muted-foreground">
                {commandHints[command]}
              </span>
            </span>
          </li>
        ))}
        {showPrompts ? <GroupLabel>Saved prompts</GroupLabel> : null}
        {matches.map((prompt, position) => {
          const index = commands.length + position
          const scope = scopeOf(prompt, principalId)
          const ScopeIcon = scope.shared ? UsersIcon : LockIcon
          return (
            <li
              key={prompt.id}
              id={optionId(index)}
              role="option"
              aria-selected={index === activeIndex}
              className={optionClass}
              onMouseDown={(event) => event.preventDefault()}
              onMouseMove={() => picker.setActive(index)}
              onClick={() => picker.fill(index)}
            >
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="truncate text-13 font-medium">
                  {prompt.name}
                </span>
                <span className="truncate text-xs text-muted-foreground">
                  {prompt.body}
                </span>
              </span>
              <span className="flex flex-none items-center gap-[5px] text-xs text-muted-foreground">
                <ScopeIcon aria-hidden="true" className="size-3" />
                {scope.text}
              </span>
            </li>
          )
        })}
      </ul>
      {showMessage ? (
        <p className="px-3 py-2.5 text-13 text-muted-foreground">{message}</p>
      ) : null}
      {total > matches.length ? (
        <div className="border-t px-3 py-2 text-xs text-muted-foreground">
          {`Showing ${matches.length} of ${total}`}
        </div>
      ) : null}
    </div>
  )
}
