import type { ThreadWithMessages } from "@/comments/thread-queries"

export function countsAsThread({ messages }: ThreadWithMessages): boolean {
  return (
    messages.some((message) => message.is_root) &&
    messages.some((message) => !message.is_root || message.run != null)
  )
}

export function discussionCounts(threads: readonly ThreadWithMessages[]): {
  total: number
  unresolved: number
} {
  const shown = threads.filter(countsAsThread)
  return {
    total: shown.length,
    unresolved: shown.filter(({ thread }) => thread.status === "open").length,
  }
}
