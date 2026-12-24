import type { Chat } from "./chats-queries"

export function promptToSave(
  chat: Pick<Chat, "subject" | "last_turn">
): string | null {
  const turn = chat.last_turn
  if (chat.subject.kind !== "home" || turn === null || turn.investigation) {
    return null
  }
  return turn.prompt
}

export function savePromptButtonId(requestId: string): string {
  return `history-save-prompt-${requestId}`
}
