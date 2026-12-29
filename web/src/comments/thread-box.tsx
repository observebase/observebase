import { useEffect } from "react"

import { clientNameFrom } from "@/activity/client-name"
import { useCommentAsk } from "@/conversation/comment-ask"
import { Composer } from "@/conversation/composer"
import {
  deliveryGate,
  threadPlace,
  type GateInput,
} from "@/conversation/delivery"
import { threadTargetOf } from "@/conversation/send-plan"
import { ThreadView } from "@/conversation/thread-view"
import { useComposer } from "@/conversation/use-composer"
import { cn } from "@/lib/utils"

import { useBoxSized } from "./canvas-box-grip"
import type { CanvasSubject } from "./canvas-host"
import { threadParticipants } from "./mentions"
import { useMarkThreadRead, type ThreadWithMessages } from "./thread-queries"

export function ThreadBox({
  entry,
  note = null,
  subject,
  panelTitle,
  gateInput,
  draft,
  scrolls = true,
}: {
  entry: ThreadWithMessages
  note?: string | null
  subject: CanvasSubject
  panelTitle: string | null
  gateInput: GateInput
  draft?: { value: string; onChange: (text: string) => void }
  scrolls?: boolean
}) {
  const { thread, messages } = entry
  const users = threadParticipants(messages.map((message) => message.actor))
  const canReply = thread.allowed_actions.includes("reply")
  const ask = useCommentAsk(subject, gateInput, {
    id: thread.id,
    agent: thread.agent,
    agentOff: thread.agent_off,
  })
  const model = useComposer({
    ask,
    subject,
    place: threadPlace(thread.id, thread),
    gate: gateInput,
    users,
    ...(draft === undefined ? {} : { draft }),
    onSent: () => undefined,
  })
  const gate = deliveryGate(gateInput, { to: "agent", visibleTo: "everyone" })
  const sized = useBoxSized()
  const { mutate: markRead } = useMarkThreadRead(threadTargetOf(subject))
  const unreadId = thread.unread ? thread.id : null
  useEffect(() => {
    if (unreadId !== null) markRead(unreadId)
  }, [unreadId, markRead])
  return (
    <div
      data-shown-thread={thread.id}
      className={cn(
        "flex flex-col gap-2 [&_[data-own]]:pt-1 [&_[data-own]]:pl-10",
        scrolls && "overflow-y-auto",
        scrolls && (sized ? "min-h-0 flex-auto" : "max-h-[min(32rem,70vh)]")
      )}
    >
      {note === null ? null : (
        <p className="text-xs text-muted-foreground">{note}</p>
      )}
      <ThreadView
        entry={entry}
        target={threadTargetOf(subject)}
        panelTitle={panelTitle}
        gate={gate}
        clientName={clientNameFrom(null)}
        onReplyHere={() => model.field.current?.focus()}
      />
      {canReply ? (
        <div className={cn(sized && "mt-auto")}>
          <Composer
            model={model}
            size="comment"
            label="Reply"
            formLabel="Reply in this thread"
            placeholder="Reply in this thread"
            runShown={(runId) =>
              messages.some(
                ({ run, actor }) => run?.id === runId || actor.run_id === runId
              )
            }
          />
        </div>
      ) : null}
    </div>
  )
}
