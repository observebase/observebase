import { useMemo, useSyncExternalStore } from "react"
import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, problemText, unwrap } from "@/api/errors"
import { observationKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { useNow } from "@/components/relative-time"
import { scopedKey } from "@/lib/scoped-storage"
import { observebaseRequestQuery } from "@/observebase/queries"

import {
  longestPage,
  readHistory,
  restoreBlock,
  type BlockVersion,
} from "../page-history-queries"
import type { Block, Observation } from "../queries"

type FoundEdit = {
  version: BlockVersion
  before:
    | { kind: "version"; version: BlockVersion }
    | { kind: "nothing" }
    | { kind: "unknown" }
}

export type AgentEdit = FoundEdit & {
  askedBy: components["schemas"]["Author"] | null
}

const askedByPerson: ReadonlySet<
  components["schemas"]["AgentRequest"]["trigger"]
> = new Set(["user", "mention", "slack"])

const shownForMs = 24 * 60 * 60 * 1000
const mostPages = 5

function isRecent(iso: string, now: number): boolean {
  return now - Date.parse(iso) < shownForMs
}

function isAgentRun({ author }: BlockVersion): boolean {
  return author.agent !== null && author.run_id !== null
}

export function agentEditsIn(
  versions: readonly BlockVersion[],
  isWhole: boolean,
  now: number
): FoundEdit[] {
  const latest = new Map<string, BlockVersion>()
  for (const version of versions) {
    if (!latest.has(version.block_id)) latest.set(version.block_id, version)
  }
  return [...latest.values()].flatMap((version): FoundEdit[] => {
    if (
      version.removed ||
      version.state !== "live" ||
      !isAgentRun(version) ||
      !isRecent(version.created_at, now)
    ) {
      return []
    }
    const previous = versions.find(
      ({ block_id, author }) =>
        block_id === version.block_id && author.run_id !== version.author.run_id
    )
    if (previous === undefined) {
      return [{ version, before: { kind: isWhole ? "nothing" : "unknown" } }]
    }
    return [
      {
        version,
        before: previous.removed
          ? { kind: "nothing" }
          : { kind: "version", version: previous },
      },
    ]
  })
}

async function withAsker(
  queryClient: QueryClient,
  edit: FoundEdit
): Promise<AgentEdit[]> {
  const run = await queryClient
    .query(observebaseRequestQuery(edit.version.author.run_id ?? ""))
    .catch(() => null)
  if (run === null) return [{ ...edit, askedBy: null }]
  return askedByPerson.has(run.trigger)
    ? [{ ...edit, askedBy: run.requested_by }]
    : []
}

async function readAgentEdits(
  queryClient: QueryClient,
  id: string,
  signal: AbortSignal
): Promise<AgentEdit[]> {
  const versions: BlockVersion[] = []
  let cursor: string | undefined
  let edits: FoundEdit[] = []
  for (let page = 0; page < mostPages; page++) {
    const read = await readHistory(
      id,
      {
        limit: longestPage,
        ...(cursor === undefined ? {} : { cursor }),
      },
      signal
    )
    versions.push(...read.versions)
    cursor = read.next_cursor ?? undefined
    edits = agentEditsIn(versions, cursor === undefined, Date.now())
    if (
      cursor === undefined ||
      edits.every(({ before }) => before.kind !== "unknown")
    ) {
      break
    }
  }
  const asked = await Promise.all(
    edits.map((edit) => withAsker(queryClient, edit))
  )
  return asked.flat()
}

const closedName = "observebase-agent-edits-closed"
const mostClosed = 200
const listeners = new Set<() => void>()

function closedText(): string {
  const key = scopedKey(closedName)
  try {
    return (key === null ? null : localStorage.getItem(key)) ?? ""
  } catch {
    return ""
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

function idOf({ version }: AgentEdit): string {
  return `${version.block_id}:${version.version}`
}

export function closeAgentEdit(edit: AgentEdit) {
  const key = scopedKey(closedName)
  if (key === null) return
  const closed = [...closedText().split(" "), idOf(edit)].slice(-mostClosed)
  try {
    localStorage.setItem(key, closed.join(" ").trim())
  } catch {
    return
  }
  for (const listener of listeners) listener()
}

const noEdits: readonly AgentEdit[] = []

export function useAgentEdits(
  observation: Observation,
  blocks: readonly Block[]
): readonly AgentEdit[] {
  const now = useNow()
  const queryClient = useQueryClient()
  const mayHaveEdits = blocks.some(
    (block) => block.agent_text && isRecent(block.updated_at, now)
  )
  const { data = noEdits } = useQuery({
    queryKey: [...observationKeys.history(observation.id), "agent-edits"],
    queryFn: ({ signal }) =>
      readAgentEdits(queryClient, observation.id, signal),
    enabled: mayHaveEdits,
  })
  const closed = useSyncExternalStore(subscribe, closedText)
  return useMemo(() => {
    const hidden = new Set(closed.split(" "))
    return data.filter(
      (edit) =>
        !hidden.has(idOf(edit)) &&
        blocks.some(
          ({ id, version }) =>
            id === edit.version.block_id && version === edit.version.version
        )
    )
  }, [data, closed, blocks])
}

export function useUndoAgentEdit(observationId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async ({ version, before }: AgentEdit) => {
      if (before.kind === "version") {
        await restoreBlock(
          version.block_id,
          version.version,
          before.version.version
        )
      } else {
        await api
          .DELETE("/blocks/{id}", {
            params: {
              path: { id: version.block_id },
              query: { version: version.version },
            },
          })
          .then(unwrap)
      }
    },
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: observationKeys.one(observationId),
      }),
  })
}

export function undoProblem(error: unknown): string {
  return error instanceof ApiError && error.code === "version_conflict"
    ? "This block changed after the agent's edit, so nothing was undone. Version history has the earlier text."
    : problemText(error)
}
