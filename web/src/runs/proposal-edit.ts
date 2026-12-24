import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { chatKeys } from "@/api/keys"
import { useChat } from "@/chat/chats-queries"
import { observebaseRequestQuery } from "@/observebase/queries"
import { requestOrigin, type RequestOrigin } from "@/observebase/request-origin"
import { runWords } from "@/observebase/run-words"

import type { RequestEdit } from "./edit-request"
import type { EditedRun } from "./edit-request-model"

export type ProposalEdit = {
  run: EditedRun
  prompt: string
  edit: RequestEdit
}

const editableOrigins: ReadonlySet<RequestOrigin> = new Set([
  "observebase",
  "prompt",
])

const liveStates: ReadonlySet<string> = new Set([
  "queued",
  "running",
  "canceling",
  "input_required",
])

export function useProposalEdit(runId: string | null): ProposalEdit | null {
  const { principal } = useRouteContext({ from: "/_authed" })
  const queryClient = useQueryClient()
  const run = useQuery({
    ...observebaseRequestQuery(runId ?? ""),
    enabled: runId !== null,
  })
  const request = run.data
  const chatId = request?.chat_id ?? null
  const chat = useChat(chatId ?? undefined)
  if (request === undefined || chatId === null) return null
  const prompt = runWords(request)
  if (
    prompt === null ||
    request.read_only ||
    chat.data?.chat.read_only === true ||
    request.requested_by.id !== principal.id ||
    !editableOrigins.has(requestOrigin(request))
  )
    return null
  const lastTurn = chat.data?.chat.last_turn ?? null
  return {
    run: { kind: "Revise", dashboardId: request.dashboard_id },
    prompt,
    edit: {
      chatId,
      subject: null,
      disabled: lastTurn !== null && liveStates.has(lastTurn.state),
      onSent: () =>
        void queryClient.invalidateQueries({
          queryKey: chatKeys.detail(chatId),
        }),
    },
  }
}
