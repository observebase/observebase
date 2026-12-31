import {
  useRef,
  type ComponentProps,
  type ReactNode,
  type RefObject,
} from "react"
import type { QueryKey } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { MessageSquareIcon } from "lucide-react"

import { EntryAction, EntryFrame, EntryMeta } from "@/activity/entry-frame"
import { OwnEntry } from "@/activity/own-entry"
import { AgentAnswerText } from "@/answers/agent-answer-text"
import { threadKeys } from "@/api/keys"
import { messageActionClass } from "@/chat/message-action-class"
import { isOwnMessage } from "@/chat/message-model"
import { MessageToolbar } from "@/chat/message-toolbar"
import { focusReplyIn } from "@/chat/thread/reply-focus"
import type { MentionUser } from "@/comments/mentions"
import { MessageReactions, ReactButton } from "@/comments/message-reactions"
import { MessageText } from "@/comments/message-text"
import { QuotedReply } from "@/comments/quoted-reply"
import { Button } from "@/components/ui/button"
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
import { actingLine, actorText, markOf } from "@/lib/author"

import { AnchorChip } from "./anchor-chip"
import {
  plainFromTheBubble,
  askedTitle,
  hasThreadLine,
  openingLine,
  staysOnItsBlock,
  type BlockRef,
} from "./discussion-model"
import {
  CommentThreadLine,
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
  thread: Thread | undefined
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
  messageActions: MessageActions | undefined
}

function blockIdOf(message: Message, thread: Thread | undefined) {
  if (message.block_id !== null) return message.block_id
  return message.is_root ? (thread?.panel_id ?? null) : null
}

type ThreadOpening = {
  onDashboard: boolean
  openThreadId: string | undefined
  onOpen: (threadId: string) => void
  onHover: ((threadId: string | null) => void) | undefined
}

function HomeThreadLine({
  opening: { onDashboard, openThreadId, onOpen, onHover },
  home,
  title,
  ...line
}: Pick<
  ComponentProps<typeof DiscussionThreadLine>,
  "title" | "state" | "runId" | "added"
> & {
  opening: ThreadOpening
  home: ThreadWithMessages
}) {
  const Line = onDashboard ? DashboardThreadLine : DiscussionThreadLine
  return (
    <Line
      {...line}
      entry={home}
      title={title}
      label={`Open thread: ${title}`}
      open={openThreadId === home.thread.id}
      onOpen={onOpen}
      onHover={onHover}
    />
  )
}

function SaidMessage({
  message,
  users,
  target,
  queryKey,
  anchorChip,
  answer,
  own,
  firstTools,
  moreTools,
}: Pick<Props, "message" | "users" | "target"> & {
  queryKey: QueryKey
  anchorChip: ReactNode
  answer: ReturnType<typeof shownAnswer>
  own: boolean
  firstTools: ReactNode
  moreTools: ReactNode
}) {
  return (
    <>
      {message.reply_to === null ? null : (
        <QuotedReply excerpt={message.reply_to.excerpt} />
      )}
      {anchorChip}
      {message.question != null ? (
        <>
          <QuestionSlot
            question={message.question}
            agent={message.actor.label}
          />
          <MessageToolbar at={message.created_at}>
            {firstTools}
            {moreTools}
          </MessageToolbar>
        </>
      ) : (
        <MessageText
          message={message}
          users={users}
          target={target}
          queryKey={queryKey}
          root={message.is_root}
          bodyHidden={answerCoversBody(message, answer)}
          own={own}
          copies={answer?.finding.markdown}
          firstTools={firstTools}
          moreTools={moreTools}
        />
      )}
    </>
  )
}

