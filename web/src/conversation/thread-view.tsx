import { threadStatusChange } from "@/comments/thread-status"
import { useCallback, useRef, useState } from "react"
import { useRouteContext } from "@tanstack/react-router"
import {
  CheckIcon,
  ChevronDownIcon,
  ChevronUpIcon,
  ReplyIcon,
  RotateCcwIcon,
} from "lucide-react"

import {
  EntryAction,
  EntryFrame,
  EntryMeta,
  MetaState,
  ResolvedState,
} from "@/activity/entry-frame"
import { OwnEntry } from "@/activity/own-entry"
import { threadKeys } from "@/api/keys"
import { isOwnMessage } from "@/chat/message-model"
import { MessageText } from "@/comments/message-text"
import { QuestionSlot } from "@/question/question-slot"
import { threadParticipants, type MentionUser } from "@/comments/mentions"
import {
  useMarkThreadRead,
  useSetThreadStatus,
  type Message,
  type ThreadWithMessages,
} from "@/comments/thread-queries"
import { actingLine, markOf } from "@/lib/author"
import { arrivingClass, Fold } from "@/components/motion"

import type { AgentGate } from "./delivery"
import { RunAnswer, RunLine, RunLink, shownAnswer } from "./run-answer"
import {
  answerCoversBody,
  askedAgentName,
  panelText,
  replyCountText,
  threadStatus,
  unansweredRun,
} from "./thread-state"

