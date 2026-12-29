import { Link } from "@tanstack/react-router"
import { CircleAlertIcon } from "lucide-react"

import { StatusLabel } from "@/components/status-label"
import { dashboardLink } from "@/lib/links"

import type { ExistingImport } from "./use-import-preview"
import type { RunImport } from "./use-run-import"

function Finished({
  id,
  created,
  result,
  fromSpec,
}: {
  id: string
  created: NonNullable<RunImport["created"]>
  result: RunImport["result"]
  fromSpec: boolean
}) {
  return (
    <div id={id} role="status" className="flex flex-col gap-1 text-13">
      <p>
        <StatusLabel tone="ok">
          {fromSpec ? "Created" : "Imported"} as {created.dashboard.title},
          version {created.version.version}
        </StatusLabel>
      </p>
      <p>In folder {created.dashboard.folder.title}.</p>
      {result?.folder_note ? <p>{result.folder_note}</p> : null}
      {result?.warning ? <p>{result.warning}</p> : null}
    </div>
  )
}

function AlreadyImported({
  existing,
}: {
  existing: NonNullable<ExistingImport>
}) {
  return (
    <p className="text-13">
      Already imported as{" "}
      <Link
        {...dashboardLink(existing.dashboard_id, existing.title)}
        className="font-medium underline"
      >
        {existing.title}
      </Link>{" "}
      (version {existing.version})
      {existing.can_update ? null : " - you cannot edit it"}
    </p>
  )
}

function Unfinished({
  id,
  problem,
  notReadyReason,
  existing,
}: {
  id: string
  problem: string | undefined
  notReadyReason: string | null
  existing: ExistingImport
}) {
  return (
    <div className="flex flex-col gap-1">
      {problem === undefined ? null : (
        <p role="alert" className="flex items-start gap-2 text-13">
          <CircleAlertIcon
            aria-hidden="true"
            className="mt-0.5 size-3.5 flex-none text-status-critical"
          />
          {problem}
        </p>
      )}
      {notReadyReason ? (
        <p id={id} className="text-xs text-muted-foreground">
          {notReadyReason}
        </p>
      ) : existing ? (
        <AlreadyImported existing={existing} />
      ) : null}
    </div>
  )
}

export function ImportStatus({
  id,
  run: { created, result, error },
  fromSpec,
  notReadyReason,
  existing,
}: {
  id: string
  run: RunImport
  fromSpec: boolean
  notReadyReason: string | null
  existing: ExistingImport
}) {
  if (!created && !error && !notReadyReason && !existing) return null
  return (
    <div className="min-w-0 flex-1">
      {created ? (
        <Finished
          id={id}
          created={created}
          result={result}
          fromSpec={fromSpec}
        />
      ) : (
        <Unfinished
          id={id}
          problem={error?.message}
          notReadyReason={notReadyReason}
          existing={existing}
        />
      )}
    </div>
  )
}
