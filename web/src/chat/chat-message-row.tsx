import { useMemo, useRef, useState, type PointerEvent } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import {
  BuildingIcon,
  CrosshairIcon,
  LayoutDashboardIcon,
  MessageSquareIcon,
  PencilIcon,
  SearchIcon,
  ServerIcon,
  UserIcon,
  ZapIcon,
} from "lucide-react"

import { AgentAnswerText } from "@/answers/agent-answer-text"
import {
  CommentMarkdown,
  markerFor,
  withoutMarkers,
  type Chip,
} from "@/comments/comment-markdown"
import { MentionChip } from "@/comments/message-body"
import { MessageReactions, ReactButton } from "@/comments/message-reactions"
import { Button, buttonVariants } from "@/components/ui/button"
import { namedAgentMark } from "@/lib/author"
import { chatMessagePath, threadPath } from "@/lib/links"
import { cn } from "@/lib/utils"
import { focusReplyIn } from "./thread/reply-focus"
import { observebaseRequestQuery } from "@/observebase/queries"
import { CancelWaitingButton } from "@/observebase/request-actions"
import type { components } from "@/api/schema.gen"
import { chatKeys } from "@/api/keys"

import { queryText } from "@/conversation/context-refs"
import { QuestionSlot } from "@/question/question-slot"

import type { ChatMessage } from "./chat-messages"
import { AutomatedRunRow } from "./automated-run-row"
import { HiddenRunRow } from "./hidden-run-row"
import { placeInChat } from "./answer-place"
import { useChat } from "./chats-queries"
import { InlineAnswer } from "./inline-answer"
import { LiveRun } from "./run-line"
import { RunMessageActions } from "./run-message-actions"
import {
  bodyParts,
  clockTime,
  isOwnMessage,
  messageKind,
} from "./message-model"
import { AnswerVersionSwitcher } from "./answer-version-switcher"
import { shownVersionId, versionIds, type VersionPick } from "./answer-versions"
import { CopyMessage, CopyMessageLink } from "./copy-message"
import { MessageThreadLine } from "./message-thread-line"
import { MessageThreadLink, type ThreadOpensIn } from "./message-thread-link"
import { ThreadResult, UsedThreads } from "./message-threads"
import { OwnMessage } from "./own-message"
import { SaidBy, speakerOf } from "./said-by"
import { StartedThreadLines } from "./started-thread-lines"
import type { StartedThread } from "./started-threads"
import { useRunUntilEnded } from "./use-run-until-ended"
import { isPaused } from "./thread/thread-model"
import { wakeTrigger, wakeValue } from "./wake-text"
import { messageActionClass, messageActionsClass } from "./message-action-class"

type ContextRef = components["schemas"]["ContextRef"]

const holdMs = 450
const opensInChat: ThreadOpensIn = { kind: "chat" }

function ContextIcon({ kind }: { kind: ContextRef["kind"] }) {
  switch (kind) {
    case "dashboard":
      return <LayoutDashboardIcon aria-hidden="true" className="size-3" />
    case "service":
      return <CrosshairIcon aria-hidden="true" className="size-3" />
    case "datasource":
      return <ServerIcon aria-hidden="true" className="size-3" />
    case "user":
    case "agent":
      return <UserIcon aria-hidden="true" className="size-3" />
    case "saved_search":
    case "query":
      return <SearchIcon aria-hidden="true" className="size-3" />
    default:
      return <BuildingIcon aria-hidden="true" className="size-3" />
  }
}

function tokenText(ref: ContextRef): string {
  if (ref.kind === "query") return queryText(ref.query ?? "")
  return ref.name === "" ? (ref.id ?? ref.kind) : ref.name
}

function ContextToken({
  text,
  kind,
}: {
  text: string
  kind: ContextRef["kind"]
}) {
  return (
    <span
      title={text}
      className="inline-flex max-w-full items-center gap-1 rounded-control bg-primary-container px-1.5 align-bottom font-medium text-on-primary-container"
    >
      <span className="flex-none">
        <ContextIcon kind={kind} />
      </span>
      <span className="truncate">{text}</span>
    </span>
  )
}

function textOf(
  body: string,
  context: readonly ContextRef[]
): { markdown: string; chips: Chip[]; unplaced: ContextRef[] } {
  const { parts, unplaced } = bodyParts(body, context)
  const chips: Chip[] = []
  const markdown = parts
    .map((part) => {
      if (part.kind === "text") return withoutMarkers(part.text)
      chips.push({
        label: part.text,
        node:
          part.kind === "mention" ? (
            <MentionChip name={part.text.slice(1)} kind="" />
          ) : (
            <ContextToken text={part.text} kind={part.ref.kind} />
          ),
      })
      return markerFor(chips.length - 1)
    })
    .join("")
  return { markdown, chips, unplaced }
}

