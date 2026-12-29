import { useRef, type ReactNode } from "react"
import { useRouteContext } from "@tanstack/react-router"

import { EntryAction, EntryFrame, EntryMeta } from "@/activity/entry-frame"
import { OwnEntry } from "@/activity/own-entry"
import { AgentAnswerText } from "@/answers/agent-answer-text"
import { threadKeys } from "@/api/keys"
import { isOwnMessage } from "@/chat/message-model"
import type { MentionUser } from "@/comments/mentions"
import { MessageReactions, ReactButton } from "@/comments/message-reactions"
import { MessageText } from "@/comments/message-text"
import { QuestionSlot } from "@/question/question-slot"
import type {
  Message,
  Thread,
  ThreadWithMessages,
} from "@/comments/thread-queries"
import { RunAnswer, shownAnswer } from "@/conversation/run-answer"
import { subjectOf } from "@/conversation/send-plan"
import {
  answerCoversBody,
  askedAgentName,
  unansweredRun,
} from "@/conversation/thread-state"
import { actingLine, markOf } from "@/lib/author"

import { AnchorChip } from "./anchor-chip"
import {
  plainFromTheBubble,
  askedTitle,
  openingLine,
  quotedText,
  staysOnItsBlock,
  type BlockRef,
} from "./discussion-model"
import {
  BlockThreadLine,
  DashboardThreadLine,
  DiscussionThreadLine,
} from "./discussion-thread-line"
import { FailedRun, RefreshWhenEnded, WaitingRun } from "./run-state"
import { threadDigest } from "./thread-digest"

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
  focusedThreadId,
  openThreadId,
  onOpenThread,
  onReply,
  messageActions,
}: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const addReaction = useRef<HTMLButtonElement>(null)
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
    message.is_root && home !== undefined && staysOnItsBlock(home)
      ? blocks?.thread
      : undefined

  const openHere = blocks?.thread?.onOpen ?? onOpenThread
  const HomeThreadLine = onDashboard
    ? DashboardThreadLine
    : DiscussionThreadLine
  const waiting =
    waitingOn === null ? null : blockThread !== undefined ? (
      <RefreshWhenEnded run={waitingOn} />
    ) : (
      <WaitingRun
        run={waitingOn}
        agentName={askedAgentName(message, waitingOn)}
        thread={
          home === undefined || openHere === undefined ? null : (
            <HomeThreadLine
              entry={home}
              title={askedTitle(message.body)}
              label={`Open thread: ${askedTitle(message.body)}`}
              state={threadDigest(home)?.state ?? "working"}
              runId={waitingOn.id}
              open={openThreadId === home.thread.id}
              onOpen={openHere}
              onHover={blocks?.thread?.onHover}
            />
          )
        }
      />
    )
  const react = (
    <ReactButton
      messageId={message.id}
      reactions={message.reactions}
      queryKey={queryKey}
      label="Add a reaction"
      buttonRef={addReaction}
      className="text-muted-foreground hover:text-foreground"
    />
  )
  const own = isOwnMessage(message.actor, principal.id)
  const tools = own ? undefined : (
    <>
      {react}
      {actions}
    </>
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
          tools={tools}
        />
      )}
    </>
  )
  const attached = (
    <>
      {message.reactions.length === 0 ? null : (
        <MessageReactions
          messageId={message.id}
          reactions={message.reactions}
          queryKey={queryKey}
          addButton={addReaction}
        />
      )}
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
  const holdsOpenThread = message.is_root && message.thread_id === openThreadId
  const about = {
    verb,
    at: message.created_at,
    edited: message.edited_at !== null,
    shownThreadId: blockThread === undefined ? message.thread_id : undefined,
    focused:
      !holdsOpenThread &&
      focusedThreadId !== undefined &&
      (message.id === focusedThreadId ||
        (message.is_root && message.thread_id === focusedThreadId)),
  }

  if (own) {
    return (
      <OwnEntry
        {...about}
        verb={plainFromTheBubble(verb) ? undefined : verb}
        actions={
          <>
            {react}
            {actions}
          </>
        }
        after={attached}
        below={waiting}
      >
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
      thread === undefined ? null : openHere !== undefined && runId !== null ? (
        <>
          <div className="text-sm leading-[1.55]">
            <AgentAnswerText markdown={openingLine(answer.finding.markdown)} />
          </div>
          <HomeThreadLine
            entry={home}
            title={answer.finding.title}
            label={`Open thread: ${answer.finding.title}`}
            state="done"
            runId={runId}
            added={answer.finding.observation_id !== null}
            open={openThreadId === home.thread.id}
            onOpen={openHere}
            onHover={blocks?.thread?.onHover}
          />
        </>
      ) : (
        <RunAnswer
          from="from discussion"
          answer={answer}
          thread={thread}
          gate={{ kind: "allowed" }}
          builtinRunId={message.actor.run_id ?? null}
        />
      )}
      {waiting}
      {answer !== null ||
      message.question != null ||
      message.actor.run_id === null ? null : (
        <FailedRun runId={message.actor.run_id} />
      )}
      {attached}
    </EntryFrame>
  )
}
