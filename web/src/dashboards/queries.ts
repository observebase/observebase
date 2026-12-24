import {
  queryOptions,
  useMutation,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import {
  dashboardKeys,
  datasourceKeys,
  folderKeys,
  importKeys,
  observebaseKeys,
  pinKeys,
  proposalKeys,
  userKeys,
} from "@/api/keys"
import type { paths } from "@/api/schema.gen"
import { showsEndedDraft } from "@/observebase/draft"
import type { Dashboard } from "@/spec"

import { useDeletedDashboards } from "./live/deleted-store"
import type { SaveOutcome } from "./save-outcome"

export type DashboardEnvelope =
  paths["/dashboards/{id}"]["get"]["responses"][200]["content"]["application/json"]
export type PanelDataResponse =
  paths["/dashboards/{id}/versions/{version}/panels/{panel_id}/data"]["get"]["responses"][200]["content"]["application/json"]
export type WireFrame = PanelDataResponse["frames"][number]
export type PanelDataMeta = PanelDataResponse["meta"]

export function asDashboardSpec(raw: unknown): Dashboard {
  if (!isDashboardShape(raw)) throw new Error("Server returned an invalid Spec")
  return raw
}

function isDashboardShape(raw: unknown): raw is Dashboard {
  return (
    typeof raw === "object" &&
    raw !== null &&
    "specVersion" in raw &&
    raw.specVersion === "0" &&
    "panels" in raw &&
    Array.isArray(raw.panels)
  )
}

export function latestDashboardQuery(queryClient: QueryClient, id: string) {
  const fetchIgnoringTheAbortSignal = async () => {
    const body = await api
      .GET("/dashboards/{id}", { params: { path: { id } } })
      .then(unwrap)
    useDeletedDashboards.getState().clearDeleted(id)
    queryClient.setQueryData(
      dashboardKeys.version(id, body.version.version),
      body
    )
    void queryClient.invalidateQueries({
      queryKey: observebaseKeys.requests(),
      predicate: ({ state }) =>
        showsEndedDraft(state.data, id, body.draft?.run_id),
    })
    return body
  }
  return queryOptions({
    queryKey: dashboardKeys.latest(id),
    queryFn: fetchIgnoringTheAbortSignal,
    staleTime: 10_000,
  })
}

export async function refreshDashboard(
  queryClient: QueryClient,
  id: string
): Promise<void> {
  await queryClient.query({
    ...latestDashboardQuery(queryClient, id),
    staleTime: 0,
  })
}

export function dashboardVersionQuery(id: string, version: number) {
  return queryOptions({
    queryKey: dashboardKeys.version(id, version),
    queryFn: ({ signal }) =>
      api
        .GET("/dashboards/{id}/versions/{version}", {
          params: { path: { id, version } },
          signal,
        })
        .then(unwrap),
    staleTime: Infinity,
  })
}

function useStoreSavedVersion(id: string) {
  const queryClient = useQueryClient()
  return async (body: DashboardEnvelope) => {
    const latest = { queryKey: dashboardKeys.latest(id) }
    const reading = queryClient.isFetching(latest) > 0
    await queryClient.cancelQueries(latest)
    queryClient.setQueryData<DashboardEnvelope>(latest.queryKey, (cached) =>
      cached !== undefined && cached.version.version > body.version.version
        ? cached
        : { ...body, draft: cached?.draft ?? null }
    )
    if (reading) void queryClient.invalidateQueries(latest)
    queryClient.setQueryData(
      dashboardKeys.version(id, body.version.version),
      body
    )
    void queryClient.invalidateQueries({ queryKey: dashboardKeys.history(id) })
    void queryClient.invalidateQueries({ queryKey: dashboardKeys.list() })
  }
}

export type DashboardMove = { id: string; folderId: string }

export function useMoveDashboard(onlyId?: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationKey: dashboardKeys.moves(),
    ...(onlyId === undefined ? {} : { scope: { id: `move/${onlyId}` } }),
    mutationFn: (input: DashboardMove) =>
      api
        .PATCH("/dashboards/{id}", {
          params: { path: { id: input.id } },
          body: { folder_id: input.folderId },
        })
        .then(unwrap),
    onSettled: (_data, error, input) => {
      const refreshed = Promise.all(
        [
          dashboardKeys.list(),
          dashboardKeys.latest(input.id),
          folderKeys.all,
        ].map((queryKey) => queryClient.invalidateQueries({ queryKey }))
      )
      return error === null ? refreshed : undefined
    },
  })
}

export function useCreateDashboard() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: { spec: Dashboard; folderId: string }) =>
      api
        .POST("/dashboards", {
          body: {
            spec: { ...input.spec },
            folder_id: input.folderId,
          },
        })
        .then(unwrap),
    onSettled: () =>
      Promise.all(
        [
          dashboardKeys.list(),
          dashboardKeys.titles(),
          dashboardKeys.tags(),
          folderKeys.all,
        ].map((queryKey) => queryClient.invalidateQueries({ queryKey }))
      ),
  })
}

