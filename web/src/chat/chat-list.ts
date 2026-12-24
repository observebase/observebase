import type { Chat } from "./chats-queries"
import { noSubjectLabel, subjectLabel } from "./chat-rows"

export type ChatGroup = {
  key: string
  label: string
  chats: Chat[]
}

function groupOf(chat: Chat): { key: string; label: string } {
  const label = subjectLabel(chat) ?? noSubjectLabel
  if (chat.dashboard_id !== null) {
    return { key: `dashboard:${chat.dashboard_id}`, label }
  }
  if (chat.observation_id !== null) {
    return { key: `observation:${chat.observation_id}`, label }
  }
  return { key: "dashboard:none", label }
}

export function groupChats(chats: readonly Chat[]): ChatGroup[] {
  const pinned: Chat[] = []
  const byGroup = new Map<string, ChatGroup>()
  for (const chat of chats) {
    if (chat.pinned_at !== null) {
      pinned.push(chat)
      continue
    }
    const { key, label } = groupOf(chat)
    const group = byGroup.get(key)
    if (group === undefined) byGroup.set(key, { key, label, chats: [chat] })
    else group.chats.push(chat)
  }
  const groups = [...byGroup.values()]
  if (pinned.length === 0) return groups
  return [{ key: "pinned", label: "Pinned", chats: pinned }, ...groups]
}
