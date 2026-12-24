import type { QueryClient } from "@tanstack/react-query"
import { useRouterState } from "@tanstack/react-router"

import { chatQuery, useChat } from "@/chat/chats-queries"
import type { Crumb } from "@/shell/crumbs"

import { signalOf, signalPath, signalWord, type Signal } from "./signal"

export function prefetchChat(queryClient: QueryClient, chatId: string) {
  queryClient
    .query({ ...chatQuery(chatId), staleTime: 10_000 })
    .catch(() => undefined)
}

export function chatCrumbs(
  _params: Record<string, string | undefined>,
  signal: Signal | null
): Crumb[] {
  return signal === null
    ? [{ label: "Chats", to: "/chats" }]
    : [{ label: signalWord(signal), to: signalPath(signal) }]
}

const chatPathPattern = /^\/chats\/([^/]+)/

function chatIdOfPath(pathname: string): string | undefined {
  return chatPathPattern.exec(pathname)?.[1]
}

function usePathname(): string {
  return useRouterState({ select: (state) => state.location.pathname })
}

export function useChatRouteSignal(): Signal | null {
  const id = chatIdOfPath(usePathname())
  return signalOf(useChat(id).data?.chat.scope)
}

export function useNavPathname(): string {
  const pathname = usePathname()
  const signal = useChatRouteSignal()
  return signal === null ? pathname : signalPath(signal)
}
