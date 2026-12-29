import {
  useRef,
  type ComponentProps,
  type ReactNode,
  type RefObject,
} from "react"
import type { QueryKey } from "@tanstack/react-query"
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
  bodyHidden,
  tools,
}: Pick<Props, "message" | "users" | "target"> & {
  queryKey: QueryKey
  anchorChip: ReactNode
  bodyHidden: boolean
  tools: ReactNode
}) {
  return (
    <>
      {message.reply_to === null ? null : (
        <p className="border-l-2 pl-2 text-13 wrap-anywhere text-muted-foreground">
          {quotedText(message.reply_to.excerpt)}
        </p>
      )}
      {anchorChip}
      {message.question != null ? (
        <QuestionSlot question={message.question} agent={message.actor.label} />
      ) : (
        <MessageText
          message={message}
          users={users}
          target={target}
          queryKey={queryKey}
          root={message.is_root}
          bodyHidden={bodyHidden}
          tools={tools}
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

function opensBlockThread({ message, home, blocks }: Props): boolean {
  return (
    blocks?.thread !== undefined &&
    message.is_root &&
    home !== undefined &&
    staysOnItsBlock(home)
  )
}

function WaitingBelow({
  message,
  run,
  home,
  opening,
  isBlockThread,
}: {
  message: Message
  run: NonNullable<ReturnType<typeof unansweredRun>>
  home: ThreadWithMessages | undefined
  opening: ThreadOpening | null
  isBlockThread: boolean
}) {
  if (isBlockThread) return <RefreshWhenEnded run={run} />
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
  openThreadId,
  onDashboard,
  isBlockThread,
  queryKey,
  addButton,
}: Pick<Props, "message" | "home" | "blocks" | "openThreadId"> & {
  block: BlockRef | undefined
  onDashboard: boolean
  isBlockThread: boolean
  queryKey: QueryKey
  addButton: RefObject<HTMLButtonElement | null>
}) {
  const showsBlock =
    !onDashboard && !(isBlockThread && home?.thread.block_id === block?.id)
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
      {isBlockThread && home !== undefined && blocks?.thread !== undefined ? (
        <BlockThreadLine
          entry={home}
          blocks={blocks.items}
          open={openThreadId === home.thread.id}
          {...blocks.thread}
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
  const { focusedThreadId, openThreadId, onReply, messageActions } = props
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
  const blockId = blockIdOf(message, thread)
  const block = blocks?.items.find((item) => item.id === blockId)
  const isBlockThread = opensBlockThread(props)
  const opening = openingOf(props, onDashboard)
  const waitingOn = unansweredRun(message, messages)
  const waiting =
    waitingOn === null ? null : (
      <WaitingBelow
        isBlockThread={isBlockThread}
        message={message}
        run={waitingOn}
        home={home}
        opening={opening}
      />
    )
  const tools = (
    <>
      <ReactButton
        messageId={message.id}
        reactions={message.reactions}
        queryKey={queryKey}
        label="Add a reaction"
        buttonRef={addReaction}
        className="text-muted-foreground hover:text-foreground"
      />
      {actions}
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
      bodyHidden={answerCoversBody(message, answer)}
      tools={own ? undefined : tools}
    />
  )
  const attached = (
    <AttachedLines
      message={message}
      home={home}
      block={block}
      blocks={blocks}
      openThreadId={openThreadId}
      onDashboard={onDashboard}
      isBlockThread={isBlockThread}
      queryKey={queryKey}
      addButton={addReaction}
    />
  )
  const about = {
    verb,
    at: message.created_at,
    edited: message.edited_at !== null,
    shownThreadId: isBlockThread ? undefined : message.thread_id,
    focused: isFocused(message, focusedThreadId, openThreadId),
  }

  if (own) {
    return (
      <OwnEntry
        {...about}
        verb={plainFromTheBubble(verb) ? undefined : verb}
        actions={tools}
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
