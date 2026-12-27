import {
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from "react"
import { Popover as PopoverPrimitive } from "@base-ui/react/popover"
import { BotIcon, MessageSquareIcon, PencilIcon } from "lucide-react"

import { plainTitle } from "@/comments/plain-title"
import { Button } from "@/components/ui/button"
import { useCanvasTool } from "@/dashboards/canvas-tools"
import { actorText } from "@/lib/author"
import { sameJson } from "@/lib/json"
import { cn } from "@/lib/utils"
import { plainText } from "@/search/plain-text"

import { blockTitle } from "../block-rows"
import { AgentEditCard } from "./agent-edit-card"
import { MarginProvider, type MarginHost } from "./margin-context"
import {
  groupIcons,
  stackCards,
  threadKey,
  type MarginNote,
  type Spot,
} from "./margin-notes"
import { useMarginStore } from "./margin-store"
import { measureNotes } from "./measure-notes"
import { SuggestedChange } from "./suggested-change"
import { ThreadCard } from "./thread-card"
import {
  clearWords,
  markClickOnWords,
  paintWords,
  wordsAt,
  type MarkedWords,
} from "./word-highlights"

const marginWidth = 290
const cardClass =
  "rounded-card border bg-card p-3 text-13 text-card-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"

function labelOf(note: MarginNote): string {
  const title = blockTitle(note.block)
  switch (note.kind) {
    case "thread": {
      const [root] = note.entry.messages
      const quote = note.entry.thread.anchor?.quote ?? ""
      return root === undefined
        ? `Comment on "${quote}"`
        : `Comment by ${actorText(root.actor)} on "${quote}": ${plainText(plainTitle(root.body)).slice(0, 80)}`
    }
    case "suggestion":
      return `Suggested change by ${actorText(note.suggestion.author)} to ${title}`
    case "agent-edit":
      return `Edit by ${note.edit.version.author.label} to ${title}`
  }
}

function NoteCard({
  note,
  isActive,
  onKeyDown,
}: {
  note: MarginNote
  isActive: boolean
  onKeyDown: (event: KeyboardEvent, note: MarginNote) => void
}) {
  const card = useRef<HTMLElement>(null)
  const takesFocus = useMarginStore(
    (state) => state.takesFocus && state.active === note.key
  )
  const { show, focused } = useMarginStore.getState()
  useEffect(() => {
    if (!takesFocus) return
    card.current?.focus({ preventScroll: true })
    card.current?.scrollIntoView({ block: "nearest" })
    focused()
  }, [takesFocus, focused])
  return (
    <article
      ref={card}
      tabIndex={-1}
      aria-label={labelOf(note)}
      data-note={note.key}
      className={cn(cardClass, "relative", isActive && "border-primary")}
      onKeyDown={(event) => onKeyDown(event, note)}
      onClick={() => {
        if (!isActive) show(note.key)
      }}
    >
      {note.kind === "thread" ? (
        <ThreadCard
          note={note}
          isOpen={isActive}
          onOpen={() => show(note.key, { focus: true })}
        />
      ) : note.kind === "suggestion" ? (
        <SuggestedChange suggestion={note.suggestion} block={note.block} />
      ) : (
        <AgentEditCard edit={note.edit} block={note.block} />
      )}
    </article>
  )
}

const icons = {
  thread: MessageSquareIcon,
  suggestion: PencilIcon,
  "agent-edit": BotIcon,
}

function NoteIcon({
  notes,
  top,
  renderCard,
  onEscape,
}: {
  notes: readonly [MarginNote, ...MarginNote[]]
  top: number
  renderCard: (note: MarginNote) => ReactNode
  onEscape: (note: MarginNote) => void
}) {
  const [first] = notes
  const isOpen = useMarginStore((state) =>
    notes.some(({ key }) => key === state.active)
  )
  const { show } = useMarginStore.getState()
  const Icon = icons[first.kind]
  return (
    <PopoverPrimitive.Root
      open={isOpen}
      onOpenChange={(open, { reason }) => {
        if (open) show(first.key, { focus: true })
        else if (reason === "escape-key") onEscape(first)
        else show(null)
      }}
    >
      <PopoverPrimitive.Trigger
        render={
          <Button
            variant="outline"
            size="icon-sm"
            className="absolute -right-5 tabular-nums narrow:-right-3"
            style={{ top }}
            aria-label={
              notes.length === 1
                ? labelOf(first)
                : `${notes.length} comments and suggestions here`
            }
          />
        }
      >
        {notes.length === 1 ? <Icon aria-hidden="true" /> : notes.length}
      </PopoverPrimitive.Trigger>
      <PopoverPrimitive.Portal>
        <PopoverPrimitive.Positioner
          side="bottom"
          align="end"
          sideOffset={6}
          collisionPadding={8}
          className="isolate z-40"
        >
          <PopoverPrimitive.Popup
            aria-label="Comments and suggestions"
            initialFocus={false}
            finalFocus={false}
            className="flex max-h-[70vh] w-80 max-w-[calc(100vw-16px)] flex-col gap-2 overflow-y-auto outline-none"
          >
            {notes.map(renderCard)}
          </PopoverPrimitive.Popup>
        </PopoverPrimitive.Positioner>
      </PopoverPrimitive.Portal>
    </PopoverPrimitive.Root>
  )
}

function noteForCaret(
  notes: readonly MarginNote[],
  words: readonly MarkedWords[]
): MarginNote | undefined {
  const selection = document.getSelection()
  const caret =
    selection === null || selection.rangeCount === 0
      ? null
      : selection.getRangeAt(0)
  const touched =
    caret === null
      ? undefined
      : words.find(
          ({ range }) =>
            range.startContainer.isConnected &&
            range.compareBoundaryPoints(Range.END_TO_START, caret) <= 0 &&
            range.compareBoundaryPoints(Range.START_TO_END, caret) >= 0
        )
  const from = document.activeElement?.matches("[data-block-id]")
    ? document.activeElement
    : (selection?.anchorNode?.parentElement ?? document.activeElement)
  const blockId = from?.closest<HTMLElement>("[data-block-id]")?.dataset.blockId
  return (
    notes.find(({ key }) => key === touched?.key) ??
    notes.find(({ block }) => block.id === blockId) ??
    notes[0]
  )
}

const noSpots: readonly Spot[] = []

export function PageMargin({
  notes,
  hasRoom,
  host,
  onPlaced,
  children,
}: {
  notes: readonly MarginNote[]
  hasRoom: boolean
  host: MarginHost
  onPlaced: (keys: readonly string[]) => void
  children: ReactNode
}) {
  const page = useRef<HTMLDivElement>(null)
  const margin = useRef<HTMLElement>(null)
  const words = useRef<MarkedWords[]>([])
  const [spots, setSpots] = useState(noSpots)
  const active = useMarginStore((state) => state.active)
  const posted = useCanvasTool((state) => state.postedThreadId)

  const measure = useEffectEvent(() => {
    if (page.current === null) return
    const measured = measureNotes(
      page.current,
      notes,
      (key) =>
        margin.current?.querySelector<HTMLElement>(
          `[data-note="${CSS.escape(key)}"]`
        )?.offsetHeight ?? 0
    )
    words.current = measured.words
    paintWords(measured.words, useMarginStore.getState().active)
    if (sameJson(measured.spots, spots)) return
    setSpots(measured.spots)
    onPlaced(measured.spots.map(({ key }) => key))
  })

  useLayoutEffect(() => measure(), [notes, hasRoom, active, spots])

  useEffect(() => {
    const content = page.current
    if (content === null) return
    let frame = 0
    const later = () => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(() => measure())
    }
    const changes = new MutationObserver(later)
    changes.observe(content, {
      childList: true,
      characterData: true,
      subtree: true,
    })
    const sizes = new ResizeObserver(later)
    sizes.observe(content)
    return () => {
      cancelAnimationFrame(frame)
      changes.disconnect()
      sizes.disconnect()
      clearWords()
    }
  }, [])

  useEffect(() => () => useMarginStore.getState().show(null), [])

  useEffect(() => {
    if (posted === null) return
    const key = threadKey(posted)
    if (!notes.some((note) => note.key === key)) return
    useMarginStore.getState().show(key)
    useCanvasTool.getState().settled(posted)
  }, [posted, notes])

  const placed = useMemo(
    () =>
      spots.flatMap((spot) => {
        const note = notes.find(({ key }) => key === spot.key)
        return note === undefined ? [] : [{ spot, note }]
      }),
    [spots, notes]
  )

  useEffect(() => {
    if (!hasRoom || margin.current === null) return
    const sizes = new ResizeObserver(() => measure())
    for (const card of margin.current.querySelectorAll("[data-note]")) {
      sizes.observe(card)
    }
    return () => sizes.disconnect()
  }, [placed, hasRoom])

  const goBack = useCallback(
    (note: MarginNote) => {
      useMarginStore.getState().show(null)
      host.onReturn(note.block.id)
    },
    [host]
  )

  function onCardKey(event: KeyboardEvent, note: MarginNote) {
    if (event.key !== "Escape" || event.defaultPrevented) return
    event.preventDefault()
    event.stopPropagation()
    goBack(note)
  }

  function onPageKey(event: KeyboardEvent) {
    if (event.key !== "F9" || !event.altKey) return
    const target = noteForCaret(
      placed.map(({ note }) => note),
      words.current
    )
    if (target === undefined) return
    event.preventDefault()
    useMarginStore.getState().show(target.key, { focus: true })
  }

  function onPageClick(event: MouseEvent) {
    if (document.getSelection()?.isCollapsed === false) return
    const key = wordsAt(words.current, event.clientX, event.clientY)
    if (key !== null) markClickOnWords(event.nativeEvent)
    if (key !== active) useMarginStore.getState().show(key)
  }

  const renderCard = (note: MarginNote) => (
    <NoteCard
      key={note.key}
      note={note}
      isActive={note.key === active}
      onKeyDown={onCardKey}
    />
  )
  const tops = stackCards(
    placed.map(({ spot }) => spot),
    active
  )
  const last = placed.at(-1)?.spot
  const bottom =
    last === undefined ? 0 : (tops.get(last.key) ?? 0) + last.height

  return (
    <MarginProvider value={host}>
      <div
        className="relative"
        style={hasRoom && bottom > 0 ? { minHeight: bottom } : undefined}
      >
        {placed.length === 0 ? null : (
          <p className="sr-only">
            Press Alt and F9 in the text to go to the comment or suggestion
            beside it, and Escape to come back
          </p>
        )}
        <div ref={page} onKeyDown={onPageKey} onClickCapture={onPageClick}>
          {children}
        </div>
        <aside
          ref={margin}
          aria-label="Comments and suggestions"
          hidden={placed.length === 0}
          className={cn(
            "print:hidden",
            hasRoom ? "absolute top-0 left-full ml-9" : "contents"
          )}
          style={hasRoom ? { width: marginWidth } : undefined}
        >
          {hasRoom
            ? placed.map(({ note }) => (
                <div
                  key={note.key}
                  className="absolute inset-x-0 transition-[top] duration-(--duration-fast) ease-out motion-reduce:transition-none"
                  style={{ top: tops.get(note.key) ?? 0 }}
                >
                  {renderCard(note)}
                </div>
              ))
            : groupIcons(placed.map(({ spot }) => spot)).map(
                ({ top, keys }) => {
                  const [first, ...rest] = placed.flatMap(({ note }) =>
                    keys.includes(note.key) ? [note] : []
                  )
                  return first === undefined ? null : (
                    <NoteIcon
                      key={first.key}
                      notes={[first, ...rest]}
                      top={top}
                      renderCard={renderCard}
                      onEscape={goBack}
                    />
                  )
                }
              )}
        </aside>
      </div>
    </MarginProvider>
  )
}
