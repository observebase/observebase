import {
  infiniteQueryOptions,
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap, type ProblemTexts } from "@/api/errors"
import {
  agentKeys,
  chatKeys,
  customAgentKeys,
  observationKeys,
} from "@/api/keys"
import type { components, operations } from "@/api/schema.gen"
import { isWorking } from "@/chat/chat-messages"
import { chatQuery } from "@/chat/chats-queries"
import { followCursor } from "@/lib/follow-cursor"
import { noCursor } from "@/lib/paging"

export type CustomAgent = components["schemas"]["CustomAgent"]
export type CustomAgentSummary = components["schemas"]["CustomAgentSummary"]
type CustomAgentView = components["schemas"]["CustomAgentView"]
export type CustomAgentState = CustomAgent["state"]
export type CustomAgentVersion = components["schemas"]["CustomAgentVersion"]
export type CreateCustomAgent =
  components["schemas"]["CreateCustomAgentRequest"]
export type UpdateCustomAgent =
  components["schemas"]["UpdateCustomAgentRequest"]
export type CustomAgentDraft = components["schemas"]["CustomAgentDraft"]
export type ExistingCustomAgent = components["schemas"]["ExistingCustomAgent"]
export type EditCustomAgentDraft =
  components["schemas"]["EditCustomAgentDraftRequest"]
export type DraftCustomAgent = components["schemas"]["DraftCustomAgentRequest"]
export type DraftBacktestRequest =
  components["schemas"]["BacktestDraftCustomAgentTriggerRequest"]

export function isWholeAgent(agent: CustomAgentView): agent is CustomAgent {
  return "instructions" in agent
}

const runPollMs = 5_000
const everyPageSize = 250
const maxPages = 100

export function everyCustomAgentQuery() {
  return queryOptions({
    queryKey: customAgentKeys.every(),
    queryFn: ({ signal }) =>
      followCursor(
        (cursor) =>
          api
            .GET("/custom-agents", {
              params: {
                query: {
                  limit: everyPageSize,
                  ...(cursor === undefined ? {} : { cursor }),
                },
              },
              signal,
            })
            .then(unwrap)
            .then((page) => ({
              items: page.custom_agents,
              next: page.next_cursor ?? null,
            })),
        maxPages
      ),
    staleTime: 15_000,
  })
}

export function customAgentQuery(id: string) {
  return queryOptions({
    queryKey: customAgentKeys.detail(id),
    queryFn: ({ signal }) =>
      api
        .GET("/custom-agents/{id}", { params: { path: { id } }, signal })
        .then(unwrap),
    staleTime: 5_000,
  })
}

export function customAgentVersionsQuery(id: string) {
  return infiniteQueryOptions({
    queryKey: customAgentKeys.versions(id),
    queryFn: ({ pageParam, signal }) =>
      api
        .GET("/custom-agents/{id}/versions", {
          params: {
            path: { id },
            query: pageParam === undefined ? {} : { cursor: pageParam },
          },
          signal,
        })
        .then(unwrap),
    initialPageParam: noCursor,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    staleTime: 5_000,
  })
}

export type RunThread = components["schemas"]["CustomAgentRunThread"]
type RunThreadShow = NonNullable<
  NonNullable<
    operations["listCustomAgentRunThreads"]["parameters"]["query"]
  >["show"]
>

export function customAgentRunThreadsQuery(id: string, show: RunThreadShow) {
  return infiniteQueryOptions({
    queryKey: customAgentKeys.threads(id, show),
    queryFn: ({ pageParam, signal }) =>
      api
        .GET("/custom-agents/{id}/threads", {
          params: {
            path: { id },
            query:
              pageParam === undefined ? { show } : { show, cursor: pageParam },
          },
          signal,
        })
        .then(unwrap),
    initialPageParam: noCursor,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    staleTime: 5_000,
    refetchInterval: (query) =>
      query.state.data?.pages.some((page) =>
        page.threads.some((thread) => isWorking(thread.run?.state))
      )
        ? runPollMs
        : false,
  })
}

export function ownAgentChatQuery(agentId: string) {
  return queryOptions({
    queryKey: customAgentKeys.ownChat(agentId),
    queryFn: async ({ client, signal }): Promise<string | null> => {
      const chat = await api
        .POST("/chats", {
          body: { subject: { kind: "agent", id: agentId } },
          signal,
        })
        .then(unwrap)
      await client.query({ ...chatQuery(chat.id), staleTime: "static" })
      return chat.id
    },
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
}

export function keptAgentChatQuery(agentId: string) {
  return queryOptions({
    queryKey: customAgentKeys.ownChat(agentId, "kept"),
    queryFn: ({ signal }) =>
      api
        .GET("/chats", {
          params: {
            query: {
              subject: `agent:${agentId}`,
              visibility: "private",
              limit: 1,
            },
          },
          signal,
        })
        .then(unwrap)
        .then((page) => page.chats[0]?.id ?? null),
  })
}

export function customAgentToolsQuery() {
  return queryOptions({
    queryKey: customAgentKeys.tools(),
    queryFn: ({ signal }) =>
      api
        .GET("/custom-agent-tools", { signal })
        .then(unwrap)
        .then((body) => body.tools),
    staleTime: 60_000,
  })
}

function useRefresh() {
  const queryClient = useQueryClient()
  return () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: customAgentKeys.all }),
      queryClient.invalidateQueries({ queryKey: agentKeys.all }),
      queryClient.invalidateQueries({ queryKey: observationKeys.lists() }),
    ])
}

