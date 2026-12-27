import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react"
import { useQueryClient } from "@tanstack/react-query"

import { withDayBreaks, withoutLoneToday } from "@/activity/day-label"
import { useToday } from "@/activity/timeline-list"
import { loadProblemText, problemText } from "@/api/errors"
import { ChatMessageRow } from "@/chat/chat-message-row"
import { useChatMessages } from "@/chat/chat-messages"
import { DayRow } from "@/chat/chat-page"
import { useChatScroll } from "@/chat/chat-scroll"
import { NoAgentNote } from "@/chat/no-agent-note"
import { useRecall } from "@/chat/prompt-history"
import { ComposerDock } from "@/components/composer-dock"
import { LoadProblem } from "@/components/load-problem"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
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
  type Place,
} from "@/conversation/delivery"
import { ResponderPicker } from "@/conversation/responder-menu"
import type { ResponderState } from "@/conversation/use-responder"
import { holdUnsentText, unsentText } from "@/conversation/unsent-text"
import { agentFailedText, placeKey } from "@/conversation/use-composer"
import { agentZone } from "@/lib/preferences"
import { useCoarsePointer } from "@/lib/coarse-pointer"
import { couldNotLoad } from "@/lib/copy"
import type { FeedKeeper } from "@/lib/feed-place"
import { keysOf } from "@/lib/parse"
import { sendsOnEnter } from "@/lib/shortcuts"
import { cn } from "@/lib/utils"
import { agentInfoQuery, useAgentInfo } from "@/observebase/queries"

import { useAskInAgentChat, type CustomAgent } from "./queries"
import { kindText } from "./trigger-text"

function triggerLabel(kind: string | null | undefined): string | null {
  const known = keysOf(kindText).find((each) => each === kind)
  return known === undefined ? null : `${kindText[known]} trigger`
}

const toObserver: Delivery = { to: "agent", visibleTo: "everyone" }

function lockedResponder(agent: CustomAgent): ResponderState {
  return {
    active: true,
    groups: [],
    current: { kind: "custom", id: agent.id, name: agent.name, ownerId: null },
    choose: () => undefined,
    pick: null,
    resolving: false,
    failed: false,
    retry: () => undefined,
    locked: true,
    reset: () => undefined,
  }
}

function MessagesSkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-4 pt-4">
      <Skeleton className="h-11 w-2/3" />
      <Skeleton className="h-32 w-full rounded-card" />
    </div>
  )
}

