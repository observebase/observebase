import { useCallback, useEffect, useMemo, useRef, useState } from "react"

import type { Message, ThreadWithMessages } from "@/comments/thread-queries"
import { actorText } from "@/lib/author"

import {
  discussionEntries,
  foldPageEdits,
  messagesOutsideThreads,
  type DiscussionChange,
} from "./discussion-model"

const noChanges: readonly DiscussionChange[] = []

export function useDiscussionRows({
  messages,
  threads,
  changes = noChanges,
  opensThreads,
  focusedThreadId,
}: {
  messages: readonly Message[]
  threads: readonly ThreadWithMessages[]
  changes: readonly DiscussionChange[] | undefined
  opensThreads: boolean
  focusedThreadId: string | undefined
}) {
  const entries = useMemo(
    () =>
      discussionEntries(
        opensThreads ? messagesOutsideThreads(threads) : messages,
        changes
      ),
    [messages, changes, threads, opensThreads]
  )
  const [resolvedShown, setResolvedShown] = useState(false)
  const focusedHome = useMemo(
    () =>
      threads.find(
        (entry) =>
          entry.thread.id === focusedThreadId ||
          entry.messages.some((message) => message.id === focusedThreadId)
      )?.thread.id,
    [threads, focusedThreadId]
  )
  const foldedThreads = useMemo(
    () =>
      new Set(
        threads
          .filter(
            (entry) =>
              entry.thread.status === "resolved" &&
              entry.thread.id !== focusedHome
          )
          .map((entry) => entry.thread.id)
      ),
    [threads, focusedHome]
  )
  const shown = useMemo(
    () =>
      foldPageEdits(
        entries.filter(
          (entry) =>
            entry.kind !== "message" ||
            resolvedShown ||
            !foldedThreads.has(entry.message.thread_id)
        )
      ),
    [entries, resolvedShown, foldedThreads]
  )
  const toggleResolved = useCallback(
    () => setResolvedShown((current) => !current),
    []
  )
  return {
    entries,
    shown,
    foldedCount: foldedThreads.size,
    resolvedShown,
    toggleResolved,
  }
}

export function useNewMessageNotice(
  messages: readonly Message[],
  isLoaded: boolean,
  readerId: string
) {
  const seen = useRef<Set<string> | null>(null)
  const [announcement, setAnnouncement] = useState({ text: "", count: 0 })
  useEffect(() => {
    if (!isLoaded) return
    if (seen.current === null) {
      seen.current = new Set(messages.map((message) => message.id))
      return
    }
    const known = seen.current
    const fresh = messages.filter((message) => !known.has(message.id))
    for (const message of fresh) known.add(message.id)
    const others = fresh.filter((message) => message.actor.id !== readerId)
    if (others.length === 0) return
    setAnnouncement((previous) => ({
      text: others
        .map((message) => `New message from ${actorText(message.actor)}`)
        .join(". "),
      count: previous.count + 1,
    }))
  }, [isLoaded, messages, readerId])
  return announcement
}