function MessageBodyText({ message }: { message: ChatMessage }) {
  const { body, context } = message
  const { markdown, chips, unplaced } = useMemo(
    () => textOf(body, context),
    [body, context]
  )
  const tokens = unplaced.filter((ref) => ref.kind !== "time_range")
  return (
    <>
      <div className="text-sm leading-[1.55]">
        <CommentMarkdown
          markdown={markdown}
          chips={chips}
          showsAddresses={message.actor.kind !== "user"}
        />
      </div>
      {tokens.length === 0 ? null : (
        <ul
          aria-label="Context the message carries"
          className="mt-1 flex list-none flex-wrap gap-1.5 p-0 text-xs"
        >
          {tokens.map((ref) => (
            <li
              key={`${ref.kind}:${ref.id ?? ""}:${ref.parent_id ?? ""}`}
              className="flex max-w-full min-w-0"
            >
              <ContextToken text={tokenText(ref)} kind={ref.kind} />
            </li>
          ))}
        </ul>
      )}
    </>
  )
}

function WakeBody({ wake }: { wake: NonNullable<ChatMessage["wake"]> }) {
  const value = wakeValue(wake.trigger_kind, wake.value)
  return (
    <div className="text-sm leading-[1.55] wrap-anywhere">
      Woke on{" "}
      <span className="inline-flex items-center gap-1 rounded-control bg-primary-container px-1.5 font-medium text-on-primary-container">
        <ZapIcon aria-hidden="true" className="size-3" />
        {wakeTrigger(wake.trigger_kind, wake.trigger_text)}
      </span>
      {value === ""
        ? null
        : wake.trigger_kind === "event"
          ? ` ${value}`
          : ` at ${value}`}
    </div>
  )
}

function MessageBody({ message }: { message: ChatMessage }) {
  if (message.question != null) {
    return (
      <QuestionSlot question={message.question} agent={message.actor.label} />
    )
  }
  if (message.wake !== null) {
    return <WakeBody wake={message.wake} />
  }
  if (message.run_now) {
    return (
      <div className="text-sm leading-[1.55]">
        Run now by {message.actor.label}
      </div>
    )
  }
  if (message.actor.kind === "agent" && message.context.length === 0) {
    return (
      <div className="text-sm leading-[1.55]">
        <AgentAnswerText markdown={message.body} />
      </div>
    )
  }
  return <MessageBodyText message={message} />
}

function WaitingForAgent({ runId }: { runId: string }) {
  const request = useQuery({
    ...observebaseRequestQuery(runId),
    retry: false,
  }).data
  if (
    request === undefined ||
    request.assigned_to === null ||
    request.state !== "queued"
  ) {
    return null
  }
  return (
    <p
      role="status"
      className="mt-1.5 flex flex-wrap items-center gap-2 text-xs text-muted-foreground"
    >
      <span>
        Waiting for {request.assigned_to.name ?? "the agent"} to pick this up…
      </span>
      <CancelWaitingButton request={request} />
    </p>
  )
}

function useHold(onHold: () => void) {
  const timer = useRef<number | undefined>(undefined)
  const clear = () => window.clearTimeout(timer.current)
  return {
    onPointerDown: (event: PointerEvent) => {
      if (event.pointerType !== "touch") return
      clear()
      timer.current = window.setTimeout(onHold, holdMs)
    },
    onPointerUp: clear,
    onPointerCancel: clear,
    onPointerMove: clear,
  }
}

type ChatMessageRowProps = {
  chatId: string
  message: ChatMessage
  highlighted: boolean
  group?: boolean
  threadId?: string | undefined
  threadOpen?: boolean
  openThreadId?: string | undefined
  startedThreads?: readonly StartedThread[] | undefined
  openedMessage?: ChatMessage | undefined
  hasAgentReply?: boolean
  hasPostedResult?: boolean
  opensIn?: ThreadOpensIn | undefined
  onOpenRun?: ((runId: string) => void) | undefined
  onReuse?: ((text: string) => void) | undefined
  onAskAboutRun?: ((runId: string) => void) | undefined
  liveRunId: string | undefined
  stoppedByComposer?: string | undefined
}

function PendingAnswer({
  chatId,
  runId,
  stoppable,
  group,
  onOpenRun,
}: {
  chatId: string
  runId: string
  stoppable: boolean
  group: boolean
  onOpenRun?: ((runId: string) => void) | undefined
}) {
  const request = useRunUntilEnded(chatId, runId)
  if (request === null || request.assigned_to !== null || isPaused(request)) {
    return null
  }
  const live = (
    <LiveRun
      request={request}
      stoppable={stoppable}
      onOpen={onOpenRun === undefined ? undefined : () => onOpenRun(runId)}
    />
  )
  const name = request.scope?.custom_agent?.name ?? "Observer"
  const label = `${name}, ${clockTime(request.created_at)}`
  return (
    <article aria-label={label} className="flex gap-2.5 pt-1.5 pb-1">
      <SaidBy speaker={{ mark: namedAgentMark(name), name }} group={group}>
        {live}
      </SaidBy>
    </article>
  )
}

