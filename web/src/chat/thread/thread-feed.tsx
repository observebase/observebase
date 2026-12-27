import { Fragment, useEffect, useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { chatKeys } from "@/api/keys"
import { MessageReactions } from "@/comments/message-reactions"
import { MessageText } from "@/comments/message-text"
import { AuthorMark } from "@/components/author-mark"
import { BylineName } from "@/components/byline-name"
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

import { useChatScroll } from "../chat-scroll"
import { SendQueuedNowButton } from "@/observebase/request-actions"
import { ChatMessageRow } from "../chat-message-row"
import { QueuedTurnRow } from "../queued-row"
import type { QueuedTurn } from "../queued-turn"
import {
  clockTime,
  isOwnMessage,
  liveRuns,
  runKindWord,
} from "../message-model"
import { OwnMessage } from "../own-message"
import { QuestionSlot } from "@/question/question-slot"
import type { ExplorerOrigin } from "@/signals/result-model"

import { RunCard } from "./run-card"
import {
  answeredRun,
  answeringAgent,
  queuedLineText,
  replyRunStatus,
  runAuthorName,
  runCardAfter,
  threadWorking,
} from "./thread-model"
import {
  repliesUnreadable,
  type ThreadReply,
  type ThreadState,
} from "./use-thread"

type CiteEvidence = (runId: string, evidenceId: string) => void

function Separator({ label }: { label: string }) {
  return (
    <div
      role="separator"
      aria-label={label}
      className="mt-4 mb-1.5 flex items-center gap-3 text-xs text-muted-foreground"
    >
      <span aria-hidden="true" className="h-px flex-1 bg-border" />
      {label}
      <span aria-hidden="true" className="h-px flex-1 bg-border" />
    </div>
  )
}

function RunRow({
  runId,
  kind,
  wokenAgent,
  origin,
  onCite,
  onRerun,
}: {
  runId: string
  kind: string | undefined
  wokenAgent: string | null
  origin: ExplorerOrigin
  onCite: CiteEvidence
  onRerun: (next: ObservebaseRequest) => void
}) {
  const request = useQuery({
    ...observebaseRequestQuery(runId),
    retry: false,
  }).data
  if (request === undefined) return null
  const customAgent = request.scope?.custom_agent?.name ?? wokenAgent
  const name = runAuthorName(request.assigned_to?.name, customAgent)
  const at = clockTime(request.started_at ?? request.created_at)
  const word = runKindWord(kind ?? request.kind)
  return (
    <article
      aria-label={`${name}, ${at}`}
      className="-mx-3 flex gap-2.5 rounded-card px-3 py-2.5"
    >
      <div className="pt-px">
        <AuthorMark
          mark={
            request.assigned_to !== null
              ? keyAgentMark(name)
              : customAgent === null
                ? observebaseAgentMark
                : customAgentMark(name)
          }
        />
      </div>
      <div className="min-w-0 flex-1">
        <div className="flex items-baseline gap-2">
          <span className="text-13 font-semibold">{name}</span>
          {word === null ? null : (
            <span className="text-xs text-muted-foreground">{word}</span>
          )}
          <time
            dateTime={request.started_at ?? request.created_at}
            className="text-xs text-muted-foreground"
          >
            {at}
          </time>
        </div>
        <RunCard
          runId={runId}
          origin={origin}
          onCite={(evidenceId) => onCite(runId, evidenceId)}
          onRerun={onRerun}
        />
      </div>
    </article>
  )
}

function Reply({
  message,
  paused,
  queryKey,
}: {
  message: ThreadReply
  paused: boolean
  queryKey: readonly unknown[]
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const question = message.question ?? null
  const status = paused || question !== null ? null : replyRunStatus(message)
  const reactions =
    message.reactions.length === 0 ? null : (
      <div className="mt-1.5">
        <MessageReactions
          messageId={message.id}
          reactions={message.reactions}
          queryKey={queryKey}
        />
      </div>
    )
  const statusLine =
    status === null ? null : (
      <p role="status" className="mt-1 text-13 text-muted-foreground">
        {status === "queued" ? queuedLineText : "Working"}
      </p>
    )
  if (isOwnMessage(message.actor, principal.id)) {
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
        <MessageText
          message={message}
          users={[]}
          target={null}
          queryKey={queryKey}
        />
      </OwnMessage>
    )
  }
  return (
    <article
      aria-label={`${message.actor.label}, ${clockTime(message.created_at)}`}
      className="-mx-3 flex gap-2.5 rounded-card px-3 py-2.5"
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
          <MessageText
            message={message}
            users={[]}
            target={null}
            queryKey={queryKey}
          />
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
  message,
  paused,
  queryKey,
  origin,
  onCite,
  onRerun,
}: {
  message: ThreadReply
  paused: boolean
  queryKey: readonly unknown[]
  origin: ExplorerOrigin
  onCite: CiteEvidence
  onRerun: (next: ObservebaseRequest) => void
}) {
  const runId = answeredRun(message)
  const request = useQuery({
    ...observebaseRequestQuery(runId ?? ""),
    enabled: runId !== null,
    retry: false,
  }).data
  if (runId === null || request === undefined)
    return <Reply message={message} paused={paused} queryKey={queryKey} />
  return (
    <RunRow
      runId={runId}
      kind={request.kind}
      wokenAgent={answeringAgent(message)}
      origin={origin}
      onCite={onCite}
      onRerun={onRerun}
    />
  )
}

export function ThreadFeed({
  chatId,
  threadId,
  layout,
  state,
  queued,
  onCite,
  onRerun,
}: {
  chatId: string
  threadId: string
  layout: string
  state: ThreadState
  queued: QueuedTurn | null
  onCite: CiteEvidence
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
  const running =
    request !== undefined &&
    threadWorking(request) &&
    request.requested_by.id === principal.id
      ? request.id
      : undefined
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
  const runCard =
    cardId === null ? null : (
      <RunRow
        runId={cardId}
        kind={root.run?.kind}
        wokenAgent={root.actor.kind === "agent" ? root.actor.label : null}
        origin={origin}
        onCite={onCite}
        onRerun={onRerun}
      />
    )
  return (
    <div ref={list} className="flex flex-col">
      <ChatMessageRow
        chatId={chatId}
        message={root}
        highlighted={false}
        liveRunId={undefined}
        threadId={threadId}
      />
      {cardAfter === null ? runCard : null}
      {repliesUnreadable(replies) ? (
        <LoadProblem
          title={couldNotLoad("the replies")}
          detail={loadProblemText(replies.error)}
          retrying={replies.isFetching}
          onRetry={replies.refetch}
        />
      ) : null}
      {count === 0 ? null : (
        <Separator label={`${count} ${count === 1 ? "reply" : "replies"}`} />
      )}
      {chatPosted.map((message) => (
        <Fragment key={message.id}>
          <ChatMessageRow
            chatId={chatId}
            message={message}
            highlighted={false}
            threadId={threadId}
            latest={message === chatPosted.at(-1)}
            liveRunId={live.get(message.id)}
            stoppedByComposer={running}
          />
          {message.id === cardAfter ? runCard : null}
        </Fragment>
      ))}
      {posted.map((message) => (
        <Fragment key={message.id}>
          <PostedReply
            message={message}
            paused={message.run != null && paused.has(message.run.id)}
            queryKey={queryKey}
            origin={origin}
            onCite={onCite}
            onRerun={onRerun}
          />
          {message.id === cardAfter ? runCard : null}
        </Fragment>
      ))}
      {queued === null ? null : (
        <QueuedTurnRow
          chatId={chatId}
          queued={queued}
          sendNow={
            running === undefined ? null : (
              <SendQueuedNowButton requestId={running} />
            )
          }
        />
      )}
    </div>
  )
}
