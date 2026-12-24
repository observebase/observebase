import { useMemo } from "react"
import {
  infiniteQueryOptions,
  type QueryState,
  type QueryClient,
  type QueryKey,
  queryOptions,
  useInfiniteQuery,
  useIsMutating,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import {
  ApiError,
  maxRetryDelayMs,
  resendOnceOffline,
  problemText,
  sentence,
  unwrap,
} from "@/api/errors"
import { useServerOffers } from "@/api/me"
import {
  type ChatListFilters,
  dashboardKeys,
  observationKeys,
  observebaseKeys,
} from "@/api/keys"
import type { components, paths } from "@/api/schema.gen"
import { noModelText } from "@/lib/copy"
import { uniqueById } from "@/lib/unique-by-id"
import { askZone } from "@/lib/preferences"
import { noCursor } from "@/lib/paging"
import { isRecord } from "@/lib/parse"

import { streamedText } from "./run-text"

export type ObservebaseRequest =
  paths["/runs/{id}"]["get"]["responses"][200]["content"]["application/json"]["request"]

export type RequestSummary = components["schemas"]["RequestSummary"]

const agentOffMessage = `${noModelText}, so the agent is off.`

const agentBusyMessage =
  "The agent is busy with other requests; try again in a moment."

const tooManyRequestsMessage = "Too many requests; try again in a moment."

export const safetyPollMs = 10_000
const minPollRetryMs = 1_000

const maxPollBackoffMs = 8000

const stoppingStatuses = new Set([400, 401, 403, 404])

type FailureRun = { dataUpdates: number; errorsBefore: number }

const failureRuns = new WeakMap<object, FailureRun>()

export function pollFailures(query: {
  state: { dataUpdateCount: number; errorUpdateCount: number }
}): number {
  const { dataUpdateCount, errorUpdateCount } = query.state
  let run = failureRuns.get(query)
  if (run === undefined) {
    run = { dataUpdates: 0, errorsBefore: 0 }
    failureRuns.set(query, run)
  }
  if (run.dataUpdates !== dataUpdateCount) {
    run.dataUpdates = dataUpdateCount
    run.errorsBefore = errorUpdateCount
  }
  return errorUpdateCount - run.errorsBefore
}

export function stopsPolling(error: unknown): boolean {
  return error instanceof ApiError && stoppingStatuses.has(error.status)
}

export function pollDelayMs(
  error: unknown,
  failures: number,
  everyMs: number
): number {
  if (error === null) return everyMs
  if (error instanceof ApiError && error.retryAfterMs !== undefined) {
    return Math.max(
      minPollRetryMs,
      Math.min(error.retryAfterMs, maxRetryDelayMs)
    )
  }
  return Math.min(
    minPollRetryMs * 2 ** Math.max(failures - 1, 0),
    maxPollBackoffMs
  )
}

export function isTerminal(request: ObservebaseRequest | undefined): boolean {
  return request?.status === "succeeded" || request?.status === "failed"
}

export function isHeldRun(run: Pick<ObservebaseRequest, "state">): boolean {
  return run.state === "running" || run.state === "canceling"
}

export function withStreamedText(run: ObservebaseRequest): ObservebaseRequest {
  const text = streamedText(run.id)
  return text === null || !isHeldRun(run) ? run : { ...run, live_text: text }
}

export function isUnfinishedRun(data: unknown): boolean {
  return (
    isRecord(data) && (data.status === "queued" || data.status === "running")
  )
}

function myRequestsQuery(filters: ChatListFilters, limit: number) {
  return infiniteQueryOptions({
    queryKey: observebaseKeys.mine(filters, limit),
    queryFn: ({ pageParam, signal }) =>
      api
        .GET("/runs", {
          params: {
            query: {
              ...(filters.q === undefined ? {} : { q: filters.q }),
              ...(filters.pinned === undefined
                ? {}
                : { pinned: filters.pinned }),
              ...(filters.dashboardId === undefined
                ? {}
                : { dashboard_id: filters.dashboardId }),
              ...(filters.observationId === undefined
                ? {}
                : { observation_id: filters.observationId }),
              ...(filters.chatId === undefined
                ? {}
                : { chat_id: filters.chatId }),
              ...(filters.scope === undefined ? {} : { scope: filters.scope }),
              ...(filters.states === undefined
                ? {}
                : { state: filters.states }),
              ...(filters.anchored === undefined
                ? {}
                : { anchored: filters.anchored }),
              limit,
              ...(pageParam === undefined ? {} : { cursor: pageParam }),
            },
          },
          signal,
        })
        .then(unwrap),
    initialPageParam: noCursor,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    staleTime: 10_000,
    refetchInterval: (query) =>
      query.state.data?.pages.some((page) =>
        page.requests.some(
          (request) =>
            request.status === "queued" || request.status === "running"
        )
      )
        ? 5000
        : false,
  })
}

export function useMyRequests(
  filters: ChatListFilters,
  limit = 20,
  enabled = true,
  pollsWhileWorking = true
) {
  const query = useInfiniteQuery({
    ...myRequestsQuery(filters, limit),
    enabled,
    ...(pollsWhileWorking ? {} : { refetchInterval: false as const }),
  })
  const requests = useMemo(
    () => uniqueById(query.data?.pages, (page) => page.requests),
    [query.data]
  )
  return { requests, query }
}

export function agentInfoQuery() {
  return queryOptions({
    queryKey: observebaseKeys.agent(),
    queryFn: ({ signal }) => api.GET("/agent", { signal }).then(unwrap),
    staleTime: 60_000,
  })
}

export function useAgentInfo() {
  return useQuery(agentInfoQuery())
}

export function modelCatalogueQuery() {
  return queryOptions({
    queryKey: observebaseKeys.models(),
    queryFn: ({ signal }) => api.GET("/models", { signal }).then(unwrap),
    staleTime: 60_000,
  })
}

export function useModelCatalogue() {
  const builtinAgent = useServerOffers().builtin_agent
  const available = useAgentInfo().data?.available === true && builtinAgent
  return useQuery({ ...modelCatalogueQuery(), enabled: available })
}

export function observebaseRequestQuery(id: string) {
  return queryOptions({
    queryKey: observebaseKeys.request(id),
    queryFn: ({ signal }) =>
      api
        .GET("/runs/{id}", { params: { path: { id } }, signal })
        .then(unwrap)
        .then((body) => withStreamedText(body.request)),
    staleTime: 2_000,
    refetchInterval: (query) => runPollMs(query, safetyPollMs),
  })
}

export function runPollMs(
  query: { state: QueryState<ObservebaseRequest> },
  everyMs: number
): number | false {
  const { data, error } = query.state
  if (isTerminal(data) || stopsPolling(error)) return false
  return pollDelayMs(error, pollFailures(query), everyMs)
}

export function useObservebaseRequest(id: string) {
  return useQuery(observebaseRequestQuery(id))
}

export function usePollFailures(id: string): number {
  const query = useQueryClient()
    .getQueryCache()
    .find({ queryKey: observebaseKeys.request(id), exact: true })
  return query === undefined ? 0 : pollFailures(query)
}

type ObservebaseKind = NonNullable<
  paths["/runs"]["post"]["requestBody"]["content"]["application/json"]["kind"]
>

export type ObservebaseTurn = {
  kind: ObservebaseKind
  chatId?: string
  clientId?: string
  dashboardId?: string
  observationId?: string
  panelId?: string
  anchor?: components["schemas"]["Anchor"]
  blockId?: string
  from?: string
  to?: string
  timeZone?: string
  asOf?: string
  datasourceUids?: string[]
  services?: string[]
  signal?: components["schemas"]["Scope"]["signal"]
  context?: components["schemas"]["ContextRefInput"][]
  model?: string
  effort?: string
  buildNew?: boolean
  agent?: components["schemas"]["AgentRef"]
  threadId?: string
}

type AppliedChange = {
  kind: "revise"
  appliesFindingId: string
  dashboardId: string
}

export type ObservebaseInput = ObservebaseTurn &
  ({ prompt: string } | AppliedChange)

function recordRequest(queryClient: QueryClient, request: ObservebaseRequest) {
  const queryKey = observebaseKeys.request(request.id)
  queryClient.setQueryData(queryKey, request)
  void queryClient.invalidateQueries({ queryKey, exact: true })
  void queryClient.invalidateQueries({ queryKey: observebaseKeys.mineAll() })
  if (request.dashboard_id) {
    void queryClient.invalidateQueries({
      queryKey: dashboardKeys.revisions(request.dashboard_id),
    })
  }
}

function optionalZone(zone: string | undefined) {
  return zone === undefined ? {} : { time_zone: zone }
}

function postObservebase({
  kind,
  chatId,
  clientId,
  dashboardId,
  observationId,
  panelId,
  anchor,
  blockId,
  from,
  to,
  timeZone,
  asOf,
  datasourceUids,
  services,
  signal,
  context,
  model,
  effort,
  buildNew,
  agent,
  threadId,
  ...asked
}: ObservebaseInput) {
  return resendOnceOffline(clientId, () =>
    api.POST("/runs", {
      body: {
        ...("prompt" in asked
          ? { prompt: asked.prompt }
          : { applies_finding_id: asked.appliesFindingId }),
        kind,
        ...(dashboardId === undefined ? {} : { dashboard_id: dashboardId }),
        ...(chatId === undefined ? {} : { chat_id: chatId }),
        ...(clientId === undefined ? {} : { client_id: clientId }),
        ...(panelId === undefined ? {} : { panel_id: panelId }),
        ...(anchor === undefined ? {} : { anchor }),
        ...(blockId === undefined ? {} : { block_id: blockId }),
        ...(from === undefined ? {} : { from }),
        ...(to === undefined ? {} : { to }),
        ...(asOf === undefined ? {} : { as_of: asOf }),
        ...(datasourceUids === undefined || datasourceUids.length === 0
          ? {}
          : { datasource_uids: datasourceUids }),
        ...(services === undefined || services.length === 0
          ? {}
          : { services }),
        ...(signal === undefined ? {} : { signal }),
        ...(context === undefined || context.length === 0 ? {} : { context }),
        ...(observationId === undefined
          ? {}
          : { observation_id: observationId }),
        ...optionalZone(askZone(timeZone)),
        ...(model === undefined ? {} : { model }),
        ...(effort === undefined ? {} : { effort }),
        ...(buildNew === true ? { build_new: true } : {}),
        ...(agent === undefined ? {} : { agent }),
        ...(threadId === undefined ? {} : { thread_id: threadId }),
      },
    })
  ).then(unwrap)
}

function useObservebaseMutation<Result>(
  select: (started: Awaited<ReturnType<typeof postObservebase>>) => Result
) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationKey: observebaseKeys.create(),
    mutationFn: async (input: ObservebaseInput) => {
      const started = await postObservebase(input)
      recordRequest(queryClient, started.request)
      return select(started)
    },
    onError: (error) => {
      if (isAgentUnavailable(error)) {
        void queryClient.invalidateQueries({
          queryKey: observebaseKeys.agent(),
        })
      }
    },
  })
}