export function ChatMessageRow(props: ChatMessageRowProps) {
  const { message, liveRunId } = props
  if (message.automated?.result_hidden === true) {
    return (
      <HiddenRunRow
        message={message}
        automated={message.automated}
        highlighted={props.highlighted}
      />
    )
  }
  if (message.automated !== null) {
    return (
      <AutomatedRunRow
        message={message}
        automated={message.automated}
        highlighted={props.highlighted}
        threadOpen={props.threadOpen ?? false}
        opensIn={props.opensIn ?? opensInChat}
        onAsk={props.onAskAboutRun}
      />
    )
  }
  const row = <MessageRow {...props} />
  if (liveRunId === undefined) return row
  return (
    <>
      {row}
      <PendingAnswer
        chatId={props.chatId}
        runId={liveRunId}
        stoppable={props.stoppedByComposer !== liveRunId}
        group={props.group ?? false}
        onOpenRun={props.onOpenRun}
      />
    </>
  )
}

function useAnswerVersion(message: ChatMessage, answer: boolean) {
  const { run } = message
  const [picked, setPicked] = useState<VersionPick | null>(null)
  const newest = useQuery({
    ...observebaseRequestQuery(run?.id ?? ""),
    enabled: answer && run !== null,
  }).data
  return {
    ids: versionIds(newest?.versions),
    shownRunId: run === null ? null : shownVersionId(run.id, picked),
    usedThreads: newest?.finding?.threads ?? [],
    pick: (runId: string) => {
      if (run !== null) setPicked({ runId, newestId: run.id })
    },
  }
}

function MessageActions({
  chatId,
  message,
  threadId,
  opensIn,
  answerRunId,
  picking,
  onPickingChange,
  onReuse,
}: Pick<ChatMessageRowProps, "chatId" | "message" | "threadId" | "onReuse"> & {
  opensIn: ThreadOpensIn
  answerRunId: string | null
  picking: boolean
  onPickingChange: (picking: boolean) => void
}) {
  const replyThreadId =
    message.result?.thread_id ?? message.opens_thread ?? message.id
  return (
    <>
      <CopyMessage body={message.body} />
      {onReuse !== undefined ? (
        <Button
          type="button"
          size="icon-sm"
          aria-label="Edit and send again"
          title="Edit and send again"
          className={messageActionClass}
          onClick={() => onReuse(message.body)}
        >
          <PencilIcon aria-hidden="true" />
        </Button>
      ) : null}
      {answerRunId !== null && threadId !== message.id ? (
        <RunMessageActions chatId={chatId} runId={answerRunId} />
      ) : null}
      <ReactButton
        messageId={message.id}
        reactions={message.reactions}
        queryKey={chatKeys.messages(chatId)}
        open={picking}
        onOpenChange={onPickingChange}
        size="icon-sm"
        className={messageActionClass}
      />
      {threadId !== undefined ? null : (
        <MessageThreadLink
          chatId={chatId}
          messageId={replyThreadId}
          opensIn={opensIn}
          onClick={() => focusReplyIn(replyThreadId)}
          aria-label="Reply in thread"
          title="Reply in thread"
          className={cn(
            buttonVariants({ size: "icon-sm" }),
            messageActionClass
          )}
        >
          <MessageSquareIcon aria-hidden="true" />
        </MessageThreadLink>
      )}
      <CopyMessageLink
        link={
          threadId === undefined
            ? chatMessagePath(chatId, message.id)
            : threadPath(chatId, threadId)
        }
      />
    </>
  )
}

function BelowMessage({
  chatId,
  message,
  own,
  threadId,
  threadOpen = false,
  openThreadId,
  startedThreads,
  openedMessage,
  hasAgentReply = false,
  hasPostedResult = false,
  opensIn = opensInChat,
}: ChatMessageRowProps & { own: boolean }) {
  const threadRoot = openedMessage ?? message
  const showsThread =
    threadRoot.thread !== null && threadId === undefined && !hasAgentReply
  return (
    <>
      {showsThread ? (
        <MessageThreadLine
          chatId={chatId}
          message={threadRoot}
          open={
            openedMessage === undefined
              ? threadOpen
              : openedMessage.id === openThreadId
          }
          opensIn={opensIn}
          offersActions={!hasPostedResult}
        />
      ) : null}
      {startedThreads === undefined ? null : (
        <StartedThreadLines
          chatId={chatId}
          threads={startedThreads}
          openThreadId={openThreadId}
          opensIn={opensIn}
        />
      )}
      {message.reactions.length === 0 ? null : (
        <div className="mt-1.5">
          <MessageReactions
            atEnd={own}
            messageId={message.id}
            reactions={message.reactions}
            queryKey={chatKeys.messages(chatId)}
          />
        </div>
      )}
    </>
  )
}

