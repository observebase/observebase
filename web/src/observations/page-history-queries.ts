import {
  infiniteQueryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, problemText, unwrap } from "@/api/errors"
import { observationKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { noCursor } from "@/lib/paging"

import type { Block } from "./queries"

type Schemas = components["schemas"]

export type BlockVersion = Schemas["ObservationBlockVersion"] & {
  suggested_by?: Schemas["Actor"] | null
}

const pageSize = 50
const longestPage = 100
const changedText =
  "The page changed in the meantime. Check the latest changes and try again."

function readHistory(
  id: string,
  query: { limit: number; cursor?: string },
  signal?: AbortSignal
): Promise<Schemas["ObservationHistory"]> {
  return api
    .GET("/observations/{id}/history", {
      params: { path: { id }, query },
      ...(signal === undefined ? {} : { signal }),
    })
    .then(unwrap)
}

export function pageHistoryQuery(id: string) {
  return infiniteQueryOptions({
    queryKey: observationKeys.history(id),
    initialPageParam: noCursor,
    queryFn: ({ pageParam, signal }) =>
      readHistory(
        id,
        {
          limit: pageSize,
          ...(pageParam === undefined ? {} : { cursor: pageParam }),
        },
        signal
      ),
    getNextPageParam: (last) => last.next_cursor ?? undefined,
  })
}

export function canReturnTo(
  version: BlockVersion,
  onPage: Block | undefined,
  latest: BlockVersion | undefined
): boolean {
  if (version.removed) return false
  const state = onPage?.state ?? latest?.state
  if (version.state === "requested" && state === "live") return false
  if (onPage === undefined) return latest?.removed === true
  return JSON.stringify(onPage.body) !== JSON.stringify(version.body)
}

function restoreBlock(blockId: string, version: number, toVersion: number) {
  return api
    .POST("/blocks/{id}/restore", {
      params: { path: { id: blockId } },
      body: { version, to_version: toVersion },
    })
    .then(unwrap)
}

export async function bringBackBlock(
  observationId: string,
  blockId: string
): Promise<Block> {
  let latest: BlockVersion | undefined
  let cursor: string | undefined
  do {
    const page = await readHistory(observationId, {
      limit: longestPage,
      ...(cursor === undefined ? {} : { cursor }),
    })
    for (const version of page.versions) {
      if (version.block_id !== blockId) continue
      latest ??= version
      if (version.removed) continue
      const { block } = await restoreBlock(
        blockId,
        latest.version,
        version.version
      )
      return block
    }
    cursor = page.next_cursor ?? undefined
  } while (cursor !== undefined)
  throw new ApiError(404, "not_found", "This block cannot be brought back")
}

function useRestore<Input>(
  id: string,
  call: (input: Input) => Promise<unknown>
) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: call,
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: observationKeys.one(id) }),
  })
}

export function useRestoreBlock(id: string) {
  return useRestore(
    id,
    ({ target, current }: { target: BlockVersion; current: number }) =>
      restoreBlock(target.block_id, current, target.version)
  )
}

export function useRestorePage(id: string) {
  return useRestore(id, (body: Schemas["RestoreObservationHistoryRequest"]) =>
    api
      .POST("/observations/{id}/history/restore", {
        params: { path: { id } },
        body,
      })
      .then(unwrap)
  )
}

export function restoreProblemText(error: unknown): string {
  return problemText(error, { codes: { version_conflict: changedText } })
}
