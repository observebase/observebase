import {
  Fragment,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { feedPlace, showFeedPlace, type FeedKeeper } from "@/lib/feed-place"

import { nextDayStart, withDayBreaks } from "./day-label"
import { firstNewVersion, type TimelineEntry } from "./timeline-model"

const stickThresholdPx = 48

type OlderActivity = {
  available: boolean
  fetching: boolean
  error: string | null
  onLoad: () => void
}

type Props = {
  entries: readonly TimelineEntry[]
  loading: boolean
  error: boolean
  onRetry: () => void
  filtered: boolean
  older: OlderActivity
  renderEntry: (entry: TimelineEntry) => ReactNode
}

function scrollState(element: HTMLElement) {
  return { top: element.scrollTop, height: element.scrollHeight }
}

function scrollToEnd(element: HTMLElement) {
  element.scrollTop = element.scrollHeight
}

export function useStickToBottom(
  depsKey: string,
  list?: RefObject<HTMLElement | null>,
  place?: FeedKeeper,
  ownKey?: string
) {
  const [element, setElement] = useState<HTMLElement | null>(null)
  const nearBottom = useRef(true)
  const placedFeed = useRef<HTMLElement | null>(null)
  const last = useRef({ top: 0, height: 0 })
  const lastOwn = useRef(ownKey)

  useLayoutEffect(() => {
    if (element === null) return
    nearBottom.current = true
    placedFeed.current = null
    last.current = scrollState(element)
    const onScroll = () => {
      const feed = list?.current ?? null
      if (list !== undefined && (feed === null || !element.contains(feed))) {
        return
      }
      const { top, height } = scrollState(element)
      const personMovedUp =
        top < last.current.top && height === last.current.height
      last.current = { top, height }
      nearBottom.current =
        height - top - element.clientHeight <= stickThresholdPx ||
        (nearBottom.current && !personMovedUp)
      if (feed !== null) {
        place?.keep(nearBottom.current ? "end" : feedPlace(element, feed))
      }
    }
    element.addEventListener("scroll", onScroll, { passive: true })
    return () => element.removeEventListener("scroll", onScroll)
  }, [element, list, place])

  useLayoutEffect(() => {
    if (element === null) return
    const feed = list?.current ?? null
    if (feed !== null && feed !== placedFeed.current) {
      placedFeed.current = feed
      const kept = place?.kept()
      if (kept !== undefined) {
        showFeedPlace(element, feed, kept)
        nearBottom.current = kept === "end"
      }
    }
    if (lastOwn.current !== undefined && lastOwn.current !== ownKey) {
      nearBottom.current = true
    }
    lastOwn.current = ownKey
    if (nearBottom.current) scrollToEnd(element)
    last.current = scrollState(element)
  }, [element, depsKey, list, place, ownKey])

  useEffect(() => {
    if (element === null) return
    const resized = new ResizeObserver(() => {
      if (nearBottom.current) scrollToEnd(element)
    })
    resized.observe(element)
    const feed = list?.current ?? null
    if (feed !== null) resized.observe(feed)
    return () => resized.disconnect()
  }, [element, depsKey, list])

  return setElement
}

export function useToday(): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = setTimeout(
      () => setNow(Date.now()),
      nextDayStart(now) - Date.now()
    )
    return () => clearTimeout(timer)
  }, [now])
  return now
}

export function DayBreakRow({ label }: { label: string }) {
  return (
    <li
      data-day
      className="flex items-center gap-2 pt-3 pb-1 text-xs text-muted-foreground"
    >
      {label}
      <span aria-hidden="true" className="h-px flex-1 bg-border" />
    </li>
  )
}

function Message({ children, role }: { children: ReactNode; role?: "alert" }) {
  return (
    <div
      role={role}
      className="px-4 py-8 text-center text-13 text-muted-foreground"
    >
      {children}
    </div>
  )
}

export function TimelineList({
  entries,
  loading,
  error,
  onRetry,
  filtered,
  older,
  renderEntry,
}: Props) {
  const list = useRef<HTMLOListElement>(null)
  const loadButton = useRef<HTMLButtonElement>(null)
  const knownVersions = useRef<ReadonlySet<number> | null>(null)
  const { fetching } = older
  const today = useToday()

  useEffect(() => {
    const known = knownVersions.current
    if (known === null || fetching) return
    knownVersions.current = null
    const first = firstNewVersion(entries, known)
    if (first === null) return
    const active = document.activeElement
    const onBody = !active || active === document.body
    if (!onBody && active !== loadButton.current) return
    list.current
      ?.querySelector<HTMLElement>(`a[data-version="${first}"]`)
      ?.focus()
  }, [entries, fetching])

  const loadOlder = () => {
    knownVersions.current = new Set(
      entries.flatMap((entry) =>
        entry.kind === "version" ? [entry.version.version] : []
      )
    )
    older.onLoad()
  }

  if (loading) {
    return (
      <div aria-busy="true" className="flex flex-col gap-2 px-4 pt-1 pb-4">
        <span className="sr-only">Loading activity</span>
        <Skeleton className="h-16" />
        <Skeleton className="h-16" />
        <Skeleton className="h-16" />
      </div>
    )
  }
  if (error) {
    return (
      <Message role="alert">
        <p>{couldNotLoad("activity")}.</p>
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="mt-3"
          onClick={onRetry}
        >
          Retry
        </Button>
      </Message>
    )
  }
  if (entries.length === 0) {
    return (
      <Message>
        {filtered ? "No activity matches these filters." : "No activity yet."}
      </Message>
    )
  }
  return (
    <>
      {older.available ? (
        <div className="flex flex-wrap items-center justify-center gap-x-3 gap-y-2 px-4 pt-2">
          {older.error === null ? null : (
            <p role="alert" className="text-center text-xs text-destructive">
              {couldNotLoad("more activity")}: {older.error}
            </p>
          )}
          <Button
            ref={loadButton}
            type="button"
            variant="outline"
            size="sm"
            className="text-foreground"
            disabled={fetching}
            focusableWhenDisabled
            aria-busy={fetching}
            onClick={loadOlder}
          >
            Show more
          </Button>
        </div>
      ) : null}
      <ol
        ref={list}
        aria-label="Activity"
        className="flex flex-col px-4 pt-1 pb-4"
      >
        {withDayBreaks(entries, today).map((row) =>
          row.kind === "day" ? (
            <DayBreakRow key={row.key} label={row.label} />
          ) : (
            <Fragment key={row.entry.key}>{renderEntry(row.entry)}</Fragment>
          )
        )}
      </ol>
    </>
  )
}