export function useCreateObservebaseRequest() {
  return useObservebaseMutation((started) => started.request)
}

export function useCreateObservebaseTurn() {
  return useObservebaseMutation((started) => started)
}

function useChatMutation<Input, Output>(
  id: string,
  send: (input: Input) => Promise<Output>,
  alsoRefresh: readonly QueryKey[] = []
) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: send,
    onSettled: () =>
      Promise.all(
        [
          observebaseKeys.mineAll(),
          observebaseKeys.request(id),
          ...alsoRefresh,
        ].map((queryKey) => queryClient.invalidateQueries({ queryKey }))
      ),
  })
}

export function useRenameChat(id: string) {
  return useChatMutation(
    id,
    (title: string) => {
      const trimmed = title.trim()
      return api
        .PATCH("/runs/{id}", {
          params: { path: { id } },
          body: { title: trimmed === "" ? null : trimmed },
        })
        .then(unwrap)
    },
    [observationKeys.all]
  )
}

export function usePinChat(id: string) {
  return useChatMutation(id, (pinned: boolean) =>
    api
      .PATCH("/runs/{id}", { params: { path: { id } }, body: { pinned } })
      .then(unwrap)
  )
}

export function useDeleteChatTurns(ids: readonly string[]) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      Promise.all(
        ids.map((id) =>
          api
            .POST("/runs/{id}/archive", { params: { path: { id } } })
            .then(unwrap)
        )
      ),
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: observebaseKeys.mineAll() }),
        ...ids.map((id) =>
          queryClient.invalidateQueries({
            queryKey: observebaseKeys.request(id),
          })
        ),
      ]),
  })
}

