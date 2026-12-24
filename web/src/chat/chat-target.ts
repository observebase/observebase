import type { Chat } from "./chats-queries"

export type ChatTarget =
  | { kind: "chat"; id: string }
  | { kind: "dashboard"; id: string; title: string | undefined }
  | { kind: "observation"; id: string }
  | { kind: "proposal"; id: string }

export function chatTarget(
  chat: Pick<Chat, "id" | "visibility" | "subject" | "dashboard_title">
): ChatTarget {
  const { kind, id } = chat.subject
  if (
    chat.visibility === "private" ||
    kind === "home" ||
    kind === "agent" ||
    id === null
  ) {
    return { kind: "chat", id: chat.id }
  }
  if (kind === "dashboard") {
    return { kind, id, title: chat.dashboard_title ?? undefined }
  }
  return { kind, id }
}
