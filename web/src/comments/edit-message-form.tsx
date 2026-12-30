import { useRef, useState } from "react"
import type { QueryKey } from "@tanstack/react-query"

import { problemText } from "@/api/errors"
import { mentionSpans } from "@/conversation/tokens"
import { cleanText } from "@/lib/user-text"
import { EditBox } from "@/message-field/edit-box"
import type { TextField } from "@/message-field/text-field"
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
  const edit = useEditMessage(queryKey)
  const text = cleanText(body)
  const wire = picks.wire(text)
  const busy = edit.isPending
  const tooLong = Array.from(wire).length > maxPromptLength

  function save() {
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

  return (
    <EditBox
      field={textarea}
      label="Edit comment"
      formLabel="Edit this comment"
      className="group-data-own/message:w-[32rem]"
      value={body}
      marks={mentionSpans(body, picks.displays).map((span) => ({
        ...span,
        kind: "mention",
      }))}
      busy={busy}
      problem={tooLong ? `Use at most ${maxPromptLength} characters.` : error}
      canSave={text !== "" && !tooLong}
      actions={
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
      }
      onChange={(value, caret) => {
        mention.typed(body, value, caret)
        setBody(value)
      }}
      onSave={save}
      onClose={onClose}
    />
  )
}
