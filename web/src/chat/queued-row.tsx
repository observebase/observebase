import { useEffect, useId, useRef, useState } from "react"
import { PencilIcon, XIcon } from "lucide-react"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import { MessageBody, noMentions } from "@/comments/message-body"
import { refInputsOf, withContext } from "@/conversation/context-refs"
import { useSentChoice, withModelChoice } from "@/conversation/model-choice"
import { cleanText } from "@/lib/user-text"
import { messageBoxClass } from "@/message-field/box-class"
import { MessageField } from "@/message-field/message-field"
import type { TextField } from "@/message-field/text-field"
import { SendQueuedNowButton } from "@/observebase/request-actions"
import { maxPromptLength } from "@/prompts/rules"

import { messageActionClass } from "./message-action-class"
import {
  queuedTurnProblem,
  queuedView,
  useQueueTurn,
  useRemoveQueuedTurn,
  type QueuedTurn,
} from "./queued-turn"

function problemOf(error: unknown): string {
  return (
    queuedTurnProblem(error) ??
    problemText(error, { fallback: "The follow-up could not be changed." })
  )
}

export function QueuedTurnRow({
  chatId,
  queued,
  runningId,
  onHandBack,
}: {
  chatId: string
  queued: QueuedTurn
  runningId: string | undefined
  onHandBack?: (text: string) => void
}) {
  const view = queuedView(queued)
  const [editing, setEditing] = useState(false)
  const [text, setText] = useState(queued.prompt)
  const [problem, setProblem] = useState<string | null>(null)
  const queue = useQueueTurn()
  const remove = useRemoveQueuedTurn(chatId, queued.thread_id)
  const sentChoice = useSentChoice()
  const field = useRef<TextField | null>(null)
  const problemId = useId()
  const busy = queue.isPending || remove.isPending
  const editable = editing && view.changes
  const unsaved = useRef<string | null>(null)
  const handBack = useRef(onHandBack)
  const dismissed = useRef(false)

  useEffect(() => {
    handBack.current = onHandBack
    unsaved.current = editing && text !== queued.prompt ? text : null
  })

  useEffect(() => {
    if (!editable) return
    return () => {
      if (unsaved.current !== null) handBack.current?.(unsaved.current)
      unsaved.current = null
    }
  }, [editable])

  useEffect(
    () => () => {
      if (dismissed.current) handBack.current?.("")
    },
    []
  )

  function close() {
    unsaved.current = null
    setEditing(false)
    setProblem(null)
  }

  function save() {
    const prompt = cleanText(text)
    if (prompt === "") {
      setProblem("Write the follow-up, or remove it.")
      return
    }
    if (Array.from(prompt).length > maxPromptLength) {
      setProblem(`Use at most ${maxPromptLength} characters.`)
      return
    }
    queue.mutate(
      withModelChoice(
        {
          chatId,
          ...(queued.thread_id === null ? {} : { threadId: queued.thread_id }),
          prompt,
          kind: queued.kind,
          ...withContext(refInputsOf(queued.context)),
        },
        sentChoice()
      ),
      {
        onSuccess: close,
        onError: (error) => setProblem(problemOf(error)),
      }
    )
  }

  return (
    <section
      aria-label="Queued message"
      className="group/message flex min-w-0 flex-col items-end gap-1 pt-5 pl-24 text-13 narrow:pl-10"
    >
      {editable ? (
        <form
          className="flex w-full flex-col gap-2"
          onSubmit={(event) => {
            event.preventDefault()
            save()
          }}
        >
          <div className={messageBoxClass}>
            <MessageField
              field={field}
              label="Queued follow-up"
              value={text}
              rows={2}
              autoFocus
              readOnly={queue.isPending}
              invalid={problem !== null}
              attributes={
                problem === null ? {} : { "aria-describedby": problemId }
              }
              onChange={(value) => {
                setText(value)
                setProblem(null)
              }}
              onKeyDown={(event) => {
                if (event.key === "Escape") {
                  event.preventDefault()
                  close()
                }
              }}
              textClassName="px-3 py-2 text-sm leading-[1.55]"
              heightClassName="max-h-64"
            />
          </div>
          <div className="flex items-center justify-end gap-2">
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={queue.isPending}
              onClick={close}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              size="sm"
              disabled={queue.isPending}
              aria-busy={queue.isPending || undefined}
            >
              Save
            </Button>
          </div>
        </form>
      ) : (
        <>
          <div className="max-w-full rounded-card border border-dashed px-3.5 py-2 text-sm leading-[1.55] text-muted-foreground">
            <MessageBody body={queued.prompt} mentions={noMentions} markdown />
          </div>
          <div className="flex min-h-7 flex-wrap items-center justify-end">
            <span
              role="status"
              className="px-1.5 text-11 text-muted-foreground"
            >
              {view.kind === "Ask"
                ? view.state.word
                : `${view.state.word} · ${view.kind}`}
            </span>
            {view.changes ? (
              <>
                {runningId === undefined ? null : (
                  <SendQueuedNowButton
                    requestId={runningId}
                    onSend={() => {
                      dismissed.current = true
                    }}
                  />
                )}
                <Button
                  type="button"
                  size="icon-sm"
                  aria-label="Edit"
                  title="Edit"
                  className={messageActionClass}
                  disabled={busy}
                  onClick={() => {
                    setText(queued.prompt)
                    setProblem(null)
                    setEditing(true)
                  }}
                >
                  <PencilIcon aria-hidden="true" />
                </Button>
                <Button
                  type="button"
                  size="icon-sm"
                  aria-label="Remove"
                  title="Remove"
                  className={messageActionClass}
                  disabled={busy}
                  aria-busy={remove.isPending || undefined}
                  onClick={() => {
                    setProblem(null)
                    dismissed.current = true
                    remove.mutate(undefined, {
                      onError: (error) => {
                        dismissed.current = false
                        setProblem(problemOf(error))
                      },
                    })
                  }}
                >
                  <XIcon aria-hidden="true" />
                </Button>
              </>
            ) : null}
          </div>
        </>
      )}
      {problem === null ? null : (
        <p id={problemId} role="alert" className="text-xs text-status-critical">
          {problem}
        </p>
      )}
    </section>
  )
}
