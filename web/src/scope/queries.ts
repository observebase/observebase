import { queryOptions } from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { signalKeys, type SignalName, type SignalParams } from "@/api/keys"

const signalStaleMs = 60_000

export function signalServicesQuery(
  window: string | undefined,
  kind?: SignalName
) {
  return queryOptions({
    queryKey: signalKeys.services(window, kind),
    queryFn: ({ signal }) =>
      api
        .GET("/signals/services", {
          params: {
            query: {
              ...(window === undefined ? {} : { window }),
              ...(kind === undefined ? {} : { signal: kind }),
            },
          },
          signal,
        })
        .then(unwrap),
    staleTime: signalStaleMs,
  })
}

function signalQuery(params: SignalParams) {
  return {
    ...(params.window === undefined ? {} : { window: params.window }),
    ...(params.services === undefined || params.services.length === 0
      ? {}
      : { service: params.services }),
    ...(params.datasources === undefined || params.datasources.length === 0
      ? {}
      : { datasource: params.datasources }),
    ...(params.asOf === undefined ? {} : { as_of: params.asOf }),
  }
}

export function suggestionsQuery(params: SignalParams) {
  return queryOptions({
    queryKey: signalKeys.suggestions(params),
    queryFn: ({ signal }) =>
      api
        .GET("/signals/suggestions", {
          params: {
            query: {
              ...signalQuery(params),
              limit: 4,
              ...(params.tz === undefined ? {} : { tz: params.tz }),
            },
          },
          signal,
        })
        .then(unwrap),
    staleTime: signalStaleMs,
  })
}
