import { Fragment, use, useEffect, useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { chatKeys } from "@/api/keys"
import { MessageReactions, ReactButton } from "@/comments/message-reactions"
import { MessageText } from "@/comments/message-text"
import { QuotedReply } from "@/comments/quoted-reply"
import { AuthorMark } from "@/components/author-mark"
import { BylineName } from "@/components/byline-name"
import { FeedSeparator } from "@/components/feed-separator"
import { LoadProblem } from "@/components/load-problem"
import {
  actingLine,
  keyAgentMark,
  markOf,
  customAgentMark,
  observebaseAgentMark,
} from "@/lib/author"
import { couldNotLoad } from "@/lib/copy"
import {
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { useFeedKeeper } from "@/lib/feed-place"

import {
  placeInChat,
  placeInSharedThread,
  type AnswerPlace,
} from "../answer-place"
import { useChatScroll } from "../chat-scroll"
import { CopyMessage } from "../copy-message"
import { InlineAnswer } from "../inline-answer"
import { messageActionClass } from "../message-action-class"
import { answerPlace, MessageToolbar } from "../message-toolbar"
import { ReplyToolsContext } from "../reply-tools"
import { RunMessageActions } from "../run-message-actions"
import { ChatMessageRow } from "../chat-message-row"
import { QueuedTurnRow } from "../queued-row"
import type { QueuedTurn } from "../queued-turn"
import { clockTime, isOwnMessage, liveRuns } from "../message-model"
import { OwnMessage } from "../own-message"
import { SaidBy } from "../said-by"
import { QuestionSlot } from "@/question/question-slot"
import type { ExplorerOrigin } from "@/signals/result-model"

import {
  answeredRun,
  answeringAgent,
  queuedLineText,
  replyRunStatus,
  runAuthorName,
  runCardAfter,
  threadWorking,
} from "./thread-model"
import { isLongTask, ThreadTask } from "./thread-task"
import {
  repliesUnreadable,
  type ThreadReply,
  type ThreadState,
} from "./use-thread"

type ReactedMessage = Pick<ThreadReply, "id" | "reactions">

function RunRow({
  runId,
  chatId,
  wokenAgent,
  at,
  group,
  origin,
  message,
  queryKey,
  onOpenTrace,
  onRerun,
}: {
  runId: string
  chatId: string
  wokenAgent: string | null
  at: AnswerPlace
  group: boolean
  origin: ExplorerOrigin
  message: ReactedMessage | undefined
  queryKey: readonly unknown[]
  onOpenTrace: (runId: string) => void
  onRerun: (next: ObservebaseRequest) => void
}) {
  const [picking, setPicking] = useState(false)
  const request = useQuery({
    ...observebaseRequestQuery(runId),
    retry: false,
  }).data
  if (request === undefined) return null
  const customAgent = request.scope?.custom_agent?.name ?? wokenAgent
  const name = runAuthorName(request.assigned_to?.name, customAgent)
  const mark =
    request.assigned_to !== null
      ? keyAgentMark(name)
      : customAgent === null
        ? observebaseAgentMark
        : customAgentMark(name)
  const startedAt = request.started_at ?? request.created_at
  return (
    <article
      aria-label={`${name}, ${clockTime(startedAt)}`}
      className="group/message relative -mx-3 flex gap-2.5 rounded-card px-3 pt-5 pb-1"
    >
      <SaidBy speaker={{ mark, name }} group={group}>
        <InlineAnswer
          runId={runId}
          runKind={request.kind}
          origin={origin}
          body=""
          at={at}
          stoppable={false}
          onOpenRun={() => onOpenTrace(runId)}
          onRetried={onRerun}
        />
        {message === undefined || message.reactions.length === 0 ? null : (
          <div className="mt-1.5">
            <MessageReactions
              messageId={message.id}
              reactions={message.reactions}
              queryKey={queryKey}
            />
          </div>
        )}
        {threadWorking(request) ? null : (
          <MessageToolbar
            at={startedAt}
            over={answerPlace(group)}
            shown={picking}
          >
            {message === undefined ? null : (
              <ReactButton
                messageId={message.id}
                reactions={message.reactions}
                queryKey={queryKey}
                open={picking}
                onOpenChange={setPicking}
                size="icon-sm"
                className={messageActionClass}
              />
            )}
            {request.finding == null ? null : (
              <CopyMessage body={request.finding.markdown} />
            )}
            <RunMessageActions
              chatId={chatId}
              runId={runId}
              onRerun={onRerun}
            />
          </MessageToolbar>
        )}
      </SaidBy>
    </article>
  )
}

function Reply({
  message,
  queued,
  queryKey,
}: {
  message: ThreadReply
  queued: boolean
  queryKey: readonly unknown[]
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const moreTools = use(ReplyToolsContext)
  const question = message.question ?? null
  const reactButton = useRef<HTMLButtonElement>(null)
  const reactions =
    message.reactions.length === 0 ? null : (
      <div className="mt-1.5">
        <MessageReactions
          messageId={message.id}
          reactions={message.reactions}
          queryKey={queryKey}
          addButton={reactButton}
        />
      </div>
    )
  const statusLine = queued ? (
    <p role="status" className="mt-1 text-13 text-muted-foreground">
      {queuedLineText}
    </p>
  ) : null
  const own = isOwnMessage(message.actor, principal.id)
  const said = (
    <>
      {message.reply_to === null ? null : (
        <QuotedReply excerpt={message.reply_to.excerpt} />
      )}
      <MessageText
        message={message}
        users={[]}
        target={null}
        queryKey={queryKey}
        own={own}
        firstTools={
          <ReactButton
            buttonRef={reactButton}
            messageId={message.id}
            reactions={message.reactions}
            queryKey={queryKey}
            label="Add a reaction"
            size="icon-sm"
            className={messageActionClass}
          />
        }
        moreTools={moreTools(message)}
      />
    </>
  )
  if (own) {
    return (
      <OwnMessage
        createdAt={message.created_at}
        after={
          <>
            {reactions}
            {statusLine}
          </>
        }
      >
        {said}
      </OwnMessage>
    )
  }
  return (
    <article
      aria-label={`${message.actor.label}, ${clockTime(message.created_at)}`}
      className="group/message relative flex gap-2.5 py-2.5"
    >
      <div className="pt-px">
        <AuthorMark mark={markOf(message.actor)} />
      </div>
      <div className="min-w-0 flex-1">
        <div className="flex items-baseline gap-2">
          <BylineName
            name={message.actor.label}
            acting={actingLine(message.actor)}
            className="text-13 font-semibold"
          />
          <time
            dateTime={message.created_at}
            className="text-xs text-muted-foreground"
          >
            {clockTime(message.created_at)}
          </time>
        </div>
        {question === null ? (
          said
        ) : (
          <QuestionSlot question={question} agent={message.actor.label} />
        )}
        {reactions}
        {statusLine}
      </div>
    </article>
  )
}

function PostedReply({
  chatId,
  message,
  paused,
  shownRunId,
  queryKey,
  at,
  origin,
  onOpenTrace,
  onRerun,
}: {
  chatId: string
  message: ThreadReply
  paused: boolean
  shownRunId: string | null
  queryKey: readonly unknown[]
  at: AnswerPlace
  origin: ExplorerOrigin
  onOpenTrace: (runId: string) => void
  onRerun: (next: ObservebaseRequest) => void
}) {
  const runId = answeredRun(message)
  const request = useQuery({
    ...observebaseRequestQuery(runId ?? ""),
    enabled: runId !== null,
    retry: false,
  }).data
  const runRow = (rowRunId: string, answer: ThreadReply | undefined) => (
    <RunRow
      runId={rowRunId}
      chatId={chatId}
      wokenAgent={answeringAgent(message)}
      at={at}
      group
      origin={origin}
      message={answer}
      queryKey={queryKey}
      onOpenTrace={onOpenTrace}
      onRerun={onRerun}
    />
  )
  if (runId !== null && request !== undefined) {
    return runRow(runId, message)
  }
  const status =
    paused || message.question != null ? null : replyRunStatus(message)
  return (
    <>
      <Reply
        message={message}
        queued={status === "queued"}
        queryKey={queryKey}
      />
      {status === "running" &&
      message.run != null &&
      message.run.id !== shownRunId
        ? runRow(message.run.id, undefined)
        : null}
    </>
  )
}

function ReplyCount({ count }: { count: number }) {
  if (count === 0) return null
  return (
    <FeedSeparator label={`${count} ${count === 1 ? "reply" : "replies"}`} />
  )
}

function ownWorkingRun(
  request: ObservebaseRequest | undefined,
  userId: string
): string | undefined {
  return request !== undefined &&
    threadWorking(request) &&
    request.requested_by.id === userId
    ? request.id
    : undefined
}

export function ThreadFeed({
  chatId,
  threadId,
  layout,
  state,
  queued,
  onHandBack,
  onOpenTrace,
  onRerun,
}: {
  chatId: string
  threadId: string
  layout: string
  state: ThreadState
  queued: QueuedTurn | null
  onHandBack: (text: string) => void
  onOpenTrace: (runId: string) => void
  onRerun: (next: ObservebaseRequest) => void
}) {
  const {
    root,
    cardId,
    request,
    posted,
    chatPosted,
    chatPostedTotal,
    replies,
  } = state
  const { principal } = useRouteContext({ from: "/_authed" })
  const running = ownWorkingRun(request, principal.id)
  const list = useRef<HTMLDivElement>(null)
  const count = posted.length + chatPostedTotal
  const [target, setTarget] = useState<string | null>(null)
  if (root !== undefined && replies.isLoaded && target === null) {
    setTarget(count === 0 ? root.id : "")
  }
  const place = useFeedKeeper(threadId)
  const { pinToEnd } = useChatScroll(list, target, { place, layout })
  const ownReply = [...chatPosted, ...posted].findLast((message) =>
    isOwnMessage(message.actor, principal.id)
  )?.id
  const sent = queued?.updated_at ?? ownReply
  const lastSent = useRef<string | undefined | null>(null)
  useEffect(() => {
    if (!replies.isLoaded) return
    if (lastSent.current !== null && lastSent.current !== sent) pinToEnd()
    lastSent.current = sent
  }, [replies.isLoaded, sent, pinToEnd])
  if (root === undefined) return null
  const queryKey = chatKeys.thread(chatId, threadId)
  const cardAfter = runCardAfter([...chatPosted, ...posted], cardId)
  const live = liveRuns(chatPosted, cardId)
  const paused = new Set(
    posted.flatMap(({ question }) =>
      question?.state === "open" ? [question.run_id] : []
    )
  )
  const origin = { chat: chatId, message: root.id }
  const group = state.sharedThread !== undefined
  const at =
    state.sharedThread === undefined
      ? placeInChat(chatId, threadId, state.chat?.subject)
      : placeInSharedThread(state.sharedThread)
  const runCard =
    cardId === null ? null : (
      <RunRow
        runId={cardId}
        chatId={chatId}
        wokenAgent={root.actor.kind === "agent" ? root.actor.label : null}
        at={at}
        group={group}
        origin={origin}
        message={state.cardMessage}
        queryKey={queryKey}
        onOpenTrace={onOpenTrace}
        onRerun={onRerun}
      />
    )
  return (
    <div ref={list} className="flex flex-col">
      {isLongTask(root) ? (
        <ThreadTask message={root} />
      ) : (
        <ChatMessageRow
          chatId={chatId}
          message={root}
          highlighted={false}
          group={group}
          liveRunId={undefined}
          threadId={threadId}
          onOpenRun={onOpenTrace}
        />
      )}
      {cardAfter === null ? runCard : null}
      {repliesUnreadable(replies) ? (
        <LoadProblem
          title={couldNotLoad("the replies")}
          detail={loadProblemText(replies.error)}
          retrying={replies.isFetching}
          onRetry={replies.refetch}
        />
      ) : null}
      <ReplyCount count={count} />
      {chatPosted.map((message) => (
        <Fragment key={message.id}>
          <ChatMessageRow
            chatId={chatId}
            message={message}
            highlighted={false}
            group={group}
            threadId={threadId}
            liveRunId={live.get(message.id)}
            stoppedByComposer={running}
            onOpenRun={onOpenTrace}
          />
          {message.id === cardAfter ? runCard : null}
        </Fragment>
      ))}
      {posted.map((message) => (
        <Fragment key={message.id}>
          <PostedReply
            chatId={chatId}
            message={message}
            paused={message.run != null && paused.has(message.run.id)}
            shownRunId={cardId}
            queryKey={queryKey}
            at={at}
            origin={origin}
            onOpenTrace={onOpenTrace}
            onRerun={onRerun}
          />
          {message.id === cardAfter ? runCard : null}
        </Fragment>
      ))}
      {queued === null ? null : (
        <QueuedTurnRow
          chatId={chatId}
          queued={queued}
          onHandBack={onHandBack}
          runningId={running}
        />
      )}
    </div>
  )
}
