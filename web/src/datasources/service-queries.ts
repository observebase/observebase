import { queryOptions } from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { datasourceKeys } from "@/api/keys"
import { panelRequestLimiter } from "@/dashboards/limiter"

import type { ServiceSignal } from "./services"

export function servicesQuery(uid: string, signal: ServiceSignal) {
  return queryOptions({
    queryKey: datasourceKeys.services(uid, signal),
    queryFn: ({ signal: aborted }) =>
      panelRequestLimiter.run(
        () =>
          api
            .GET("/datasources/{uid}/services", {
              params: { path: { uid }, query: { signal } },
              signal: aborted,
            })
            .then(unwrap),
        aborted
      ),
    staleTime: 60_000,
    retry: false,
  })
}