export function useCancelRequest(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .POST("/runs/{id}/cancel", { params: { path: { id } } })
        .then(unwrap)
        .then((body) => body.request),
    onSuccess: (request) => recordRequest(queryClient, request),
  })
}

export function useSaveAnswer(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .POST("/runs/{id}/observation", { params: { path: { id } } })
        .then(unwrap),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: observebaseKeys.request(id),
      })
      void queryClient.invalidateQueries({
        queryKey: observebaseKeys.mineAll(),
      })
      void queryClient.invalidateQueries({ queryKey: observationKeys.lists() })
    },
  })
}

export function useRetryRequest(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .POST("/runs/{id}/retry", { params: { path: { id } } })
        .then(unwrap)
        .then((body) => body.request),
    onSuccess: (request) => recordRequest(queryClient, request),
  })
}

export function useContinueRequest(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({
      note,
      extraCalls,
    }: {
      note?: string
      extraCalls?: number
    }) => {
      const trimmed = note?.trim() ?? ""
      const body = {
        ...(trimmed === "" ? {} : { note: trimmed }),
        ...(extraCalls === undefined ? {} : { extra_calls: extraCalls }),
      }
      return api
        .POST("/runs/{id}/continue", {
          params: { path: { id } },
          body: Object.keys(body).length === 0 ? undefined : body,
        })
        .then(unwrap)
        .then((body) => body.request)
    },
    onSuccess: (request) => {
      recordRequest(queryClient, request)
      void queryClient.invalidateQueries({
        queryKey: observebaseKeys.request(id),
      })
    },
  })
}

