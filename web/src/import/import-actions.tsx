import { Link } from "@tanstack/react-router"

import { Button, buttonVariants } from "@/components/ui/button"
import { dashboardLink } from "@/lib/links"
import { cn } from "@/lib/utils"

import type { ExistingImport, ImportPreview } from "./use-import-preview"
import type { RunImport } from "./use-run-import"

export function FinishedActions({
  created: { dashboard },
  onStartOver,
}: {
  created: NonNullable<RunImport["created"]>
  onStartOver: () => void
}) {
  return (
    <>
      <Button variant="outline" className="font-normal" onClick={onStartOver}>
        Import another
      </Button>
      <Link
        {...dashboardLink(dashboard.id, dashboard.title)}
        className={cn(buttonVariants())}
      >
        Open dashboard
      </Link>
    </>
  )
}

function importLabel(fromSpec: boolean, saving: boolean): string {
  if (saving) return fromSpec ? "Creating..." : "Importing..."
  return fromSpec ? "Create dashboard" : "Import as new dashboard"
}

function mayImport({ data, notReadyReason, stale }: ImportPreview): boolean {
  return data !== undefined && notReadyReason === null && !stale
}

export function ImportActions({
  existing,
  fromSpec,
  saving,
  preview,
  statusId,
  onImport,
}: {
  existing: ExistingImport
  fromSpec: boolean
  saving: boolean
  preview: ImportPreview
  statusId: string
  onImport: (update?: string) => void
}) {
  const disabled = saving || (!fromSpec && !mayImport(preview))
  return (
    <>
      <Link
        to="/"
        className={cn(buttonVariants({ variant: "outline" }), "font-normal")}
      >
        Cancel
      </Link>
      {preview.unreadable ? null : (
        <>
          {existing?.can_update ? (
            <Button
              variant="outline"
              className="font-normal"
              disabled={disabled}
              onClick={() => onImport(existing.dashboard_id)}
            >
              Update {existing.title}
            </Button>
          ) : null}
          <Button
            disabled={disabled}
            aria-busy={saving || undefined}
            aria-describedby={preview.notReadyReason ? statusId : undefined}
            onClick={() => onImport()}
          >
            {importLabel(fromSpec, saving)}
          </Button>
        </>
      )}
    </>
  )
}
