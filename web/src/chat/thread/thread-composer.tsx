import type { RefObject } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { chatKeys, observebaseKeys, threadKeys } from "@/api/keys"
import { useCommentAsk } from "@/conversation/comment-ask"
import { Composer, type ComposerSize } from "@/conversation/composer"
import { threadPlace, ungated, type Place } from "@/conversation/delivery"
import type { Subject } from "@/conversation/send-plan"
import { useComposer } from "@/conversation/use-composer"
import type { SentResult } from "@/conversation/use-deliver"

import { chatSubject } from "../conversation"
import { useReuseText, type ReuseText } from "../reuse-text"
import { useFocusReply } from "./reply-focus"
import { threadWorking } from "./thread-model"
import type { ThreadPlace } from "./thread-place"
import type { ThreadState } from "./use-thread"

type ThreadComposerProps = {
  chatId: string
  threadId: string
  place: ThreadPlace
  state: ThreadState
  size: ComposerSize
  placeholder: string
  reuse: RefObject<ReuseText | null>
}

function chatThreadPlace(
  chatId: string,
  threadId: string,
  place: ThreadPlace,
  question: { agent: { name: string } } | null
): Place {
  return {
    kind: "chat",
    chatId,
    threadId,
    ...(question === null ? {} : { asking: { name: question.agent.name } }),
    ...(place.kind === "agent" ? { ownChatWith: place.customAgentId } : {}),
  }
}

function useOwnRunningRequest(request: ThreadState["request"]) {
  const { principal } = useRouteContext({ from: "/_authed" })
  return threadWorking(request) && request?.requested_by.id === principal.id
    ? request.id
    : undefined
}

function useRefreshThread(chatId: string, threadId: string) {
  const queryClient = useQueryClient()
  return (sent: SentResult) => {
    void queryClient.invalidateQueries({
      queryKey: chatKeys.messages(chatId),
    })
    if (sent.via === "queued") return
    void queryClient.invalidateQueries({
      queryKey: chatKeys.thread(chatId, threadId),
    })
    if (sent.via === "chat") {
      void queryClient.invalidateQueries({
        queryKey: observebaseKeys.mineAll(),
      })
    }
  }
}

function threadBox(
  visibility: ThreadState["visibility"],
  place: ThreadPlace
): "comment" | "chat" | null {
  if (visibility === undefined) return null
  return visibility === "shared" && place.kind !== "agent" ? "comment" : "chat"
}

export function ThreadComposer(props: ThreadComposerProps) {
  switch (threadBox(props.state.visibility, props.place)) {
    case "comment":
      return <SharedThreadComposer {...props} />
    case "chat":
      return <ChatThreadComposer {...props} />
    case null:
      return null
  }
}

function sharedSubject(state: ThreadState): Subject | null {
  const target = state.sharedThread?.target
  return target === undefined ? null : { kind: target.kind, id: target.id }
}

function SharedThreadComposer({
  chatId,
  threadId,
  state,
  placeholder,
}: ThreadComposerProps) {
  const thread = state.sharedThread ?? null
  const subject = sharedSubject(state)
  const ask = useCommentAsk(
    subject,
    ungated,
    thread === null
      ? null
      : { id: thread.id, agent: thread.agent, agentOff: thread.agent_off }
  )
  const model = useComposer({
    ask,
    subject,
    place: threadPlace(threadId, thread),
    gate: ungated,
    runningRequestId: useOwnRunningRequest(state.request),
    onSent: useRefreshThread(chatId, threadId),
  })
  useFocusReply(threadId, model.field)
  return (
    <Composer
      model={model}
      size="comment"
      placeholder={placeholder}
      label="Message"
      formLabel="Reply in this thread"
    />
  )
}

function ChatThreadComposer({
  chatId,
  threadId,
  place,
  state,
  size,
  placeholder,
  reuse,
}: ThreadComposerProps) {
  const { chat, request } = state
  const question = state.root?.thread?.question ?? null
  const queues = threadWorking(request) && question === null
  const model = useComposer({
    subject: chatSubject(chat),
    place: chatThreadPlace(chatId, threadId, place, question),
    gate: ungated,
    queues,
    queued: state.queued,
    runningRequestId: useOwnRunningRequest(request),
    onSent: useRefreshThread(chatId, threadId),
  })
  useFocusReply(threadId, model.field)
  useReuseText(reuse, model)
  return (
    <Composer
      model={model}
      size={size}
      rows={size === "full" ? 2 : 1}
      placeholder={placeholder}
      label="Message"
    />
  )
}

function useSharedChatSubject(chatId: string) {
  const page = useQuery({
    queryKey: threadKeys.chat(chatId),
    queryFn: ({ signal }) =>
      api
        .GET("/threads", {
          params: { query: { chat_id: chatId, limit: 1 } },
          signal,
        })
        .then(unwrap),
    retry: false,
  }).data
  const target = page?.threads[0]?.target
  return {
    subject:
      target === undefined
        ? null
        : ({ kind: target.kind, id: target.id } satisfies Subject),
    canComment: page?.can_comment ?? false,
  }
}

export function SharedChatComposer({ chatId }: { chatId: string }) {
  const queryClient = useQueryClient()
  const { subject, canComment } = useSharedChatSubject(chatId)
  const gate = { ...ungated, canComment }
  const ask = useCommentAsk(subject, gate)
  const model = useComposer({
    ask,
    subject,
    place: threadPlace(null),
    gate,
    onSent: () =>
      void queryClient.invalidateQueries({
        queryKey: chatKeys.messages(chatId),
      }),
  })
  return (
    <Composer
      model={model}
      size="comment"
      label="Write a comment"
      placeholder="Write a comment"
      disabledReason={
        subject === null
          ? "Loading the discussion"
          : canComment
            ? null
            : "You can read this discussion. Users who can comment write here."
      }
    />
  )
}