export function useDuplicateDashboard(sourceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: { title: string; folderId: string }) =>
      api
        .POST("/dashboards/{id}/duplicate", {
          params: { path: { id: sourceId } },
          body: { title: input.title, folder_id: input.folderId },
        })
        .then(unwrap),
    onSettled: () =>
      Promise.all(
        [
          dashboardKeys.list(),
          dashboardKeys.titles(),
          dashboardKeys.tags(),
          folderKeys.all,
        ].map((queryKey) => queryClient.invalidateQueries({ queryKey }))
      ),
  })
}

export function useDeleteDashboard(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationKey: dashboardKeys.deletes(id),
    mutationFn: () =>
      api.DELETE("/dashboards/{id}", { params: { path: { id } } }).then(unwrap),
    onSettled: () => refreshDashboardLists(queryClient),
  })
}

function refreshDashboardLists(queryClient: QueryClient) {
  return Promise.all(
    [
      dashboardKeys.list(),
      dashboardKeys.titles(),
      dashboardKeys.tags(),
      folderKeys.all,
      observebaseKeys.mineAll(),
      importKeys.all,
      datasourceKeys.all,
      userKeys.all,
      pinKeys.list(),
    ].map((queryKey) => queryClient.invalidateQueries({ queryKey }))
  )
}

export async function restoreDashboard(queryClient: QueryClient, id: string) {
  await api
    .POST("/dashboards/{id}/restore", { params: { path: { id } } })
    .then(unwrap)
  await refreshDashboardLists(queryClient)
}

export function forgetDashboard(queryClient: QueryClient, id: string) {
  queryClient.removeQueries({ queryKey: dashboardKeys.one(id) })
}

type VersionInput = {
  spec: Dashboard
  summary: string
  parent_version: number
  propose: boolean
}

export function sendVersion(
  id: string,
  input: VersionInput
): Promise<SaveOutcome> {
  return api
    .POST("/dashboards/{id}/versions", {
      params: { path: { id } },
      body: {
        spec: { ...input.spec },
        summary: input.summary,
        parent_version: input.parent_version,
        merge: "auto",
        ...(input.propose ? { propose_if_needed: true } : {}),
      },
    })
    .then((result) => saveOutcomeOf(unwrap(result)))
}

export function useAddVersion(id: string) {
  const storeOutcome = useStoreOutcome(id)
  return useMutation({
    mutationKey: dashboardKeys.saves(id),
    mutationFn: (input: VersionInput) => sendVersion(id, input),
    onSuccess: storeOutcome,
  })
}

type SavedBody =
  | (DashboardEnvelope & {
      merged_from?: { base_version: number; onto_version: number } | null
      warning?: string
    })
  | { proposal_id: string; revision: number; opened: boolean }

function saveOutcomeOf(body: SavedBody): SaveOutcome {
  if ("proposal_id" in body) {
    return {
      kind: "proposed",
      proposalId: body.proposal_id,
      revision: body.revision,
      opened: body.opened,
    }
  }
  return {
    kind: "saved",
    envelope: body,
    version: body.version.version,
    mergedFrom: body.merged_from ?? null,
    warning: body.warning ?? null,
  }
}

export function useStoreOutcome(id: string) {
  const queryClient = useQueryClient()
  const store = useStoreSavedVersion(id)
  return async (outcome: SaveOutcome) => {
    if (outcome.kind === "saved") return store(outcome.envelope)
    await queryClient.invalidateQueries({
      queryKey: proposalKeys.list(id, "open"),
    })
  }
}

export type PanelPatch = Pick<
  paths["/dashboards/{id}/panels"]["post"]["requestBody"]["content"]["application/json"],
  "upsert" | "delete" | "layout"
>

type PanelPatchInput = {
  patch: PanelPatch
  summary: string
  parent_version: number
  propose?: boolean
  acceptEmpty?: boolean
}

export function sendPanelPatch(
  id: string,
  input: PanelPatchInput
): Promise<SaveOutcome> {
  return api
    .POST("/dashboards/{id}/panels", {
      params: { path: { id } },
      body: {
        ...input.patch,
        summary: input.summary,
        parent_version: input.parent_version,
        ...(input.propose ? { propose_if_needed: true } : {}),
        ...(input.acceptEmpty ? { accept_empty: true } : {}),
      },
    })
    .then((result) => saveOutcomeOf(unwrap(result)))
}

export function usePatchPanels(id: string) {
  const storeOutcome = useStoreOutcome(id)
  return useMutation({
    mutationKey: dashboardKeys.saves(id),
    mutationFn: (input: PanelPatchInput) => sendPanelPatch(id, input),
    onSuccess: storeOutcome,
  })
}

export function useRestoreVersion(id: string) {
  const store = useStoreSavedVersion(id)
  return useMutation({
    mutationKey: dashboardKeys.saves(id),
    mutationFn: (input: {
      version: number
      parent_version: number
      summary?: string
    }) =>
      api
        .POST("/dashboards/{id}/versions/{version}/restore", {
          params: { path: { id, version: input.version } },
          body: {
            parent_version: input.parent_version,
            ...(input.summary === undefined ? {} : { summary: input.summary }),
          },
        })
        .then(unwrap),
    onSuccess: store,
  })
}
