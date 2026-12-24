import { queryOptions, useQuery } from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { meKeys } from "@/api/keys"
import type { paths } from "@/api/schema.gen"

type Me = paths["/me"]["get"]["responses"][200]["content"]["application/json"]

export type ServerOffers = Pick<
  Me,
  | "builtin_agent"
  | "studio"
  | "public_links"
  | "mcp_server"
  | "webhooks"
  | "mcp_sources"
>

export const everythingOffered: ServerOffers = {
  builtin_agent: true,
  studio: true,
  public_links: true,
  mcp_server: true,
  webhooks: true,
  mcp_sources: true,
}

export function studioName(studio: boolean): string {
  return studio ? "Agent Studio" : "Agents"
}

export function meQuery() {
  return queryOptions({
    queryKey: meKeys.current(),
    queryFn: ({ signal }) => api.GET("/me", { signal }).then(unwrap),
    staleTime: Infinity,
  })
}

export function useServerOffers(): ServerOffers {
  return useQuery(meQuery()).data ?? everythingOffered
}
