import { firstString } from "@/lib/search"

export type ChatOrigin = {
  chat?: string | undefined
  message?: string | undefined
  thread?: string | undefined
  chat_panel?: "open" | "closed" | undefined
}

const uuidPattern =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

function validId(value: unknown): string | undefined {
  const id = firstString(value)
  return id !== undefined && uuidPattern.test(id) ? id : undefined
}

export function validChatOrigin(raw: Record<string, unknown>): ChatOrigin {
  const chat = validId(raw.chat)
  const panel = firstString(raw.chat_panel)
  if (chat === undefined) {
    return {
      chat: undefined,
      message: undefined,
      thread: undefined,
      chat_panel: panel === "open" ? "open" : undefined,
    }
  }
  return {
    chat,
    message: validId(raw.message),
    thread: validId(raw.thread),
    chat_panel: panel === "closed" ? "closed" : undefined,
  }
}

export function chatPanelOpen(origin: ChatOrigin): boolean {
  return origin.chat === undefined
    ? origin.chat_panel === "open"
    : origin.chat_panel !== "closed"
}

export function chatPanelPatch(origin: ChatOrigin, open: boolean): ChatOrigin {
  const thread = open ? {} : { thread: undefined }
  if (open === (origin.chat !== undefined)) {
    return { ...thread, chat_panel: undefined }
  }
  return { ...thread, chat_panel: open ? "open" : "closed" }
}
