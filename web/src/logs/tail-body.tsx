import {
  useCallback,
  useEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
  type ComponentProps,
  type UIEvent,
} from "react"

import { EmptyState } from "@/components/empty-state"
import { Button } from "@/components/ui/button"
import type { WireFrame } from "@/dashboards/queries"
import type { LogEntry } from "@/panels/logs/logs-model"

import {
  keysOf,
  oldestFirstTimes,
  rowCount,
  timesWhere,
  withoutKeys,
  type TailBuffer,
} from "./frames"
import { LogsResults } from "./logs-results"
import { useUserScroll } from "./user-scroll"
import {
  arrivalMarkMs,
  recentlyArrived,
  tailExpired,
  tailPaused,
  tailReceived,
  tailResumed,
  tailStarted,
  tailSinceText,
  tailStatusText,
  type TailState,
} from "./tail-state"
import { TailVolume } from "./tail-volume"
import { useElementSize } from "@/lib/use-element-size"
import { tailRows, type TailConnection } from "./use-live-tail"

type TailViewState = { tail: TailState; now: number }

type TailAction =
  | { type: "received"; keys: string[]; kept: ReadonlySet<string>; now: number }
  | { type: "paused"; now: number }
  | { type: "resumed"; now: number }
  | { type: "expired"; now: number }

function reduceTail(state: TailViewState, action: TailAction): TailViewState {
  switch (action.type) {
    case "received":
      return {
        tail: tailReceived(state.tail, action.keys, action.now, action.kept),
        now: action.now,
      }
    case "paused":
      return { ...state, tail: tailPaused(state.tail, action.now) }
    case "resumed":
      return { tail: tailResumed(state.tail, action.now), now: action.now }
    case "expired":
      return { ...state, tail: tailExpired(state.tail, action.now) }
  }
}

const bottomSlackPx = 8
const emptyKeys: ReadonlySet<string> = new Set()
const emptyTimes: ReadonlySet<number> = new Set()
const listSelector = "ul[data-logs-count]"

