import { ThreadBox } from "@/comments/thread-box"
import { plainTitle } from "@/comments/plain-title"
import { Button } from "@/components/ui/button"
import { plainText } from "@/search/plain-text"

import { useUnsentText } from "../unsent-text"
import { useMarginHost } from "./margin-context"
import type { ThreadNote } from "./margin-notes"
import { NoteByline } from "./note-byline"
import { SuggestedChange } from "./suggested-change"

function ShortThread({
  note,
  onOpen,
}: {
  note: ThreadNote
  onOpen: () => void
}) {
  const [root, ...replies] = note.entry.messages
  if (root === undefined) return null
  return (
    <button
      type="button"
      aria-expanded={false}
      className="w-full rounded-control text-left outline-none focus-visible:ring-2 focus-visible:ring-ring"
      onClick={onOpen}
    >
      <NoteByline actor={root.actor} at={root.created_at}>
        <span className="line-clamp-3 wrap-anywhere">
          {plainText(plainTitle(root.body))}
        </span>
        {replies.length === 0 ? null : (
          <span className="block text-xs text-muted-foreground">
            {replies.length === 1 ? "1 reply" : `${replies.length} replies`}
          </span>
        )}
      </NoteByline>
    </button>
  )
}

export function ThreadCard({
  note,
  isOpen,
  onOpen,
}: {
  note: ThreadNote
  isOpen: boolean
  onOpen: () => void
}) {
  const { subject, gate, onOpenThread } = useMarginHost()
  const { entry, suggestions, block } = note
  const draft = useUnsentText(`reply:${entry.thread.id}`)
  const changes = suggestions.map((suggestion) => (
    <SuggestedChange
      key={suggestion.id}
      suggestion={{ ...suggestion, thread_id: null }}
      block={block}
    />
  ))
  return (
    <div className="flex flex-col gap-2">
      {changes.length === 0 ? null : (
        <div className="flex flex-col gap-2 border-b pb-2">{changes}</div>
      )}
      {isOpen ? (
        <>
          <ThreadBox
            entry={entry}
            subject={subject}
            panelTitle={null}
            gateInput={gate}
            draft={draft}
            scrolls={false}
          />
          <Button
            variant="ghost"
            size="xs"
            className="self-start"
            onClick={() => onOpenThread(entry.thread.id)}
          >
            Open the thread
          </Button>
        </>
      ) : (
        <ShortThread note={note} onOpen={onOpen} />
      )}
    </div>
  )
}
