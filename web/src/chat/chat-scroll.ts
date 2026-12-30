import { useCallback, useEffect, useRef, useState, type RefObject } from "react"

import {
  feedPlace,
  showFeedPlace,
  type FeedKeeper,
  type FeedPlace,
} from "@/lib/feed-place"

const stickThreshold = 80
const awayThreshold = 160
const intentWindowMs = 1000
const clickWindowMs = 1000

function editable(target: EventTarget | null): boolean {
  return (
    target instanceof HTMLElement &&
    (target.isContentEditable ||
      target instanceof HTMLInputElement ||
      target instanceof HTMLTextAreaElement)
  )
}

function scrollParent(element: HTMLElement): HTMLElement | null {
  for (
    let parent = element.parentElement;
    parent !== null;
    parent = parent.parentElement
  ) {
    const overflow = getComputedStyle(parent).overflowY
    if (overflow === "auto" || overflow === "scroll") return parent
  }
  return null
}

function offsetIn(parent: HTMLElement, section: HTMLElement): number {
  const margin =
    (parseFloat(getComputedStyle(section).scrollMarginTop) || 0) +
    (parseFloat(getComputedStyle(parent).scrollPaddingTop) || 0)
  return (
    section.getBoundingClientRect().top -
    parent.getBoundingClientRect().top -
    margin
  )
}

function showSection(parent: HTMLElement, section: HTMLElement) {
  const offset = offsetIn(parent, section)
  const inView = offset >= 0 && offset <= parent.clientHeight / 2
  if (!inView) parent.scrollTop += offset
}

function followEnd(parent: HTMLElement, list: HTMLElement) {
  const end = parent.scrollHeight - parent.clientHeight
  const question = Array.from(
    list.querySelectorAll<HTMLElement>("[data-own]")
  ).at(-1)
  const newest = Array.from(list.children).slice(-2)
  const answerIsLast = newest.some((turn) => turn.contains(question ?? null))
  const top =
    question === undefined || !answerIsLast
      ? end
      : Math.min(end, parent.scrollTop + offsetIn(parent, question))
  if (top > parent.scrollTop) parent.scrollTop = top
}

export function useChatScroll(
  list: RefObject<HTMLElement | null>,
  target: string | null,
  { place, layout }: { place?: FeedKeeper | undefined; layout?: string } = {}
) {
  const pinned = useRef(false)
  const aimed = useRef<HTMLElement | undefined>(undefined)
  const restored = useRef<FeedPlace | undefined>(undefined)
  const scroller = useRef<HTMLElement | null>(null)
  const lastTarget = useRef<string | null>(null)
  const [away, setAway] = useState(false)

  useEffect(() => {
    const element = list.current
    if (element === null || target === null) return
    const parent = scrollParent(element)
    if (parent === null) return
    scroller.current = parent
    const below = () =>
      parent.scrollHeight - parent.scrollTop - parent.clientHeight
    const atEnd = () => below() <= stickThreshold
    const noteAway = () => setAway(below() > awayThreshold)
    let lastTop = parent.scrollTop
    let lastIntent = -Infinity
    let lastClick = -Infinity
    let wasAtEnd = false
    const userMoves = () => {
      aimed.current = undefined
      restored.current = undefined
      lastIntent = performance.now()
    }
    const userKeys = (event: KeyboardEvent) => {
      if (!editable(event.target)) userMoves()
    }
    const clicks = (event: MouseEvent) => {
      if (event.target === parent) return
      lastClick = performance.now()
      if (lastIntent !== -Infinity) lastIntent = lastClick - intentWindowMs
    }
    const keepPlace = () => place?.keep(feedPlace(parent, element))
    const measure = () => {
      if (!parent.contains(element)) return
      noteAway()
      const top = parent.scrollTop
      if (top === lastTop) return
      const byUser = performance.now() - lastIntent < intentWindowMs
      if (aimed.current !== undefined) pinned.current = false
      else if (atEnd()) pinned.current = true
      else if (byUser) pinned.current = false
      else if (
        pinned.current &&
        wasAtEnd &&
        performance.now() - lastClick < clickWindowMs
      ) {
        parent.scrollTop = parent.scrollHeight
      }
      wasAtEnd = atEnd()
      lastTop = parent.scrollTop
      keepPlace()
    }
    const aimsElsewhere =
      lastTarget.current !== null && lastTarget.current !== target
    lastTarget.current = target
    const kept = aimsElsewhere ? undefined : place?.kept()
    const section =
      target === "" || kept !== undefined
        ? undefined
        : Array.from(
            element.querySelectorAll<HTMLElement>("[data-request]")
          ).find((each) => each.dataset.request === target)
    aimed.current = section
    restored.current = kept === "end" ? undefined : kept
    if (kept !== undefined) showFeedPlace(parent, element, kept)
    else if (section === undefined) parent.scrollTop = parent.scrollHeight
    else showSection(parent, section)
    lastTop = parent.scrollTop
    pinned.current = section === undefined && atEnd()
    wasAtEnd = atEnd()
    keepPlace()
    parent.addEventListener("scroll", measure, { passive: true })
    parent.addEventListener("wheel", userMoves, { passive: true })
    parent.addEventListener("touchmove", userMoves, { passive: true })
    parent.addEventListener("pointerdown", userMoves)
    window.addEventListener("keydown", userKeys)
    window.addEventListener("click", clicks, true)
    let lastTurn = element.lastElementChild
    let lastHeight = lastTurn?.getBoundingClientRect().height ?? 0
    const observer = new ResizeObserver(() => {
      const last = element.lastElementChild
      const height = last?.getBoundingClientRect().height ?? 0
      const grew = last !== lastTurn || height > lastHeight
      lastTurn = last
      lastHeight = height
      const busy = element.querySelector('[aria-busy="true"]') !== null
      if (aimed.current !== undefined) showSection(parent, aimed.current)
      else if (restored.current !== undefined)
        showFeedPlace(parent, element, restored.current)
      else if (pinned.current && (grew || busy || lastIntent === -Infinity))
        followEnd(parent, element)
      noteAway()
    })
    observer.observe(element)
    return () => {
      parent.removeEventListener("scroll", measure)
      parent.removeEventListener("wheel", userMoves)
      parent.removeEventListener("touchmove", userMoves)
      parent.removeEventListener("pointerdown", userMoves)
      window.removeEventListener("keydown", userKeys)
      window.removeEventListener("click", clicks, true)
      observer.disconnect()
    }
  }, [list, target, place, layout])

  const pinToEnd = useCallback(() => {
    aimed.current = undefined
    restored.current = undefined
    pinned.current = true
    const parent = scroller.current
    if (parent !== null) parent.scrollTop = parent.scrollHeight
  }, [])

  return { pinToEnd, away }
}
