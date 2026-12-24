import { createFileRoute } from "@tanstack/react-router"

import { chatCrumbs, prefetchChat } from "@/signals/chat-signal"

export const Route = createFileRoute("/_authed/_shell/_chat/chats/$chatId/")({
  staticData: {
    crumbs: chatCrumbs,
    pageTitle: true,
    phoneHeader: true,
  },
  loader: ({ context, params }) =>
    prefetchChat(context.queryClient, params.chatId),
  component: () => null,
})
