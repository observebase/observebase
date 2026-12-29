import {
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react"
import { ArrowLeftIcon, HistoryIcon, MessageSquareIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Count } from "@/components/ui/count"
import { Input } from "@/components/ui/input"
import { cn } from "@/lib/utils"
import { TopRowActions } from "@/shell/top-row-actions"

import { blockWriteProblem } from "./errors"
import {
  ObservationMenu,
  ShareButton,
  type RcaAction,
} from "./observation-menu"
import {
  useUpdateObservation,
  type Observation,
  type ObservationEnvelope,
} from "./queries"
import { ObservationByline, StateAction } from "./state-control"
import { plainTitle } from "@/comments/plain-title"
import { keptTitleNote } from "@/chat/shared-title"

export const titleType =
  "text-[28px] leading-9 font-semibold tracking-[-0.01em]"

type HeaderProps = {
  observation: Observation
  modeMenu: ReactNode
  saveRef: (node: HTMLElement | null) => void
  discussionShown: boolean
  threadCount: number
  discussionButtonRef: RefObject<HTMLButtonElement | null>
  onToggleDiscussion: () => void
  historyButtonRef: RefObject<HTMLButtonElement | null>
  onOpenHistory: () => void
  onMove: () => void
  moreButtonRef: RefObject<HTMLButtonElement | null>
  rca: RcaAction | null
}

function EditableTitle({
  observation,
  canEdit,
}: {
  observation: Observation
  canEdit: boolean
}) {
  const update = useUpdateObservation(observation.id)
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState(observation.title)
  const [problem, setProblem] = useState<string | null>(null)
  const settled = useRef(false)
  const returnFocus = useRef(false)
  const titleButton = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    if (!editing && returnFocus.current) {
      returnFocus.current = false
      titleButton.current?.focus()
    }
  }, [editing])

  function begin() {
    settled.current = false
    setDraft(observation.title)
    setProblem(null)
    setEditing(true)
  }

  function leave(focus: boolean) {
    settled.current = true
    returnFocus.current = focus
    setProblem(null)
    setEditing(false)
  }

  function commit(focus: boolean) {
    if (settled.current || update.isPending) return
    const next = draft.trim()
    if (next === "" || next === observation.title) {
      leave(focus)
      return
    }
    update.mutate(
      { title: next },
      {
        onSuccess: (envelope) => {
          leave(focus)
          const note = keptTitleNote(
            "observation",
            envelope.observation.chat_rename
          )
          if (note !== null) toast.info(note)
        },
        onError: (error) => setProblem(blockWriteProblem(error).text),
      }
    )
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === "Enter") {
      event.preventDefault()
      commit(true)
    } else if (event.key === "Escape") {
      event.preventDefault()
      event.stopPropagation()
      leave(true)
    }
  }

  if (!canEdit)
    return <h1 className={titleType}>{plainTitle(observation.title)}</h1>

  if (editing) {
    return (
      <div className="flex flex-col gap-1">
        <h1 className="contents">
          <Input
            aria-label="Title"
            autoFocus
            maxLength={200}
            value={draft}
            readOnly={update.isPending}
            aria-invalid={problem !== null}
            className={cn(titleType, "h-11 md:text-[28px] narrow:text-[28px]")}
            onChange={(event) => setDraft(event.target.value)}
            onKeyDown={onKeyDown}
            onBlur={() => commit(false)}
          />
        </h1>
        {problem === null ? null : (
          <p role="alert" className="text-sm text-destructive">
            {problem}
          </p>
        )}
      </div>
    )
  }

  return (
    <h1 className={titleType}>
      <button
        ref={titleButton}
        type="button"
        className="-mx-2 w-[calc(100%+1rem)] rounded-control px-2 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
        onClick={begin}
      >
        {plainTitle(observation.title)}
      </button>
    </h1>
  )
}

export function ObservationHeader({
  observation,
  modeMenu,
  saveRef,
  discussionShown,
  threadCount,
  discussionButtonRef,
  onToggleDiscussion,
  historyButtonRef,
  onOpenHistory,
  onMove,
  moreButtonRef,
  rca,
}: HeaderProps) {
  return (
    <TopRowActions>
      <span ref={saveRef} className="empty:hidden" />
      {modeMenu}
      <Button
        ref={discussionButtonRef}
        variant="ghost"
        size="sm"
        className="aria-pressed:bg-muted narrow:h-11"
        aria-pressed={discussionShown}
        onClick={onToggleDiscussion}
      >
        <MessageSquareIcon
          aria-hidden="true"
          className="hidden @max-[40rem]/top:block"
        />
        <span className="@max-[40rem]/top:sr-only">Discussion</span>
        {threadCount > 0 ? <Count value={threadCount} /> : null}
      </Button>
      <Button
        ref={historyButtonRef}
        size="icon-sm"
        className="narrow:size-11"
        aria-label="Version history"
        title="Version history"
        onClick={onOpenHistory}
      >
        <HistoryIcon aria-hidden="true" />
      </Button>
      <StateAction observation={observation} />
      <ShareButton observationId={observation.id} />
      <ObservationMenu
        observation={observation}
        onMove={onMove}
        moreButtonRef={moreButtonRef}
        rca={rca}
      />
    </TopRowActions>
  )
}

export function HistoryHeader({ onBack }: { onBack: () => void }) {
  return (
    <TopRowActions>
      <Button
        variant="outline"
        size="sm"
        className="narrow:h-11"
        onClick={onBack}
      >
        <ArrowLeftIcon aria-hidden="true" />
        Back to the page
      </Button>
    </TopRowActions>
  )
}

export function ObservationTitle({
  envelope,
  canEdit,
}: {
  envelope: ObservationEnvelope
  canEdit: boolean
}) {
  return (
    <div className="flex flex-col gap-3">
      <EditableTitle observation={envelope.observation} canEdit={canEdit} />
      <ObservationByline
        observation={envelope.observation}
        folder={envelope.folder}
      />
    </div>
  )
}
