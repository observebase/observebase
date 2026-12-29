import { useRef, useState } from "react"
import type { QueryKey } from "@tanstack/react-query"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import { mentionSpans } from "@/conversation/tokens"
import { useCoarsePointer } from "@/lib/coarse-pointer"
import { isModEnter, sendsOnEnter } from "@/lib/shortcuts"
import { cleanText } from "@/lib/user-text"
import { messageBoxClass } from "@/message-field/box-class"
import { MessageField } from "@/message-field/message-field"
import type { FieldKeyEvent, TextField } from "@/message-field/text-field"
import { maxPromptLength } from "@/revisions/queries"

import { MentionButton } from "./mention-button"
import { toDisplay, type MentionAgent, type MentionUser } from "./mentions"
import { useEditMessage } from "./thread-queries"
import { useInlineMention } from "./use-inline-mention"
import { useMentionPicks } from "./use-mention-picks"

const noAgents: readonly MentionAgent[] = []

export function EditMessageForm({
  message,
  users,
  target,
  queryKey,
  onClose,
}: {
  message: { id: string; body: string }
  users: readonly MentionUser[]
  target: string | null
  queryKey: QueryKey
  onClose: () => void
}) {
  const [shown] = useState(() => toDisplay(message.body))
  const [body, setBody] = useState(shown.text)
  const picks = useMentionPicks(shown.picks)
  const [error, setError] = useState<string | null>(null)
  const mention = useInlineMention()
  const textarea = useRef<TextField>(null)
  const coarse = useCoarsePointer()
  const edit = useEditMessage(queryKey)
  const text = cleanText(body)
  const wire = picks.wire(text)
  const busy = edit.isPending
  const tooLong = Array.from(wire).length > maxPromptLength

  function dismiss() {
    if (!busy) onClose()
  }

  function save() {
    if (busy || tooLong || text === "") return
    if (wire === message.body) {
      onClose()
      return
    }
    setError(null)
    edit.mutate(
      { messageId: message.id, body: wire },
      {
        onSuccess: onClose,
        onError: (failure) =>
          setError(
            problemText(failure, {
              fallback: "The comment could not be saved. Try again.",
            })
          ),
      }
    )
  }

  function onKeyDown(event: FieldKeyEvent, inField: boolean) {
    if (event.key === "Escape") {
      event.preventDefault()
      event.stopPropagation()
      dismiss()
    } else if (
      (isModEnter(event) && !event.nativeEvent.isComposing) ||
      (inField && sendsOnEnter(event, coarse))
    ) {
      event.preventDefault()
      event.stopPropagation()
      save()
    }
  }

  return (
    <form
      aria-label="Edit this comment"
      className="flex max-w-full flex-col gap-2 group-data-own/message:w-[32rem]"
      onSubmit={(event) => {
        event.preventDefault()
        save()
      }}
      onKeyDown={(event) => onKeyDown(event, false)}
    >
      <div className={messageBoxClass}>
        <MessageField
          field={textarea}
          label="Edit comment"
          rows={2}
          autoFocus
          value={body}
          marks={mentionSpans(body, picks.displays).map((span) => ({
            ...span,
            kind: "mention",
          }))}
          readOnly={busy}
          invalid={tooLong}
          onKeyDown={(event) => onKeyDown(event, true)}
          onChange={(value, caret) => {
            mention.typed(body, value, caret)
            setBody(value)
          }}
          textClassName="px-3 py-2 text-13 leading-relaxed"
          heightClassName="max-h-64"
        />
      </div>
      {tooLong ? (
        <p role="alert" className="text-xs text-destructive">
          Use at most {maxPromptLength} characters.
        </p>
      ) : null}
      {error === null ? null : (
        <p role="alert" className="text-xs text-destructive">
          {error}
        </p>
      )}
      <div className="flex flex-wrap items-center justify-end gap-2">
        <MentionButton
          agents={noAgents}
          users={users}
          target={target}
          onPick={picks.pick}
          field={textarea}
          value={body}
          onChange={setBody}
          open={mention.open}
          onOpenChange={mention.onOpenChange}
          replaceFrom={mention.replaceFrom}
          disabled={busy}
          className="mr-auto"
        />
        <Button
          type="button"
          variant="ghost"
          size="sm"
          aria-disabled={busy || undefined}
          onClick={dismiss}
        >
          Cancel
        </Button>
        <Button
          type="submit"
          size="sm"
          disabled={text === "" || tooLong}
          aria-disabled={busy || undefined}
        >
          Save
        </Button>
      </div>
    </form>
  )
}
