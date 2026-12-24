import { useState } from "react"
import { useQueries, useQuery } from "@tanstack/react-query"

import { RelativeTime } from "@/components/relative-time"
import {
  DatasourceAccessDecision,
  decisionText,
  type Decision,
} from "@/inbox/datasource-access"

import {
  accessRequestsQuery,
  type DatasourceAccessRequest,
} from "./admin-queries"
import { datasourcesQuery, type DatasourceStatus } from "./queries"

type Row = { request: DatasourceAccessRequest; name: string }

export function decidable(datasources: readonly DatasourceStatus[]) {
  return datasources.filter(
    (datasource) =>
      datasource.source === "app" && datasource.audience === "admins"
  )
}

export function AccessRequestsSection({
  onGranted,
}: {
  onGranted: (uid: string) => void
}) {
  const [decided, setDecided] = useState<string | null>(null)
  const listed = useQuery(datasourcesQuery())
  const restricted = decidable(listed.data ?? [])
  const lists = useQueries({
    queries: restricted.map((datasource) =>
      accessRequestsQuery(datasource.uid)
    ),
  })
  const rows: Row[] = restricted
    .flatMap((datasource, index) =>
      (lists[index]?.data ?? []).map((request) => ({
        request,
        name: datasource.name === "" ? datasource.uid : datasource.name,
      }))
    )
    .sort((a, b) => b.request.created_at.localeCompare(a.request.created_at))

  function decide(row: Row, decision: Decision) {
    setDecided(decisionText(decision, row.name))
    if (decision === "grant") onGranted(row.request.datasource_uid)
  }

  if (rows.length === 0 && decided === null) return null
  return (
    <section aria-labelledby="access-requests-heading" className="mb-10">
      <h2 id="access-requests-heading" className="mb-3 text-base font-semibold">
        Access requests
      </h2>
      {rows.length === 0 ? null : (
        <ul className="flex flex-col divide-y rounded-card border">
          {rows.map((row) => (
            <li
              key={row.request.id}
              className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-3 py-2.5"
            >
              <div className="flex min-w-0 flex-col gap-0.5">
                <p className="text-13">
                  <span className="font-medium">
                    {row.request.requested_by.name}
                  </span>{" "}
                  asks to read{" "}
                  <span className="font-medium wrap-anywhere">{row.name}</span>
                </p>
                <p className="text-xs text-muted-foreground">
                  {row.request.reason === "" ? null : (
                    <span className="wrap-anywhere">
                      {row.request.reason} ·{" "}
                    </span>
                  )}
                  <RelativeTime iso={row.request.created_at} />
                </p>
              </div>
              <DatasourceAccessDecision
                requestId={row.request.id}
                name={row.name}
                onDecided={(decision) => decide(row, decision)}
              />
            </li>
          ))}
        </ul>
      )}
      {decided === null ? null : (
        <p role="status" className="mt-2 text-xs text-muted-foreground">
          {decided}
        </p>
      )}
    </section>
  )
}
