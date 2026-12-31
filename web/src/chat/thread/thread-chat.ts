import { useQuery } from "@tanstack/react-query"

import { cardQuery } from "@/comments/thread-link-card"

export function useThreadChat(
  threadId: string | undefined,
  knownChatId: string | undefined
) {
  const card = useQuery({
    ...cardQuery("thread", threadId ?? ""),
    enabled: threadId !== undefined && knownChatId === undefined,
  })
  const chatId =
    knownChatId ?? card.data?.links.find((link) => link.kind === "chat")?.id
  return {
    chatId,
    missing: chatId === undefined && (card.isError || card.isSuccess),
  }
}
