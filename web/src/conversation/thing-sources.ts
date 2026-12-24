import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query"

import { ApiError } from "@/api/errors"
import { latestDashboardQuery } from "@/dashboards/queries"
import { datasourcesQuery, type DatasourceStatus } from "@/datasources/queries"
import { servicesQuery } from "@/datasources/service-queries"
import { workspaceSearchQuery } from "@/shell/palette-queries"

import type { Readability, Thing, ThingKind, ThingToken } from "./tokens"

const shownLimit = 8
const servicesStaleMs = 5 * 60_000

const kindOrder: readonly ThingKind[] = [
  "service",
  "dashboard",
  "panel",
  "datasource",
  "saved_search",
]

function searchable(term: string): boolean {
  return /[\p{L}\p{Nd}]/u.test(term)
}

function matches(thing: Thing, term: string): boolean {
  return thing.name.toLowerCase().includes(term.trim().toLowerCase())
}

function datasourceThing(source: DatasourceStatus): Thing {
  return {
    kind: "datasource",
    id: source.uid,
    name: source.name === "" ? source.uid : source.name,
    detail: source.type,
  }
}

export function rankThings(things: readonly Thing[], term: string): Thing[] {
  const seen = new Set<string>()
  return things
    .filter((thing) => matches(thing, term))
    .filter((thing) => {
      const key = `${thing.kind}:${thing.id}`
      if (seen.has(key)) return false
      seen.add(key)
      return true
    })
    .sort((a, b) => {
      const byKind = kindOrder.indexOf(a.kind) - kindOrder.indexOf(b.kind)
      if (byKind !== 0) return byKind
      const aStarts = a.name.toLowerCase().startsWith(term.toLowerCase())
      const bStarts = b.name.toLowerCase().startsWith(term.toLowerCase())
      return Number(bStarts) - Number(aStarts)
    })
    .slice(0, shownLimit)
}

export function useThingOptions(
  term: string | null,
  pageThings: readonly Thing[]
): { things: Thing[]; loading: boolean } {
  const open = term !== null
  const needle = term ?? ""
  const datasources = useQuery({ ...datasourcesQuery(), enabled: open })
  const traceSources = (datasources.data ?? []).filter(
    (source) => source.trace_search === true
  )
  const services = useQueries({
    queries: traceSources.map((source) => ({
      ...servicesQuery(source.uid, "traces"),
      staleTime: servicesStaleMs,
      enabled: open,
    })),
  })
  const search = useQuery({
    ...workspaceSearchQuery(needle),
    enabled: open && searchable(needle),
  })
  if (!open) return { things: [], loading: false }
  const found: Thing[] = [
    ...traceSources.flatMap((source, index) =>
      (services[index]?.data?.services ?? []).map((name) => ({
        kind: "service" as const,
        id: `${source.uid}/${name}`,
        name,
        detail: `Service in ${source.name === "" ? source.uid : source.name}`,
        datasource: source.uid,
      }))
    ),
    ...(searchable(needle) ? (search.data ?? []) : []).flatMap(
      (result): Thing[] =>
        result.kind === "dashboard" || result.kind === "saved_search"
          ? [
              {
                kind: result.kind,
                id: result.id,
                name: result.title,
                detail:
                  result.kind === "dashboard" ? "Dashboard" : "Saved search",
              },
            ]
          : []
    ),
    ...pageThings,
    ...(datasources.data ?? []).map(datasourceThing),
  ]
  return {
    things: rankThings(found, needle),
    loading:
      datasources.isPending ||
      (searchable(needle) && search.isFetching) ||
      services.some((result) => result.isPending),
  }
}

function notFound(error: unknown): boolean {
  return (
    error instanceof ApiError && (error.status === 404 || error.status === 403)
  )
}

export function useReadability(tokens: readonly ThingToken[]): Readability {
  const queryClient = useQueryClient()
  const needsSources = tokens.some(
    (token) =>
      token.thing.kind === "datasource" || token.thing.kind === "service"
  )
  const datasources = useQuery({
    ...datasourcesQuery(),
    enabled: needsSources,
  })
  const dashboardIds = [
    ...new Set(
      tokens
        .filter((token) => token.thing.kind === "dashboard")
        .map((token) => token.thing.id)
    ),
  ]
  const dashboards = useQueries({
    queries: dashboardIds.map((id) => ({
      ...latestDashboardQuery(queryClient, id),
      retry: false,
    })),
  })
  const listed = datasources.data
  return (thing) => {
    switch (thing.kind) {
      case "datasource":
      case "service": {
        if (listed === undefined) return undefined
        const uid = thing.kind === "datasource" ? thing.id : thing.datasource
        return listed.some((source) => source.uid === uid)
      }
      case "dashboard": {
        const result = dashboards[dashboardIds.indexOf(thing.id)]
        if (result === undefined) return undefined
        return notFound(result.error) ? false : undefined
      }
      case "panel":
      case "saved_search":
        return undefined
    }
  }
}
