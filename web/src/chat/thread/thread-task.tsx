import { useId, useState } from "react"

import { MessageBody, noMentions } from "@/comments/message-body"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

import type { ChatMessage } from "../chat-messages"

const foldedRunes = 240

export function isLongTask(
  message: Pick<ChatMessage, "actor" | "body">
): boolean {
  const { actor, body } = message
  return (
    (actor.kind === "agent" || actor.run_id !== null || actor.agent !== null) &&
    body.length > foldedRunes
  )
}

export function ThreadTask({
  message,
}: {
  message: Pick<ChatMessage, "id" | "actor" | "body">
}) {
  const [shown, setShown] = useState(false)
  const bodyId = useId()
  return (
    <section
      aria-label="Task"
      data-request={message.id}
      className="mt-2 flex flex-col items-start gap-1 rounded-card border px-3 py-2 text-13"
    >
      <p className="text-xs text-muted-foreground">
        Task from {message.actor.label}
      </p>
      <div
        id={bodyId}
        className={cn("w-full leading-relaxed", !shown && "line-clamp-3")}
      >
        <MessageBody
          body={message.body}
          mentions={noMentions}
          markdown
          showsAddresses={message.actor.kind !== "user"}
        />
      </div>
      <Button
        type="button"
        variant="ghost"
        size="xs"
        aria-expanded={shown}
        aria-controls={bodyId}
        className="-ml-2 text-muted-foreground"
        onClick={() => setShown(!shown)}
      >
        {shown ? "Show less" : "Show all"}
      </Button>
    </section>
  )
}
