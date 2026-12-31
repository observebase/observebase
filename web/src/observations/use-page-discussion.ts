import { useCallback, useEffect, useRef, useState } from "react"

import { isReplyWantedIn } from "@/chat/thread/reply-focus"
import { useThreadChat } from "@/chat/thread/thread-chat"
import { threadLineOf } from "@/chat/thread/thread-line-element"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import type { ThreadWithMessages } from "@/comments/thread-queries"
import { editWidth, isNarrow } from "@/components/dock/card-width"
import { rightPanelMin } from "@/components/dock/panel-width"

import type { AskedAbout } from "./asked-about"
import { threadKey } from "./margin/margin-notes"
import { useMarginStore } from "./margin/margin-store"
import type { PageSidePanels } from "./page-side-panels"
import type { PageReveal } from "./use-page-reveal"

const askObserverText = "@observer "

type FocusTarget =
  "discussion" | "discussion-button" | "more-button" | { lineOf: string }

export function useNextFocus() {
  const discussionHeadingRef = useRef<HTMLHeadingElement>(null)
  const discussionButtonRef = useRef<HTMLButtonElement>(null)
  const moreButtonRef = useRef<HTMLButtonElement>(null)
  const next = useRef<FocusTarget | null>(null)
  const focusNext = useCallback((target: FocusTarget) => {
    next.current = target
  }, [])
  const moveFocus = useCallback(() => {
    const target = next.current
    next.current = null
    if (target === "discussion") discussionHeadingRef.current?.focus()
    if (target === "discussion-button") discussionButtonRef.current?.focus()
    if (target === "more-button") moreButtonRef.current?.focus()
    if (target !== null && typeof target === "object") {
      const line = threadLineOf(target.lineOf) ?? discussionHeadingRef.current
      line?.focus()
    }
  }, [])
  return {
    discussionHeadingRef,
    discussionButtonRef,
    moreButtonRef,
    focusNext,
    moveFocus,
  }
}

export type PageDiscussion = ReturnType<typeof usePageDiscussion>

export function usePageDiscussion({
  chatId: knownChatId,
  threads,
  focusedThreadId,
  onThreadChange,
  historyOpen,
  panels,
  placedNotes,
  onReveal,
  focus,
}: {
  chatId: string | null
  threads: readonly ThreadWithMessages[]
  focusedThreadId: string | undefined
  onThreadChange: (threadId: string | null) => void
  historyOpen: boolean
  panels: PageSidePanels
  placedNotes: readonly string[]
  onReveal: PageReveal["show"]
  focus: ReturnType<typeof useNextFocus>
}) {
  const { replaceAll } = panels
  const { focusNext, moveFocus } = focus
  const [isOpen, setIsOpen] = useState(false)
  const [hoveredThread, setHoveredThread] = useState<string | null>(null)
  const blockOfThread = (threadId: string | null | undefined) =>
    threads.find(({ thread }) => thread.id === threadId)?.thread.block_id ??
    null
  const openedBlockId = blockOfThread(focusedThreadId)
  const isShown = isOpen || focusedThreadId !== undefined
  const otherPanels = [panels.editing === null ? rightPanelMin : editWidth.min]
  const placement = useThreadPlacement({ otherPanels })
  const placementInPanel = useThreadPlacement({ otherPanels, inPlace: true })
  const { chatId } = useThreadChat(focusedThreadId, knownChatId ?? undefined)
  const thread =
    chatId === undefined || focusedThreadId === undefined || historyOpen
      ? null
      : { chatId, threadId: focusedThreadId }
  const threadBeside = isOpen && placement.at === "beside"
  const threadInPanel = threadBeside ? undefined : thread?.threadId

  useEffect(moveFocus, [moveFocus, isShown, historyOpen, threadInPanel])

  const showBlock = useCallback(
    (blockId: string, takesFocus: boolean) =>
      replaceAll(() => {
        if (isNarrow(window.innerWidth)) setIsOpen(false)
        onReveal(blockId, takesFocus)
      }),
    [replaceAll, onReveal]
  )
  const onShowBlock = useCallback(
    (blockId: string) => showBlock(blockId, true),
    [showBlock]
  )
  const onAdded = useCallback(
    (blockId: string) => showBlock(blockId, false),
    [showBlock]
  )
  const openThread = useCallback(
    (threadId: string) =>
      replaceAll(() => {
        const blockId = threads.find((entry) => entry.thread.id === threadId)
          ?.thread.block_id
        setHoveredThread(null)
        if (!threadBeside && !isReplyWantedIn(threadId)) focusNext("discussion")
        if (blockId !== null && blockId !== undefined) onReveal(blockId, false)
        onThreadChange(threadId)
      }),
    [threads, threadBeside, onThreadChange, replaceAll, onReveal, focusNext]
  )

  function showWords(threadId: string) {
    const blockId = blockOfThread(threadId)
    if (blockId === null) return
    showBlock(blockId, false)
    const key = threadKey(threadId)
    if (placedNotes.includes(key)) {
      useMarginStore.getState().show(key, { focus: true })
    }
  }

  function closeThread() {
    if (focusedThreadId !== undefined) onThreadChange(null)
  }

  function close() {
    focusNext(thread === null ? "discussion-button" : "discussion")
    setIsOpen(false)
    if (thread === null) closeThread()
  }

  function backFromThread() {
    if (focusedThreadId === undefined) return
    focusNext({ lineOf: focusedThreadId })
    setIsOpen(true)
    onThreadChange(null)
  }

  function toggle() {
    if (isShown && !panels.isAnyOpen) {
      focusNext("discussion-button")
      setIsOpen(false)
      closeThread()
      return
    }
    replaceAll(() => {
      focusNext("discussion")
      setIsOpen(true)
    })
  }

  return {
    isShown,
    setIsOpen,
    focusedThreadId,
    thread,
    threadBeside,
    threadInPanel,
    placement,
    threadPlacement: isOpen ? placement : placementInPanel,
    openedBlockId,
    highlightedBlockId: blockOfThread(hoveredThread) ?? openedBlockId,
    setHoveredThread,
    openThread,
    closeThread,
    backFromThread,
    onShowBlock,
    onAdded,
    showWords,
    close,
    toggle,
  }
}

export type PageQuestion = ReturnType<typeof usePageQuestion>

export function usePageQuestion(
  panels: PageSidePanels,
  discussion: PageDiscussion
) {
  const [draft, setDraft] = useState("")
  const [composerWanted, setComposerWanted] = useState(false)
  const [about, setAbout] = useState<AskedAbout | null>(null)

  function ask(subject: AskedAbout | null) {
    panels.replaceEditor(() => {
      panels.closeEditorAndPicker()
      panels.inspect.close()
      discussion.closeThread()
      setAbout(subject)
      setDraft((text) => (text.trim() === "" ? askObserverText : text))
      discussion.setIsOpen(true)
      setComposerWanted(true)
    })
  }

  return {
    ask,
    about,
    onAboutRemoved: () => setAbout(null),
    draft: { value: draft, onChange: setDraft },
    composerFocus: {
      wanted: composerWanted,
      onFocused: () => setComposerWanted(false),
    },
  }
}