export function useConcludeRequest(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .POST("/runs/{id}/conclude", { params: { path: { id } } })
        .then(unwrap)
        .then((body) => body.request),
    onSuccess: (request) => {
      recordRequest(queryClient, request)
      if (request.id !== id) {
        void queryClient.invalidateQueries({
          queryKey: observebaseKeys.request(id),
        })
      }
    },
  })
}

export function useResumeRequest(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .POST("/runs/{id}/resume", { params: { path: { id } } })
        .then(unwrap)
        .then((body) => body.request),
    onSuccess: (request) => {
      recordRequest(queryClient, request)
      void queryClient.invalidateQueries({
        queryKey: observebaseKeys.request(id),
      })
    },
  })
}

export type RerunInput = {
  from: string
  to: string
  timeZone: string
  asOf?: string | null
}

export function useRerunRequest(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ from, to, timeZone, asOf }: RerunInput) =>
      api
        .POST("/runs/{id}/rerun", {
          params: { path: { id } },
          body: {
            from,
            to,
            time_zone: timeZone,
            ...(asOf === undefined ? {} : { as_of: asOf }),
          },
        })
        .then(unwrap)
        .then((body) => body.request),
    onSuccess: (request) => {
      recordRequest(queryClient, request)
      void queryClient.invalidateQueries({
        queryKey: observebaseKeys.request(id),
      })
    },
  })
}

export function useCreatePending(): boolean {
  return useIsMutating({ mutationKey: observebaseKeys.create() }) > 0
}

function isAgentUnavailable(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    error.status === 503 &&
    error.code === "agent_unavailable"
  )
}

export function describeSubmitError(error: unknown): {
  message: string
  inline: boolean
  invalid: boolean
} {
  if (error instanceof ApiError) {
    if (error.status === 400) {
      return { message: sentence(error.message), inline: true, invalid: true }
    }
    if (error.status === 429) {
      const message =
        error.code === "agent_busy"
          ? agentBusyMessage
          : error.code === "too_many_requests" ||
              error.code === "too_many_revisions"
            ? `${sentence(error.message)} Try again when one finishes.`
            : tooManyRequestsMessage
      return { message, inline: true, invalid: false }
    }
    if (isAgentUnavailable(error)) {
      return { message: agentOffMessage, inline: true, invalid: false }
    }
    if (error.status === 409 && error.code === "invalid_transition") {
      return {
        message: "This request can no longer be tried again.",
        inline: false,
        invalid: false,
      }
    }
  }
  return {
    message: problemText(error, { fallback: "The request could not be sent." }),
    inline: false,
    invalid: false,
  }
}
