import { AuthorMark } from "@/components/author-mark"
import { markOf } from "@/lib/author"
import { cn } from "@/lib/utils"

import type { ChatMessage } from "./chat-messages"
import { clockTime } from "./message-model"

type Automated = NonNullable<ChatMessage["automated"]>

const triggerWords: Record<Automated["trigger"], string> = {
  event: "Started by an event",
  rule: "Started by a rule",
  schedule: "Started on a schedule",
  run_now: "Started with Run now",
}

const stateWords: Record<string, string> = {
  queued: "Queued",
  running: "Running",
  canceling: "Stopping",
  input_required: "Waiting for an answer",
  succeeded: "Finished",
  failed: "Failed",
  canceled: "Stopped",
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
  const state =
    automated.state === null ? undefined : stateWords[automated.state]
  const time = clockTime(message.created_at)
  return (
    <article
      data-request={message.id}
      aria-label={`${message.actor.label}, ${time}`}
      className={cn(
        "-mx-3 flex gap-2.5 rounded-card px-3 pt-1.5 pb-1",
        highlighted && "bg-muted"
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
