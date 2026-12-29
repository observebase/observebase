import { useNavigate } from "@tanstack/react-router"
import { toast } from "sonner"

import { chatLink } from "@/lib/links"
import type { Opens } from "@/conversation/send-plan"
import type { SentResult } from "@/conversation/use-composer"
import {
  describeSubmitError,
  useCreateObservebaseRequest,
  useCreatePending,
  type ObservebaseRequest,
} from "@/observebase/queries"

let startedChat: string | null = null

export function wasJustStarted(chatId: string): boolean {
  return startedChat === chatId
}

export function useOpenSent(append?: (request: ObservebaseRequest) => void) {
  const navigate = useNavigate()
  return async (request: ObservebaseRequest, opens: Opens) => {
    if (opens === "same" && append !== undefined) {
      append(request)
      return
    }
    const chatId = request.chat_id ?? request.id
    startedChat = chatId
    await navigate(chatLink(chatId))
  }
}

export function useSendExample() {
  const create = useCreateObservebaseRequest()
  const openSent = useOpenSent()

  async function send(prompt: string, dashboardId?: string) {
    try {
      const request = await create.mutateAsync(
        dashboardId === undefined
          ? { prompt, kind: "ask" }
          : { prompt, kind: "revise", dashboardId }
      )
      await openSent(request, "chat")
    } catch (cause) {
      toast.error(describeSubmitError(cause).message)
    }
  }

  return { send, pending: useCreatePending() }
}

export function useOpenSentTurn(
  append?: (request: ObservebaseRequest) => void
) {
  const open = useOpenSent(append)
  return (sent: SentResult) =>
    sent.via === "chat" ? open(sent.request, sent.opens) : undefined
}