function AnswerContent({
  chatId,
  message,
  version,
  threadId,
  startedThreads,
  stoppedByComposer,
  onOpenRun,
}: ChatMessageRowProps & { version: ReturnType<typeof useAnswerVersion> }) {
  const chat = useChat(chatId).data?.chat
  const queryClient = useQueryClient()
  const { run } = message
  const { shownRunId } = version
  if (run === null || shownRunId === null) {
    return <MessageBody message={message} />
  }
  return (
    <InlineAnswer
      key={shownRunId}
      runId={shownRunId}
      runKind={run.kind}
      origin={{ chat: chatId, message: message.id }}
      body={message.body}
      at={placeInChat(chatId, threadId, chat?.subject)}
      startedThreads={startedThreads !== undefined}
      onRetried={() =>
        void queryClient.invalidateQueries({
          queryKey: chatKeys.messages(chatId),
        })
      }
      stoppable={stoppedByComposer !== shownRunId}
      onOpenRun={
        onOpenRun === undefined ? undefined : () => onOpenRun(shownRunId)
      }
      switcher={
        version.ids.length < 2 ? undefined : (
          <AnswerVersionSwitcher
            ids={version.ids}
            shownId={shownRunId}
            onPick={version.pick}
          />
        )
      }
    />
  )
}

function MessageRow(props: ChatMessageRowProps) {
  const {
    chatId,
    message,
    highlighted,
    group = false,
    threadId,
    openThreadId,
    opensIn = opensInChat,
    onReuse,
  } = props
  const { principal } = useRouteContext({ from: "/_authed" })
  const [picking, setPicking] = useState(false)
  const hold = useHold(() => setPicking(true))
  const { result, run } = message
  const answer = result === null && messageKind(message) === "answer"
  const own = !answer && isOwnMessage(message.actor, principal.id)
  const version = useAnswerVersion(message, answer)
  const { usedThreads } = version
  const actions = (
    <MessageActions
      chatId={chatId}
      message={message}
      threadId={threadId}
      opensIn={opensIn}
      answerRunId={answer ? version.shownRunId : null}
      picking={picking}
      onPickingChange={setPicking}
      onReuse={own ? onReuse : undefined}
    />
  )
  const waiting =
    run === null || answer ? null : <WaitingForAgent runId={run.id} />
  const below = <BelowMessage {...props} own={own} />
  if (own) {
    return (
      <OwnMessage
        data-request={message.id}
        createdAt={message.created_at}
        highlighted={highlighted || picking}
        actions={
          <div role="toolbar" aria-label="Message actions" className="flex">
            {actions}
          </div>
        }
        actionsShown={picking}
        after={
          <>
            {waiting}
            {below}
          </>
        }
        {...hold}
      >
        <MessageBody message={message} />
      </OwnMessage>
    )
  }
  return (
    <article
      data-request={message.id}
      aria-label={`${message.actor.label}, ${clockTime(message.created_at)}`}
      {...hold}
      className={cn(
        "group/message relative -mx-3 flex gap-2.5 rounded-card px-3 pt-1.5 pb-1",
        highlighted && "point-out",
        picking && "bg-muted"
      )}
    >
      <SaidBy speaker={speakerOf(message.actor)} group={group}>
        {usedThreads.length === 0 ? null : (
          <UsedThreads
            chatId={chatId}
            threadIds={usedThreads}
            opensIn={opensIn}
          />
        )}
        {result !== null ? (
          <ThreadResult
            chatId={chatId}
            message={message}
            result={result}
            open={result.thread_id === openThreadId}
            opensIn={opensIn}
          />
        ) : answer ? (
          <AnswerContent {...props} version={version} />
        ) : (
          <MessageBody message={message} />
        )}
        {waiting}
        {below}
        <div
          role="toolbar"
          aria-label="Message actions"
          className={cn(
            messageActionsClass,
            "mt-1 -ml-1.5 min-h-7",
            picking && "opacity-100"
          )}
        >
          {actions}
          <time
            dateTime={message.created_at}
            className="px-1.5 text-11 text-muted-foreground"
          >
            {clockTime(message.created_at)}
          </time>
        </div>
      </SaidBy>
    </article>
  )
}