export function useCreateCustomAgent() {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: (body: CreateCustomAgent) =>
      api.POST("/custom-agents", { body }).then(unwrap),
    onSettled: refresh,
  })
}

export function useAddA2AAgent() {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: (body: CreateCustomAgent) =>
      api.POST("/custom-agents", { body }).then(unwrap),
    gcTime: 0,
    onSettled: refresh,
  })
}

export function useChangeA2AAgent(id: string) {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: (body: UpdateCustomAgent) =>
      api
        .PATCH("/custom-agents/{id}", { params: { path: { id } }, body })
        .then(unwrap),
    gcTime: 0,
    onSettled: refresh,
  })
}

export function askForAgent(body: DraftCustomAgent) {
  return api.POST("/custom-agents/draft", { body }).then(unwrap)
}

export function useStartCustomAgentChange() {
  return useMutation({
    mutationFn: (id: string) =>
      api
        .POST("/custom-agents/{id}/draft-change", {
          params: { path: { id } },
        })
        .then(unwrap),
  })
}

export function useEditCustomAgentDraft() {
  return useMutation({
    mutationFn: (input: { runId: string; edit: EditCustomAgentDraft }) =>
      api
        .PATCH("/custom-agents/drafts/{id}", {
          params: { path: { id: input.runId } },
          body: input.edit,
        })
        .then(unwrap),
  })
}

export function useApplyCustomAgentDraft(id: string) {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: (draft: CustomAgentDraft) =>
      api
        .POST("/custom-agents/{id}/apply-draft", {
          params: { path: { id } },
          body: { draft },
        })
        .then(unwrap),
    onSettled: refresh,
  })
}

export function draftBacktestQuery(
  body: DraftBacktestRequest,
  windowSeconds: number
) {
  return queryOptions({
    queryKey: customAgentKeys.draftBacktest(body, windowSeconds),
    queryFn: ({ signal }) =>
      api
        .POST("/custom-agents/backtest", {
          params: { query: { window_seconds: windowSeconds } },
          body,
          signal,
        })
        .then(unwrap),
    staleTime: 60_000,
    retry: false,
  })
}

export function useRevertCustomAgent() {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: ({ id, version }: { id: string; version: number }) =>
      api
        .POST("/custom-agents/{id}/versions/{version}/revert", {
          params: { path: { id, version } },
        })
        .then(unwrap),
    onSettled: refresh,
  })
}

export function usePauseCustomAgent() {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: (id: string) =>
      api
        .POST("/custom-agents/{id}/pause", { params: { path: { id } } })
        .then(unwrap),
    onSettled: refresh,
  })
}

export function useResumeCustomAgent() {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: (id: string) =>
      api
        .POST("/custom-agents/{id}/resume", { params: { path: { id } } })
        .then(unwrap),
    onSettled: refresh,
  })
}

export function usePauseAllCustomAgents() {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: () => api.POST("/custom-agents/pause-all").then(unwrap),
    onSettled: refresh,
  })
}

export function useResumeAllCustomAgents() {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: () => api.POST("/custom-agents/resume-all").then(unwrap),
    onSettled: refresh,
  })
}

export function useRunCustomAgent() {
  const queryClient = useQueryClient()
  const refresh = useRefresh()
  return useMutation({
    mutationFn: (id: string) =>
      api
        .POST("/custom-agents/{id}/run", { params: { path: { id } } })
        .then(unwrap),
    onSettled: () =>
      Promise.all([
        refresh(),
        queryClient.invalidateQueries({ queryKey: chatKeys.details() }),
      ]),
  })
}

export function useDeleteCustomAgent() {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: (id: string) =>
      api
        .DELETE("/custom-agents/{id}", { params: { path: { id } } })
        .then(unwrap),
    onSettled: refresh,
  })
}

export const customAgentProblems: ProblemTexts = {
  codes: {
    draft_changed:
      "The draft changed while you were editing it. Discard it, or ask Observer again.",
    cannot_draft: "This edit leaves nothing to change.",
    custom_agent_name_taken: "Another custom agent already has this name.",
    custom_agent_stopped:
      "The owner can no longer read everything this agent is scoped to.",
    custom_agent_budget_spent:
      "This agent has used its monthly budget. It runs again when the month turns or its budget is raised.",
    model_unpriced:
      "This model has no price, so the agent's budget cannot be enforced.",
    scope_not_readable: "The owner cannot read part of this scope.",
    tool_not_allowed: "The owner may not give this agent one of these tools.",
    invalid_trigger: "A trigger of this change is not valid.",
    trigger_limit:
      "This agent has as many triggers as it may have, or there are as many rules in all as there may be.",
  },
  notFound: "This custom agent no longer exists.",
}