function AnswerBelow({
  message,
  answer,
  home,
  opening,
}: {
  message: Message
  answer: NonNullable<ReturnType<typeof shownAnswer>>
  home: ThreadWithMessages
  opening: ThreadOpening | null
}) {
  const { finding } = answer
  const runId = finding.agent_request_id
  if (opening === null || runId === null) {
    return (
      <RunAnswer
        from="from discussion"
        answer={answer}
        thread={home.thread}
        gate={{ kind: "allowed" }}
        builtinRunId={message.actor.run_id ?? null}
      />
    )
  }
  return (
    <>
      <div className="text-sm leading-[1.55]">
        <AgentAnswerText markdown={openingLine(finding.markdown)} />
      </div>
      <HomeThreadLine
        opening={opening}
        home={home}
        title={finding.title}
        state="done"
        runId={runId}
        added={finding.observation_id !== null}
      />
    </>
  )
}

function OnBlock({
  block,
  onShow,
}: {
  block: BlockRef
  onShow: (blockId: string) => void
}) {
  return (
    <EntryMeta>
      <span>On {block.title}</span>
      <EntryAction
        icon={null}
        aria-label={`Show ${block.title}`}
        onClick={() => onShow(block.id)}
      >
        Show
      </EntryAction>
    </EntryMeta>
  )
}

function isFocused(
  message: Message,
  focusedThreadId: string | undefined,
  openThreadId: string | undefined
): boolean {
  if (focusedThreadId === undefined) return false
  if (message.is_root && message.thread_id === openThreadId) return false
  return (
    message.id === focusedThreadId ||
    (message.is_root && message.thread_id === focusedThreadId)
  )
}

function openingOf(
  { blocks, openThreadId, onOpenThread }: Props,
  onDashboard: boolean
): ThreadOpening | null {
  const onOpen = blocks?.thread?.onOpen ?? onOpenThread
  if (onOpen === undefined) return null
  return { onDashboard, openThreadId, onOpen, onHover: blocks?.thread?.onHover }
}

function threadLineOf(
  { message, home }: Props,
  opening: ThreadOpening | null
): { hasLine: boolean; shownThreadId: string | undefined } {
  const needsLine =
    opening !== null && home !== undefined && hasThreadLine(home)
  return {
    hasLine: needsLine && message.is_root,
    shownThreadId: needsLine ? undefined : message.thread_id,
  }
}

function ReplyInThread({
  message,
  onOpen,
}: {
  message: Message
  onOpen: ThreadOpening["onOpen"]
}) {
  return (
    <Button
      type="button"
      size="icon-sm"
      aria-label={`Reply in thread to ${actorText(message.actor)}`}
      title="Reply in thread"
      className={messageActionClass}
      onClick={() => {
        focusReplyIn(message.thread_id)
        onOpen(message.thread_id)
      }}
    >
      <MessageSquareIcon aria-hidden="true" />
    </Button>
  )
}

function WaitingBelow({
  message,
  run,
  home,
  opening,
  hasLine,
}: {
  message: Message
  run: NonNullable<ReturnType<typeof unansweredRun>>
  home: ThreadWithMessages | undefined
  opening: ThreadOpening | null
  hasLine: boolean
}) {
  if (hasLine) return <RefreshWhenEnded run={run} />
  return (
    <WaitingRun
      run={run}
      agentName={askedAgentName(message, run)}
      thread={
        home === undefined || opening === null ? null : (
          <HomeThreadLine
            opening={opening}
            home={home}
            title={askedTitle(message.body)}
            state={threadDigest(home)?.state ?? "working"}
            runId={run.id}
          />
        )
      }
    />
  )
}

