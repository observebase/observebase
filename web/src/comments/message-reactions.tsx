import { useRef, useState, type Ref, type RefObject } from "react"
import { SmilePlusIcon } from "lucide-react"
import type { QueryKey } from "@tanstack/react-query"

import { shownOnHoverClass } from "@/chat/message-action-class"
import { AuthorMark } from "@/components/author-mark"
import { Button } from "@/components/ui/button"
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { markOfParty } from "@/lib/author"
import { cn } from "@/lib/utils"

import { useReactToMessage, type Reaction } from "./reaction-queries"

const reactionChoices = ["👍", "👎", "❤️", "🎉", "👀", "🚀", "✅"] as const

function reactedBy(reaction: Reaction): string {
  const names = reaction.actors.map((actor) => actor.name)
  return names.length === 0 ? "" : `, ${names.join(", ")}`
}

function useReactions(
  messageId: string,
  reactions: readonly Reaction[],
  queryKey: QueryKey,
  afterRemoved: () => void
) {
  const react = useReactToMessage(queryKey)
  function set(emoji: string, on: boolean) {
    const reaction = reactions.find((entry) => entry.emoji === emoji)
    const removesChip = !on && reaction?.count === 1
    react.mutate(
      { messageId, emoji, on },
      { onSuccess: () => (removesChip ? afterRemoved() : undefined) }
    )
  }
  return { set }
}

export function ReactButton({
  messageId,
  reactions,
  queryKey,
  label = "React",
  open,
  onOpenChange,
  className,
  size = "icon-xs",
  buttonRef,
}: {
  messageId: string
  reactions: readonly Reaction[]
  queryKey: QueryKey
  label?: string
  open?: boolean
  onOpenChange?: (open: boolean) => void
  className?: string
  size?: "icon-xs" | "icon-sm"
  buttonRef?: Ref<HTMLButtonElement>
}) {
  const [own, setOwn] = useState(false)
  const picking = open ?? own
  const setPicking = onOpenChange ?? setOwn
  const { set } = useReactions(messageId, reactions, queryKey, () => {})
  return (
    <Popover open={picking} onOpenChange={setPicking}>
      <PopoverTrigger
        render={
          <Button
            ref={buttonRef}
            type="button"
            size={size}
            aria-label={label}
            title={label}
            className={cn("rounded-full", className)}
          />
        }
      >
        <SmilePlusIcon aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent
        align="start"
        aria-label="Reactions"
        className="w-auto flex-row gap-0.5 p-1"
      >
        {reactionChoices.map((emoji) => {
          const mine = reactions.some((r) => r.emoji === emoji && r.mine)
          return (
            <Button
              key={emoji}
              type="button"
              size="icon-sm"
              aria-pressed={mine}
              aria-label={mine ? `Remove ${emoji}` : `React with ${emoji}`}
              onClick={() => {
                set(emoji, !mine)
                setPicking(false)
              }}
            >
              <span aria-hidden="true">{emoji}</span>
            </Button>
          )
        })}
      </PopoverContent>
    </Popover>
  )
}

function Reactors({ reaction }: { reaction: Reaction }) {
  return (
    <ul className="flex flex-col gap-1">
      {reaction.actors.map((actor) => (
        <li
          key={`${actor.kind}:${actor.id}`}
          className="flex items-center gap-1.5"
        >
          <AuthorMark
            mark={markOfParty({
              kind: actor.kind,
              id: actor.id,
              name: actor.name,
            })}
            size={20}
          />
          <span>{actor.name}</span>
        </li>
      ))}
    </ul>
  )
}

export function MessageReactions({
  messageId,
  reactions,
  queryKey,
  addButton,
  atEnd = false,
}: {
  messageId: string
  reactions: readonly Reaction[]
  queryKey: QueryKey
  atEnd?: boolean
  addButton?: RefObject<HTMLButtonElement | null>
}) {
  const ownButton = useRef<HTMLButtonElement>(null)
  const { set } = useReactions(messageId, reactions, queryKey, () =>
    (addButton ?? ownButton).current?.focus()
  )

  return (
    <span className="flex flex-wrap items-center gap-1">
      {reactions.map((reaction) => (
        <Tooltip key={reaction.emoji}>
          <TooltipTrigger
            render={
              <Button
                type="button"
                variant="outline"
                size="xs"
                aria-pressed={reaction.mine}
                aria-label={`${reaction.count} reacted ${reaction.emoji}${reactedBy(reaction)}`}
                className={cn(
                  "rounded-full",
                  reaction.mine &&
                    "border-primary bg-primary-container text-on-primary-container"
                )}
                onClick={() => set(reaction.emoji, !reaction.mine)}
              />
            }
          >
            <span aria-hidden="true">{reaction.emoji}</span>
            <span className="tabular-nums">{reaction.count}</span>
          </TooltipTrigger>
          <TooltipContent side="top" className="items-start">
            <Reactors reaction={reaction} />
          </TooltipContent>
        </Tooltip>
      ))}
      {addButton === undefined ? (
        <ReactButton
          messageId={messageId}
          reactions={reactions}
          queryKey={queryKey}
          label="Add a reaction"
          buttonRef={ownButton}
          className={cn(shownOnHoverClass, atEnd && "order-first")}
        />
      ) : null}
    </span>
  )
}