function capitalized(text: string): string {
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}`
}

function useTailMarks(tail: TailState, shown: WireFrame[]) {
  const marking = tail.arrivedAt
  const arrivedTimes = useMemo(
    () =>
      marking.size === 0
        ? emptyTimes
        : timesWhere(shown, (key) => recentlyArrived(tail, key)),
    [shown, marking, tail]
  )
  const isNew = useCallback(
    (entry: LogEntry) => entry.time !== null && arrivedTimes.has(entry.time),
    [arrivedTimes]
  )
  const since = tail.since
  const sinceTimes = useMemo(
    () =>
      since === null
        ? emptyTimes
        : timesWhere(shown, (key) => key === since.key),
    [shown, since]
  )
  const newSince = useMemo(
    () =>
      since === null || sinceTimes.size === 0
        ? undefined
        : {
            isFirst: (entry: LogEntry) =>
              entry.time !== null && sinceTimes.has(entry.time),
            label: tailSinceText(since.at),
          },
    [since, sinceTimes]
  )

  return { isNew, newSince }
}

function TailStopped({
  noun,
  cleared,
  onResume,
  onLeave,
}: {
  noun: string
  cleared: boolean
  onResume: () => void
  onLeave: () => void
}) {
  return (
    <EmptyState
      title="Live tail stopped"
      action={
        <div className="flex items-center gap-2">
          <Button type="button" variant="outline" size="sm" onClick={onResume}>
            Resume tail
          </Button>
          <Button type="button" variant="ghost" size="sm" onClick={onLeave}>
            Back to results
          </Button>
        </div>
      }
    >
      {cleared
        ? `You cleared the ${noun} it received.`
        : `No ${noun} arrived while it ran.`}
    </EmptyState>
  )
}

function JumpToNewest({
  pending,
  noun,
  onJump,
}: {
  pending: number
  noun: string
  onJump: () => void
}) {
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      aria-label={`${pending} new ${noun} arrived while paused. Jump to the newest and resume`}
      className="absolute bottom-3 left-1/2 -translate-x-1/2 bg-popover"
      onClick={onJump}
    >
      {`${pending.toLocaleString("en")} new ${noun}, jump to newest`}
    </Button>
  )
}

function TailNotes({
  paused,
  pending,
  noun,
  pendingNoun,
}: {
  paused: boolean
  pending: number
  noun: string
  pendingNoun: string
}) {
  return (
    <>
      <p className="shrink-0 border-t border-border px-3 py-1.5 text-xs text-muted-foreground">
        {paused
          ? `Paused because you scrolled up. Resume to follow new ${noun}. `
          : ""}
        {capitalized(noun)} older than 5 minutes drop off the top
      </p>
      <p aria-live="polite" className="sr-only">
        {paused && pending > 0
          ? `${pending} new ${pendingNoun} while paused`
          : ""}
      </p>
    </>
  )
}

export function TailBody({
  buffer,
  noun,
  connection,
  onResume,
  onLeave,
  results,
}: {
  buffer: TailBuffer
  noun: string
  connection: TailConnection
  onResume: () => void
  onLeave: () => void
  results: Omit<
    ComponentProps<typeof LogsResults>,
    | "frames"
    | "height"
    | "listTitle"
    | "orderLocked"
    | "onRendered"
    | "isMarked"
    | "isNew"
    | "newSince"
  >
}) {
  const {
    ref: regionRef,
    node: region,
    height,
  } = useElementSize<HTMLDivElement>()
  const [state, dispatch] = useReducer(reduceTail, buffer, (initial) => ({
    tail: tailStarted([...initial.keys]),
    now: initial.startedAt ?? 0,
  }))
  const [frozen, setFrozen] = useState<WireFrame[] | null>(null)
  const [cleared, setCleared] = useState(emptyKeys)
  const following = useRef(true)
  const latest = useRef(buffer.frames)

  useEffect(() => {
    latest.current = buffer.frames
    dispatch({
      type: "received",
      keys: buffer.added,
      kept: buffer.keys,
      now: Date.now(),
    })
  }, [buffer])

  const marking = state.tail.arrivedAt
  useEffect(() => {
    if (marking.size === 0) return
    const timer = setTimeout(
      () => dispatch({ type: "expired", now: Date.now() }),
      arrivalMarkMs
    )
    return () => clearTimeout(timer)
  }, [marking])

  const live = frozen ?? buffer.frames
  const shown = useMemo(() => withoutKeys(live, cleared), [live, cleared])
  const lines = rowCount(shown)
  const times = useMemo(() => oldestFirstTimes(buffer.frames), [buffer.frames])
  const { isNew, newSince } = useTailMarks(state.tail, shown)
  const scroller = useCallback(
    () =>
      region?.querySelector<HTMLElement>(listSelector)?.parentElement ?? null,
    [region]
  )
  const toBottom = useCallback(() => {
    const element = scroller()
    if (element) element.scrollTop = element.scrollHeight
  }, [scroller])
  const follow = useCallback(() => {
    if (following.current) toBottom()
  }, [toBottom])
  useEffect(follow)

  const userScroll = useUserScroll()

  function pause() {
    following.current = false
    setFrozen(latest.current)
    dispatch({ type: "paused", now: Date.now() })
  }

  function resume() {
    following.current = true
    setFrozen(null)
    dispatch({ type: "resumed", now: Date.now() })
    toBottom()
  }

  function onScroll(event: UIEvent<HTMLDivElement>) {
    const element = event.target
    if (
      !(element instanceof HTMLElement) ||
      !element.firstElementChild?.matches(listSelector)
    ) {
      return
    }
    const away = element.scrollHeight - element.scrollTop - element.clientHeight
    if (away > bottomSlackPx && following.current) {
      if (userScroll.recent()) pause()
    } else if (away <= bottomSlackPx && !following.current) resume()
  }

  const paused = state.tail.paused
  const pending = state.tail.pendingCount
  const singular = noun.slice(0, -1)
  const pendingNoun = pending === 1 ? singular : noun
  if (connection === "off" && lines === 0) {
    return (
      <TailStopped
        noun={noun}
        cleared={cleared.size > 0}
        onResume={onResume}
        onLeave={onLeave}
      />
    )
  }
  return (
    <>
      <div className="flex h-7 shrink-0 items-center justify-between gap-2 px-3 text-13 text-muted-foreground">
        <p>{`Newest ${lines.toLocaleString("en")} ${noun}, oldest at the top`}</p>
        <div className="flex items-center gap-1">
          {paused ? (
            <Button type="button" variant="ghost" size="xs" onClick={resume}>
              Resume
            </Button>
          ) : null}
          <Button
            type="button"
            variant="ghost"
            size="xs"
            aria-label="Clear the lines shown"
            onClick={() => setCleared(keysOf(live))}
          >
            Clear
          </Button>
        </div>
      </div>
      <p className="h-7 shrink-0 px-3 text-13 text-muted-foreground">
        {tailStatusText(
          buffer.startedAt ?? 0,
          buffer.received,
          tailRows,
          noun,
          connection
        )}
      </p>
      <TailVolume times={times} now={state.now} noun={noun} />
      <div
        ref={regionRef}
        className="relative min-h-0 flex-1"
        onScrollCapture={onScroll}
        {...userScroll.handlers}
      >
        {lines === 0 ? (
          <p className="p-3 text-13 text-muted-foreground">
            No {noun} yet. New {noun} appear here as they arrive.
          </p>
        ) : height > 0 ? (
          <LogsResults
            {...results}
            frames={shown}
            height={height}
            listTitle="Live tail, oldest first"
            orderLocked
            onRendered={follow}
            isNew={isNew}
            {...(newSince === undefined ? {} : { newSince })}
          />
        ) : null}
        {paused && pending > 0 ? (
          <JumpToNewest pending={pending} noun={pendingNoun} onJump={resume} />
        ) : null}
      </div>
      <TailNotes
        paused={paused}
        pending={pending}
        noun={noun}
        pendingNoun={pendingNoun}
      />
    </>
  )
}