function AttachedLines({
  message,
  home,
  block,
  blocks,
  opening,
  onDashboard,
  hasLine,
  queryKey,
  addButton,
}: Pick<Props, "message" | "home" | "blocks"> & {
  block: BlockRef | undefined
  opening: ThreadOpening | null
  onDashboard: boolean
  hasLine: boolean
  queryKey: QueryKey
  addButton: RefObject<HTMLButtonElement | null>
}) {
  const lineNamesBlock = hasLine && home !== undefined && staysOnItsBlock(home)
  const showsBlock =
    !onDashboard && !(lineNamesBlock && home.thread.block_id === block?.id)
  return (
    <>
      {message.reactions.length === 0 ? null : (
        <MessageReactions
          messageId={message.id}
          reactions={message.reactions}
          queryKey={queryKey}
          addButton={addButton}
        />
      )}
      {hasLine && home !== undefined && opening !== null ? (
        <CommentThreadLine
          entry={home}
          blocks={blocks?.items ?? []}
          open={opening.openThreadId === home.thread.id}
          onOpen={opening.onOpen}
          onHover={opening.onHover}
          onShowWords={blocks?.thread?.onShowWords}
        />
      ) : null}
      {showsBlock && block !== undefined && blocks !== undefined ? (
        <OnBlock block={block} onShow={blocks.onShow} />
      ) : null}
    </>
  )
}

export function DiscussionMessage(props: Props) {
  const { message, verb, home, messages, users, target, blocks, zone } = props
  const { focusedThreadId, openThreadId, messageActions } = props
  const { principal } = useRouteContext({ from: "/_authed" })
  const addReaction = useRef<HTMLButtonElement>(null)
  const queryKey = threadKeys.list(target)
  const onDashboard = subjectOf(target)?.kind === "dashboard"
  const thread = home?.thread
  const answer = shownAnswer(message, thread)
  const blockId = blockIdOf(message, thread)
  const block = blocks?.items.find((item) => item.id === blockId)
  const opening = openingOf(props, onDashboard)
  const { hasLine, shownThreadId } = threadLineOf(props, opening)
  const waitingOn = unansweredRun(message, messages)
  const waiting =
    waitingOn === null ? null : (
      <WaitingBelow
        hasLine={hasLine}
        message={message}
        run={waitingOn}
        home={home}
        opening={opening}
      />
    )
  const firstTools = (
    <>
      <ReactButton
        messageId={message.id}
        reactions={message.reactions}
        queryKey={queryKey}
        label="Add a reaction"
        buttonRef={addReaction}
        size="icon-sm"
        className={messageActionClass}
      />
      {opening !== null && thread?.allowed_actions.includes("reply") ? (
        <ReplyInThread message={message} onOpen={opening.onOpen} />
      ) : null}
    </>
  )
  const own = isOwnMessage(message.actor, principal.id)
  const said = (
    <SaidMessage
      message={message}
      users={users}
      target={target}
      queryKey={queryKey}
      anchorChip={
        onDashboard && block !== undefined ? (
          <AnchorChip
            title={block.title}
            anchor={thread?.anchor ?? null}
            zone={zone}
            onShow={() => blocks?.onShow(block.id)}
          />
        ) : null
      }
      answer={answer}
      own={own}
      firstTools={firstTools}
      moreTools={messageActions?.(message, thread)}
    />
  )
  const attached = (
    <AttachedLines
      message={message}
      home={home}
      block={block}
      blocks={blocks}
      opening={opening}
      onDashboard={onDashboard}
      hasLine={hasLine}
      queryKey={queryKey}
      addButton={addReaction}
    />
  )
  const about = {
    verb,
    at: message.created_at,
    edited: message.edited_at !== null,
    shownThreadId,
    focused: isFocused(message, focusedThreadId, openThreadId),
  }

  if (own) {
    return (
      <OwnEntry
        {...about}
        verb={plainFromTheBubble(verb) ? undefined : verb}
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
      {answer === null || home === undefined ? null : (
        <AnswerBelow
          message={message}
          answer={answer}
          home={home}
          opening={opening}
        />
      )}
      {waiting}
      {answer === null && message.question == null ? (
        <FailedBelow message={message} />
      ) : null}
      {attached}
    </EntryFrame>
  )
}

function FailedBelow({ message }: { message: Message }) {
  const runId = message.actor.run_id
  return runId === null ? null : <FailedRun runId={runId} />
}