function MessageRow({
  message,
  entry,
  target,
  users,
  arriving,
  gate,
}: {
  message: Message
  entry: ThreadWithMessages
  target: string
  users: readonly MentionUser[]
  arriving: boolean
  gate: AgentGate
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const answer = shownAnswer(message, entry.thread)
  const builtinRunId = message.actor.run_id ?? null
  const pending = unansweredRun(message, entry.messages)
  const waiting =
    pending === null ? null : (
      <RunLine run={pending} agentName={askedAgentName(message, pending)} />
    )
  const text =
    message.question != null ? (
      <QuestionSlot question={message.question} agent={message.actor.label} />
    ) : (
      <MessageText
        message={message}
        users={users}
        target={target}
        queryKey={threadKeys.list(target)}
        bodyHidden={answerCoversBody(message, answer)}
      />
    )
  if (isOwnMessage(message.actor, principal.id)) {
    return (
      <OwnEntry
        at={message.created_at}
        edited={message.edited_at !== null}
        className={arriving ? arrivingClass : undefined}
        below={waiting}
      >
        {text}
      </OwnEntry>
    )
  }
  return (
    <EntryFrame
      nested
      avatar={markOf(message.actor)}
      who={message.actor.label}
      acting={actingLine(message.actor)}
      at={message.created_at}
      edited={message.edited_at !== null}
      className={arriving ? arrivingClass : undefined}
    >
      {text}
      {builtinRunId === null || answer !== null ? null : (
        <p className="text-xs text-muted-foreground">
          <RunLink runId={builtinRunId} />
        </p>
      )}
      {answer === null ? null : (
        <RunAnswer
          from="from comment"
          answer={answer}
          thread={entry.thread}
          gate={gate}
          builtinRunId={builtinRunId}
        />
      )}
      {waiting}
    </EntryFrame>
  )
}

type Props = {
  entry: ThreadWithMessages
  target: string
  panelTitle: string | null
  gate: AgentGate
  clientName: string
  onReplyHere: () => void
}

export function ThreadView({
  entry,
  target,
  panelTitle,
  gate,
  clientName,
  onReplyHere,
}: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const { thread, messages } = entry
  const root = messages[0]
  const replies = messages.slice(1)
  const [expanded, setExpanded] = useState(false)
  const [firstSeen] = useState(
    () => new Set(messages.map((message) => message.id))
  )
  const replyButton = useRef<HTMLButtonElement>(null)
  const statusButton = useRef<HTMLButtonElement | null>(null)
  const toggleButton = useRef<HTMLButtonElement>(null)
  const setStatus = useSetThreadStatus(target)
  const markRead = useMarkThreadRead(target)
  const reading = useRef(false)
  const users = threadParticipants(messages.map((message) => message.actor))
  const allowed = thread.allowed_actions
  const canReply = allowed.includes("reply")
  const statusChange = threadStatusChange(thread)
  const canResolve = statusChange === "resolved"
  const canReopen = statusChange === "open"
  const resolved = thread.status === "resolved"
  const folded = resolved && !expanded
  const panelId = thread.panel_id
  const panel =
    panelId !== null && panelTitle !== null ? { title: panelTitle } : undefined

  const statusRef = useCallback((node: HTMLButtonElement | null) => {
    statusButton.current = node
    if (node === null) return
    return () => {
      statusButton.current = null
      if (document.activeElement === node) replyButton.current?.focus()
    }
  }, [])

  if (root === undefined) return null

  function readThread() {
    if (!thread.unread || reading.current) return
    reading.current = true
    markRead.mutate(thread.id, {
      onSettled: () => {
        reading.current = false
      },
    })
  }

  function replyHere() {
    if (folded) setExpanded(true)
    onReplyHere()
  }

  function toggleStatus() {
    if (setStatus.isPending) return
    const status = canReopen ? "open" : "resolved"
    setStatus.mutate(
      { threadId: thread.id, status },
      {
        onSuccess: () => {
          if (status === "open") {
            setExpanded(true)
            return
          }
          const focusedOnStatus =
            document.activeElement !== null &&
            document.activeElement === statusButton.current
          setExpanded(false)
          if (focusedOnStatus) toggleButton.current?.focus()
        },
      }
    )
  }

  const status = threadStatus(thread, gate, clientName)
  const pending = unansweredRun(root, messages)

  const text = (
    <MessageText
      message={root}
      users={users}
      target={target}
      queryKey={threadKeys.list(target)}
      root
      folded={folded}
    />
  )
  const below = (
    <>
      {folded || pending === null ? null : (
        <RunLine run={pending} agentName={askedAgentName(root, pending)} />
      )}
      {replies.length === 0 ? null : (
        <Fold open={!folded}>
          <ol className="mt-1 flex flex-col">
            {replies.map((reply) => (
              <MessageRow
                key={reply.id}
                message={reply}
                entry={entry}
                target={target}
                users={users}
                arriving={!firstSeen.has(reply.id)}
                gate={gate}
              />
            ))}
          </ol>
        </Fold>
      )}
      <EntryMeta>
        {status.kind === "resolved" ? (
          <ResolvedState text={status.text} />
        ) : status.text === null ? null : (
          <MetaState>{status.text}</MetaState>
        )}
        {folded && replies.length > 0 ? (
          <span>{replyCountText(replies.length)}</span>
        ) : null}
        <span className="flex flex-wrap items-center gap-0.5">
          {canReply ? (
            <EntryAction
              ref={replyButton}
              icon={<ReplyIcon aria-hidden="true" />}
              onClick={replyHere}
            >
              Reply
            </EntryAction>
          ) : null}
          {canResolve || canReopen ? (
            <EntryAction
              ref={statusRef}
              icon={
                canReopen ? (
                  <RotateCcwIcon aria-hidden="true" />
                ) : (
                  <CheckIcon aria-hidden="true" />
                )
              }
              aria-disabled={setStatus.isPending || undefined}
              aria-busy={setStatus.isPending || undefined}
              onClick={toggleStatus}
            >
              {canReopen ? "Reopen" : "Resolve"}
            </EntryAction>
          ) : null}
          {resolved ? (
            <EntryAction
              ref={toggleButton}
              icon={
                folded ? (
                  <ChevronDownIcon aria-hidden="true" />
                ) : (
                  <ChevronUpIcon aria-hidden="true" />
                )
              }
              aria-expanded={!folded}
              onClick={() => setExpanded(folded)}
            >
              {folded ? "Show thread" : "Hide thread"}
            </EntryAction>
          ) : null}
        </span>
      </EntryMeta>
    </>
  )
  const about = {
    verb: panelText(panelId, panelTitle),
    panel,
    at: root.created_at,
    edited: root.edited_at !== null,
    unread: thread.unread ? { onRead: readThread } : undefined,
  }

  if (isOwnMessage(root.actor, principal.id)) {
    return (
      <OwnEntry {...about} below={below}>
        {text}
      </OwnEntry>
    )
  }
  return (
    <EntryFrame
      avatar={markOf(root.actor)}
      who={root.actor.label}
      acting={actingLine(root.actor)}
      {...about}
    >
      {text}
      {below}
    </EntryFrame>
  )
}
