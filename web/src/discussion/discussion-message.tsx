import type { ReactNode } from "react"
import { useRouteContext } from "@tanstack/react-router"

import { EntryAction, EntryFrame, EntryMeta } from "@/activity/entry-frame"
import { OwnEntry } from "@/activity/own-entry"
import { AgentAnswerText } from "@/answers/agent-answer-text"
import { threadKeys } from "@/api/keys"
import { isOwnMessage } from "@/chat/message-model"
import type { MentionUser } from "@/comments/mentions"
import { MessageReactions } from "@/comments/message-reactions"
import { MessageText } from "@/comments/message-text"
import { QuestionSlot } from "@/question/question-slot"
import type {
  Message,
  Thread,
  ThreadWithMessages,
} from "@/comments/thread-queries"
import {
  answerCoversBody,
  RunAnswer,
  shownAnswer,
} from "@/conversation/run-answer"
import { subjectOf } from "@/conversation/send-plan"
import { askedAgentName, unansweredRun } from "@/conversation/thread-state"
import { actingLine, markOf } from "@/lib/author"

import { AnchorChip } from "./anchor-chip"
import { openingLine, quotedText, type BlockRef } from "./discussion-model"
import {
  BlockThreadLine,
  DashboardThreadLine,
  DiscussionThreadLine,
} from "./discussion-thread-line"
import { FailedRun, WaitingRun } from "./run-state"
import type { threadDigest } from "./thread-digest"

export type DiscussionBlocks = {
  items: readonly BlockRef[]
  noneLabel?: string
  anchor?: string | null
  onAnchorChange?: (blockId: string | null) => void
  onShow: (blockId: string) => void
  thread?: {
    onOpen: (threadId: string) => void
    onHover: (threadId: string | null) => void
    onShowWords?: (threadId: string) => void
  }
}

export type MessageActions = (
  message: Message,
  tools: { reply: (() => void) | null; thread: Thread | undefined }
) => ReactNode

type Props = {
  message: Message
  verb: string
  home: ThreadWithMessages | undefined
  messages: readonly Message[]
  users: readonly MentionUser[]
  target: string
  blocks: DiscussionBlocks | undefined
  zone: string | undefined
  digest: ReturnType<typeof threadDigest>
  focusedThreadId: string | undefined
  openThreadId: string | undefined
  onOpenThread: ((threadId: string) => void) | undefined
  onReply: () => void
  messageActions: MessageActions | undefined
}

function blockIdOf(message: Message, thread: Thread | undefined) {
  if (message.block_id !== null) return message.block_id
  return message.is_root ? (thread?.panel_id ?? null) : null
}

export function DiscussionMessage({
  message,
  verb,
  home,
  messages,
  users,
  target,
  blocks,
  zone,
  digest,
  focusedThreadId,
  openThreadId,
  onOpenThread,
  onReply,
  messageActions,
}: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const queryKey = threadKeys.list(target)
  const onDashboard = subjectOf(target)?.kind === "dashboard"
  const thread = home?.thread
  const actions = messageActions?.(message, {
    reply: thread?.allowed_actions.includes("reply") ? onReply : null,
    thread,
  })
  const answer = shownAnswer(message, thread)
  const waitingOn = unansweredRun(message, messages)
  const runId = answer?.finding.agent_request_id ?? null
  const blockId = blockIdOf(message, thread)
  const block = blocks?.items.find((item) => item.id === blockId)
  const blockThread =
    message.is_root && thread?.block_id != null ? blocks?.thread : undefined

  const waiting =
    waitingOn === null ? null : (
      <WaitingRun
        run={waitingOn}
        agentName={askedAgentName(message, waitingOn)}
      />
    )
  const said = (
    <>
      {message.reply_to === null ? null : (
        <p className="border-l-2 pl-2 text-13 wrap-anywhere text-muted-foreground">
          {quotedText(message.reply_to.excerpt)}
        </p>
      )}
      {!onDashboard || block === undefined ? null : (
        <AnchorChip
          title={block.title}
          anchor={thread?.anchor ?? null}
          zone={zone}
          onShow={() => blocks?.onShow(block.id)}
        />
      )}
      {message.question != null ? (
        <QuestionSlot question={message.question} agent={message.actor.label} />
      ) : (
        <MessageText
          message={message}
          users={users}
          target={target}
          queryKey={queryKey}
          root={message.is_root}
          bodyHidden={answerCoversBody(message, answer)}
        />
      )}
    </>
  )
  const attached = (
    <>
      {digest === null || home === undefined ? null : (
        <DashboardThreadLine
          entry={home}
          label={`Open thread: ${digest.title}`}
          open={openThreadId === home.thread.id}
          onOpen={onOpenThread}
          {...digest}
        />
      )}
      <MessageReactions
        messageId={message.id}
        reactions={message.reactions}
        queryKey={queryKey}
      />
      {blockThread === undefined || home === undefined ? null : (
        <BlockThreadLine
          entry={home}
          blocks={blocks?.items ?? []}
          open={openThreadId === home.thread.id}
          {...blockThread}
        />
      )}
      {onDashboard ||
      block === undefined ||
      (blockThread !== undefined && thread?.block_id === block.id) ? null : (
        <EntryMeta>
          <span>On {block.title}</span>
          <EntryAction
            icon={null}
            aria-label={`Show ${block.title}`}
            onClick={() => blocks?.onShow(block.id)}
          >
            Show
          </EntryAction>
        </EntryMeta>
      )}
    </>
  )
  const about = {
    verb,
    at: message.created_at,
    edited: message.edited_at !== null,
    focused:
      focusedThreadId !== undefined &&
      (message.id === focusedThreadId ||
        (message.is_root && message.thread_id === focusedThreadId)),
  }

  if (isOwnMessage(message.actor, principal.id)) {
    return (
      <OwnEntry {...about} actions={actions} after={attached} below={waiting}>
        {said}
      </OwnEntry>
    )
  }
  return (
    <EntryFrame
      {...about}
      avatar={markOf(message.actor)}
      who={message.actor.label}
      acting={actingLine(message.actor)}
    >
      {said}
      {answer === null ||
      home === undefined ||
      thread === undefined ? null : blocks?.thread !== undefined &&
        runId !== null ? (
        <>
          <DiscussionThreadLine
            entry={home}
            title={answer.finding.title}
            label={`Open thread: ${answer.finding.title}`}
            state="done"
            runId={runId}
            added={answer.finding.observation_id !== null}
            open={openThreadId === home.thread.id}
            {...blocks.thread}
          />
          <div className="text-sm leading-[1.55]">
            <AgentAnswerText markdown={openingLine(answer.finding.markdown)} />
          </div>
        </>
      ) : (
        <RunAnswer
          answer={answer}
          target={target}
          thread={thread}
          gate={{ kind: "allowed" }}
          builtinRunId={message.actor.run_id ?? null}
          actions={actions}
        />
      )}
      {waiting}
      {answer !== null ||
      message.question != null ||
      message.actor.run_id === null ? null : (
        <FailedRun runId={message.actor.run_id} />
      )}
      {attached}
      {actions && (answer === null || thread === undefined) ? (
        <span className="flex flex-wrap items-center gap-0.5">{actions}</span>
      ) : null}
    </EntryFrame>
  )
}
