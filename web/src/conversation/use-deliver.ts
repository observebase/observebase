import { toast } from "sonner"

import { ApiError, sentence } from "@/api/errors"
import {
  useOpenThread,
  useApplySuggestedChange,
  useReplyToThread,
  type SentMessage,
} from "@/comments/thread-queries"
import { askZone } from "@/lib/preferences"
import {
  describeSubmitError,
  useCreateObservebaseTurn,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { useQueueTurn, type QueuedTurn } from "@/chat/queued-turn"

import { withContext } from "./context-refs"
import { useSentChoice, withModelChoice } from "./model-choice"
import { usePostChatMessage, type ChatPosted } from "./post-chat-message"
import { refusalText } from "./responder"
import {
  threadTargetOf,
  type Opens,
  type Send,
  type Subject,
} from "./send-plan"

export type SentResult =
  | { via: "thread"; sent: SentMessage }
  | {
      via: "chat"
      request: ObservebaseRequest
      opens: Opens
      delivery: ChatPosted["delivery"]
      agent: ChatPosted["agent"]
    }
  | { via: "posted"; posted: ChatPosted }
  | { via: "queued"; queued: QueuedTurn | null; dropped: number }

export type Failure = { text: string; invalid: boolean }

export function threadFailureText(error: unknown): Failure {
  if (error instanceof ApiError) {
    if (error.status === 422 && error.code === "unknown_panel") {
      return {
        text: "That panel no longer exists. Pick another target.",
        invalid: true,
      }
    }
    return error.status >= 500
      ? {
          text: "The message could not be sent right now. Try again.",
          invalid: false,
        }
      : { text: sentence(error.message), invalid: false }
  }
  return {
    text: "The message could not be sent. Check your connection and try again.",
    invalid: false,
  }
}

export function chatFailureText(error: unknown): Failure | null {
  const refused = refusalText(error)
  if (refused !== null) return { text: refused, invalid: false }
  const described = describeSubmitError(error)
  if (!described.inline) {
    toast.error(described.message)
    return null
  }
  return { text: described.message, invalid: described.invalid }
}

export function useDeliver(subject: Subject | null, timeZone?: string) {
  const zone = askZone(timeZone)
  const target = subject === null ? "" : threadTargetOf(subject)
  const openThread = useOpenThread(target)
  const replyToThread = useReplyToThread(target)
  const applyChange = useApplySuggestedChange(target)
  const createTurn = useCreateObservebaseTurn()
  const queueTurn = useQueueTurn()
  const postChat = usePostChatMessage()
  const choice = useSentChoice()

  async function deliver(send: Send, withModel = true): Promise<SentResult> {
    const sentChoice = () => (withModel ? choice() : {})
    switch (send.via) {
      case "thread.open":
        return {
          via: "thread",
          sent: await openThread.mutateAsync({
            body: send.body,
            to: send.to,
            clientId: send.clientId,
            panelId: send.panelId,
            blockId: send.blockId,
            anchor: send.anchor,
            timeZone: zone,
            context: send.context,
            ...sentChoice(),
          }),
        }
      case "thread.reply":
        return {
          via: "thread",
          sent: await replyToThread.mutateAsync({
            threadId: send.threadId,
            body: send.body,
            to: send.to,
            clientId: send.clientId,
            blockId: send.blockId,
            replyToId: send.replyToId,
            timeZone: zone,
            context: send.context,
            ...sentChoice(),
          }),
        }
      case "thread.apply":
        return {
          via: "thread",
          sent: await applyChange.mutateAsync({
            threadId: send.threadId,
            answerId: send.answerId,
          }),
        }
      case "chat.turn": {
        const started = await createTurn.mutateAsync(
          withModelChoice(
            {
              ...send.input,
              ...(timeZone === undefined ? {} : { timeZone }),
            },
            sentChoice()
          )
        )
        return {
          via: "chat",
          request: started.request,
          opens: send.opens,
          delivery: started.delivery,
          agent: started.agent,
        }
      }
      case "chat.post":
        return {
          via: "posted",
          posted: await postChat.mutateAsync({
            target: send.target,
            threadId: send.threadId,
            body: send.prompt,
            kind: send.kind,
            clientId: send.clientId,
            timeZone: zone,
            context: send.context,
          }),
        }
      case "chat.queue": {
        const chat = await queueTurn.mutateAsync(
          withModelChoice(
            {
              chatId: send.chatId,
              ...(send.threadId === undefined
                ? {}
                : { threadId: send.threadId }),
              prompt: send.prompt,
              kind: send.kind,
              ...withContext(send.context),
            },
            sentChoice()
          )
        )
        return {
          via: "queued",
          queued: chat.queued_turn,
          dropped: chat.context_dropped ?? 0,
        }
      }
    }
  }

  return {
    deliver,
    pending:
      openThread.isPending ||
      replyToThread.isPending ||
      applyChange.isPending ||
      createTurn.isPending ||
      postChat.isPending ||
      queueTurn.isPending,
  }
}