function AgentMessages({
  agent,
  chatId,
  openThreadId,
  place,
}: {
  agent: CustomAgent
  chatId: string
  openThreadId: string | undefined
  place: FeedKeeper | undefined
}) {
  const { query, messages } = useChatMessages(chatId)
  const list = useRef<HTMLDivElement>(null)
  const today = useToday()
  const [target, setTarget] = useState<string | null>(null)
  if (query.data !== undefined && target === null) {
    setTarget(openThreadId ?? "")
  }
  useChatScroll(list, target, { place })
  if (query.isError && query.data === undefined) {
    return (
      <LoadProblem
        title={couldNotLoad("the chat")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  const rows = withoutLoneToday(
    withDayBreaks(
      messages.map((message) => ({
        key: message.id,
        at: message.created_at,
        message,
      })),
      today
    )
  )
  return (
    <div
      ref={list}
      role="region"
      aria-label="Conversation"
      tabIndex={-1}
      className="flex w-full flex-1 flex-col pt-2 pb-6 outline-none"
    >
      {query.hasNextPage ? (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="self-center"
          disabled={query.isFetchingNextPage}
          onClick={() => void query.fetchNextPage()}
        >
          Earlier messages
        </Button>
      ) : null}
      {target === null ? (
        <MessagesSkeleton />
      ) : messages.length === 0 ? (
        <p className="py-6 text-center text-13 text-muted-foreground">
          It has not run yet.
        </p>
      ) : (
        rows.map((row) => {
          if (row.kind === "day") {
            return <DayRow key={row.key} label={row.label} />
          }
          return (
            <ChatMessageRow
              key={row.entry.key}
              chatId={chatId}
              message={row.entry.message}
              highlighted={false}
              threadOpen={row.entry.message.id === openThreadId}
              latest={row.entry.message === messages.at(-1)}
              agent={{
                customAgentId: agent.id,
                trigger: triggerLabel(row.entry.message.wake?.trigger_kind),
              }}
            />
          )
        })
      )}
    </div>
  )
}

function agentChatPlace(chatId: string): Place {
  return { kind: "chat", chatId }
}

function AskBox({ agent, chatId }: { agent: CustomAgent; chatId: string }) {
  const errorId = useId()
  const field = useRef<HTMLTextAreaElement | null>(null)
  const clientId = useRef(crypto.randomUUID())
  const coarse = useCoarsePointer()
  const queryClient = useQueryClient()
  const info = useAgentInfo()
  const [text, setText] = useState(() => {
    const place = agentChatPlace(chatId)
    return unsentText(place, placeKey(place)) ?? ""
  })
  useEffect(() => {
    const place = agentChatPlace(chatId)
    holdUnsentText(place, placeKey(place), text)
  }, [chatId, text])
  const history = useRecall("prompts", text, setText)
  const [unreachable, setUnreachable] = useState(false)
  const ask = useAskInAgentChat(chatId)
  const gate = deliveryGate(
    {
      ...ungated,
      agentAvailable: info.data?.available,
      agentLoad: agentLoadOf(info),
    },
    toObserver
  )
  const body = text.trim()
  const held = gate.kind === "hold"
  const refusal = ask.data?.run_refusal?.message ?? null
  const problem = unreachable
    ? agentFailedText
    : ask.isError
      ? problemText(ask.error, {
          notFound: "This chat is no longer available.",
        })
      : refusal
  const label = `Ask ${agent.name}, or write to everyone here`

  if (gate.kind === "no-model") return <NoAgentNote />

  function send() {
    if (body === "" || ask.isPending || held) return
    if (gate.kind === "unreachable") {
      setUnreachable(true)
      void queryClient.invalidateQueries({
        queryKey: agentInfoQuery().queryKey,
      })
      return
    }
    setUnreachable(false)
    ask.mutate(
      {
        body,
        clientId: clientId.current,
        timeZone: agentZone(undefined),
      },
      {
        onSuccess: () => {
          clientId.current = crypto.randomUUID()
          history.record(body)
          setText((now) => (now.trim() === body ? "" : now))
          field.current?.focus()
        },
      }
    )
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (history.onKeyDown(event)) return
    if (!sendsOnEnter(event, coarse)) return
    event.preventDefault()
    send()
  }

  return (
    <div className="flex w-full flex-col gap-1.5">
      <form
        aria-label={label}
        onSubmit={(event) => {
          event.preventDefault()
          send()
        }}
        className={composerFrameClass}
      >
        <textarea
          ref={field}
          aria-label={label}
          aria-describedby={problem === null ? undefined : errorId}
          aria-invalid={problem !== null || undefined}
          value={text}
          rows={1}
          placeholder={label}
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
            recipient={agent.name}
            picker={
              <ResponderPicker state={lockedResponder(agent)} variant="line" />
            }
            onlyYou={false}
          />
          <ComposerSendButton
            label="Send"
            empty={body === ""}
            disabled={ask.isPending || held}
            busy={ask.isPending}
          />
        </div>
      </form>
      <div className="flex flex-col gap-1 text-13">
        {held ? (
          <p role="status" className="text-xs text-muted-foreground">
            {holdingText}
          </p>
        ) : null}
        {problem === null ? null : (
          <p id={errorId} role="alert" className="text-xs text-status-critical">
            {problem}
          </p>
        )}
      </div>
    </div>
  )
}

export function AgentChat({
  agent,
  openThreadId,
  place,
}: {
  agent: CustomAgent
  openThreadId?: string | undefined
  place?: FeedKeeper | undefined
}) {
  if (agent.chat_id === null) return null
  return (
    <div className="mx-auto flex min-h-full w-full max-w-[820px] flex-col">
      <AgentMessages
        agent={agent}
        chatId={agent.chat_id}
        openThreadId={openThreadId}
        place={place}
      />
      <AgentAskDock agent={agent} />
    </div>
  )
}

export function AgentAskDock({ agent }: { agent: CustomAgent }) {
  if (agent.chat_id === null || agent.may_ask !== true) {
    return null
  }
  return (
    <ComposerDock>
      <AskBox agent={agent} chatId={agent.chat_id} />
    </ComposerDock>
  )
}
