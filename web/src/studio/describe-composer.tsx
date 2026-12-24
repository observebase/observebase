import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react"
import { useQueryClient } from "@tanstack/react-query"

import { NoAgentNote } from "@/chat/no-agent-note"
import { useRecall } from "@/chat/prompt-history"
import { useCoarsePointer } from "@/lib/coarse-pointer"
import { cn } from "@/lib/utils"
import { sendsOnEnter } from "@/lib/shortcuts"
import { agentInfoQuery, useAgentInfo } from "@/observebase/queries"
import { holdingText } from "@/conversation/composer"
import {
  ComposerSendButton,
  RecipientLine,
  composerFrameClass,
  composerFullTextClass,
  composerTextareaClass,
} from "@/conversation/composer-parts"
import {
  agentLoadOf,
  deliveryGate,
  ungated,
  type Delivery,
} from "@/conversation/delivery"
import { agentFailedText } from "@/conversation/use-composer"
import { observebaseAgentMark } from "@/lib/author"

type Props = {
  revising: boolean
  pending: boolean
  problem: string | null
  onSend: (request: string) => Promise<boolean>
  initialText?: string
  onTextChange?: (text: string) => void
  changing?: boolean
  focusToken?: number
}

const wording = {
  agent: {
    label: "Describe the agent",
    send: "Draft the agent",
    form: "Describe an agent",
    placeholder: "Describe the agent you want",
  },
  change: {
    label: "Describe the change",
    send: "Ask for the change",
    form: "Describe a change",
    placeholder: "Describe what should change",
  },
  revise: {
    label: "Ask for a change",
    send: "Ask for the change",
    form: "Change the draft",
    placeholder: "Ask for a change",
  },
  reviseChange: {
    label: "Ask for a change",
    send: "Ask for the change",
    form: "Change the draft",
    placeholder: "Ask for another modification",
  },
}
const toTheAgent: Delivery = { to: "agent", visibleTo: "me" }

export function DescribeComposer({
  revising,
  pending,
  problem,
  onSend,
  initialText = "",
  onTextChange,
  changing = false,
  focusToken = 0,
}: Props) {
  const errorId = useId()
  const field = useRef<HTMLTextAreaElement | null>(null)
  const coarse = useCoarsePointer()
  const queryClient = useQueryClient()
  const agent = useAgentInfo()
  const [text, setText] = useState(initialText)
  const history = useRecall("prompts", text, setText)
  const [unreachable, setUnreachable] = useState(false)
  const gate = deliveryGate(
    {
      ...ungated,
      agentAvailable: agent.data?.available,
      agentLoad: agentLoadOf(agent),
    },
    toTheAgent
  )
  const words =
    wording[
      revising
        ? changing
          ? "reviseChange"
          : "revise"
        : changing
          ? "change"
          : "agent"
    ]
  const held = gate.kind === "hold"
  const shownProblem = unreachable ? agentFailedText : problem

  useEffect(() => {
    if (focusToken > 0) field.current?.focus()
  }, [focusToken])

  useEffect(() => {
    onTextChange?.(text)
  }, [text, onTextChange])

  if (gate.kind === "no-model") return <NoAgentNote />

  async function send() {
    if (pending || held) return
    if (gate.kind === "unreachable") {
      setUnreachable(true)
      void queryClient.invalidateQueries({
        queryKey: agentInfoQuery().queryKey,
      })
      return
    }
    setUnreachable(false)
    if (await onSend(text)) {
      history.record(text)
      setText("")
    }
    field.current?.focus()
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (history.onKeyDown(event)) return
    if (!sendsOnEnter(event, coarse)) return
    event.preventDefault()
    void send()
  }

  return (
    <div className="flex w-full flex-col gap-1.5">
      <form
        aria-label={words.form}
        onSubmit={(event) => {
          event.preventDefault()
          void send()
        }}
        className={composerFrameClass}
      >
        <textarea
          ref={field}
          aria-label={words.label}
          aria-describedby={shownProblem === null ? undefined : errorId}
          aria-invalid={shownProblem !== null || undefined}
          value={text}
          rows={revising ? 1 : 3}
          placeholder={words.placeholder}
          autoFocus={initialText !== ""}
          readOnly={pending}
          enterKeyHint={coarse ? "enter" : "send"}
          onChange={(event) => {
            setText(event.target.value)
            history.stopBrowsing()
          }}
          onClick={history.stopBrowsing}
          onKeyDown={onKeyDown}
          className={cn(
            composerTextareaClass,
            composerFullTextClass,
            "max-h-60"
          )}
        />
        <div className="flex items-center justify-between gap-2 pt-1 pr-2 pb-2 pl-3">
          <RecipientLine
            recipient="Observer"
            mark={observebaseAgentMark}
            onlyYou
          />
          <ComposerSendButton
            label={words.send}
            empty={text.trim() === ""}
            disabled={pending || held}
            busy={pending}
          />
        </div>
      </form>
      <div className="flex flex-col gap-1 text-13">
        {held ? (
          <p role="status" className="text-xs text-muted-foreground">
            {holdingText}
          </p>
        ) : null}
        {shownProblem === null ? null : (
          <p id={errorId} role="alert" className="text-xs text-status-critical">
            {shownProblem}
          </p>
        )}
      </div>
    </div>
  )
}
