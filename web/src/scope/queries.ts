import { queryOptions } from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { signalKeys, type SignalName } from "@/api/keys"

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
