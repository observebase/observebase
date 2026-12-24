import { MessageSquareIcon } from "lucide-react"

import { plainTitle } from "@/comments/plain-title"
import type { ThreadWithMessages } from "@/comments/thread-queries"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { actorText } from "@/lib/author"
import { cn } from "@/lib/utils"
import { plainText } from "@/search/plain-text"

const markerClass = "absolute -top-3 right-3 z-10 px-1.5 tabular-nums"

function excerptOf(entry: ThreadWithMessages): string {
  const [root] = entry.messages
  return root === undefined
    ? "Thread"
    : `${actorText(root.actor)}: ${plainText(plainTitle(root.body)).slice(0, 60)}`
}

export function BlockThreadMarker({
  title,
  threads,
  highlighted,
  onOpen,
}: {
  title: string
  threads: readonly ThreadWithMessages[]
  highlighted: boolean
  onOpen: (threadId: string) => void
}) {
  const [first] = threads
  if (first === undefined) return null
  const label = `${threads.length} ${threads.length === 1 ? "thread" : "threads"} on ${title}`
  const className = cn(
    markerClass,
    highlighted && "bg-primary-container text-on-primary-container"
  )
  const content = (
    <>
      <MessageSquareIcon aria-hidden="true" className="size-3" />
      {threads.length}
    </>
  )
  if (threads.length === 1) {
    return (
      <Button
        variant="outline"
        size="xs"
        aria-label={label}
        className={className}
        onClick={() => onOpen(first.thread.id)}
      >
        {content}
      </Button>
    )
  }
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            variant="outline"
            size="xs"
            aria-label={label}
            className={className}
          />
        }
      >
        {content}
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="max-w-72 min-w-max">
        {threads.map((entry) => (
          <DropdownMenuItem
            key={entry.thread.id}
            onClick={() => onOpen(entry.thread.id)}
          >
            <span className="truncate">{excerptOf(entry)}</span>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
