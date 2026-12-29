import { useCallback, useEffect, useMemo, useRef, useState } from "react"

import type {
  Message,
  ThreadWithMessages,
  useThreads,
} from "@/comments/thread-queries"
import { actorText } from "@/lib/author"

import {
  discussionEntries,
  discussionModel,
  foldPageEdits,
  staysOnItsBlock,
  threadAllowsReply,
  type DiscussionChange,
} from "./discussion-model"

const noChanges: readonly DiscussionChange[] = []

export function useReplying(
  { threads, canComment, isPending }: ReturnType<typeof useThreads>,
  quotedId: string | undefined
) {
  const [replyingTo, setReplyingTo] = useState<Message | null>(null)
  const replying =
    replyingTo !== null && threadAllowsReply(threads, replyingTo.thread_id)
      ? replyingTo
      : null
  if (replyingTo !== null && replying === null && !isPending) {
    setReplyingTo(null)
  }
  const {
    messages,
    posting: { thread: posting, canWrite },
  } = useMemo(
    () => discussionModel(threads, canComment, replying),
    [threads, canComment, replying]
  )
  const [repliedFocus, setRepliedFocus] = useState<string | undefined>()
  if (!isPending && quotedId !== undefined && quotedId !== repliedFocus) {
    const quoted =
      messages.find((message) => message.id === quotedId) ??
      messages.find(
        (message) => message.is_root && message.thread_id === quotedId
      )
    if (quoted !== undefined) {
      setRepliedFocus(quotedId)
      if (threadAllowsReply(threads, quoted.thread_id)) setReplyingTo(quoted)
    }
  }
  return { replying, setReplyingTo, messages, posting, canWrite }
}

export function useDiscussionRows({
  messages,
  threads,
  changes = noChanges,
  openBlockThreads,
  focusedThreadId,
}: {
  messages: readonly Message[]
  threads: readonly ThreadWithMessages[]
  changes: readonly DiscussionChange[] | undefined
  openBlockThreads: boolean
  focusedThreadId: string | undefined
}) {
  const entries = useMemo(() => {
    const onBlocks = new Map(
      threads
        .filter(({ thread }) => thread.block_id !== null)
        .map((entry) => [entry.thread.id, staysOnItsBlock(entry)])
    )
    const isInFeed = (message: Message) =>
      message.is_root ||
      onBlocks.get(message.thread_id) === undefined ||
      (onBlocks.get(message.thread_id) === false &&
        message.actor.run_id !== null)
    return discussionEntries(
      openBlockThreads ? messages.filter(isInFeed) : messages,
      changes
    )
  }, [messages, changes, threads, openBlockThreads])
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
