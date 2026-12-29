import { AuthorMark } from "@/components/author-mark"
import { markOf } from "@/lib/author"
import { cn } from "@/lib/utils"

import { runStateWord, type Automated } from "./automated-run"
import type { ChatMessage } from "./chat-messages"
import { clockTime } from "./message-model"

const triggerWords: Record<Automated["trigger"], string> = {
  event: "Started by an event",
  rule: "Started by a rule",
  schedule: "Started on a schedule",
  run_now: "Started with Run now",
}

export function HiddenRunRow({
  message,
  automated,
  highlighted,
}: {
  message: ChatMessage
  automated: Automated
  highlighted: boolean
}) {
  const state = runStateWord(automated)
  const time = clockTime(message.created_at)
  return (
    <article
      data-request={message.id}
      aria-label={`${message.actor.label}, ${time}`}
      className={cn(
        "-mx-3 flex gap-2.5 rounded-card px-3 pt-1.5 pb-1",
        highlighted && "point-out"
      )}
    >
      <div className="pt-px">
        <AuthorMark mark={markOf(message.actor)} />
      </div>
      <div className="min-w-0 flex-1">
        <div className="text-13 font-semibold">{message.actor.label}</div>
        <div className="text-sm leading-[1.55]">
          {triggerWords[automated.trigger]}
          {state === undefined ? null : ` · ${state}`}
        </div>
        <p className="text-13 text-muted-foreground">
          You can&apos;t see the result, because it is in an observation you
          can&apos;t open.
        </p>
        <time
          dateTime={message.created_at}
          className="text-11 text-muted-foreground"
        >
          {time}
        </time>
      </div>
    </article>
  )
}
