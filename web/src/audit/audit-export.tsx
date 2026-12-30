import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { DownloadIcon, XIcon } from "lucide-react"

import type { AuditWindowKey } from "@/api/keys"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { DropdownMenuItem } from "@/components/ui/dropdown-menu"

import {
  auditExportUrl,
  downloadStartedText,
  exportLimitText,
  startDownload,
  type ExportFormat,
} from "./export"
import { auditHistogramQuery } from "./queries"

export function useAuditExport(window: AuditWindowKey | null) {
  const queryClient = useQueryClient()
  const [pending, setPending] = useState(false)
  const [notice, setNotice] = useState<string | null>(null)

  async function start(format: ExportFormat) {
    if (window === null || pending) return
    setPending(true)
    setNotice(null)
    const total = await queryClient
      .query({ ...auditHistogramQuery(window), staleTime: "static" })
      .then((histogram) => histogram.total)
      .catch(() => null)
    setPending(false)
    setNotice(total === null ? null : exportLimitText(total))
    startDownload(auditExportUrl(window, format))
    toast.success(downloadStartedText(format))
  }

  return { pending, notice, start, dismiss: () => setNotice(null) }
}

const formats: readonly { format: ExportFormat; label: string }[] = [
  { format: "ndjson", label: "Export as NDJSON" },
  { format: "csv", label: "Export as CSV" },
]

export function ExportItems({
  disabled,
  onExport,
}: {
  disabled: boolean
  onExport: (format: ExportFormat) => void
}) {
  return formats.map(({ format, label }) => (
    <DropdownMenuItem
      key={format}
      disabled={disabled}
      className="narrow:min-h-11"
      onClick={() => onExport(format)}
    >
      <DownloadIcon aria-hidden="true" />
      {label}
    </DropdownMenuItem>
  ))
}

export function ExportNotice({
  notice,
  onDismiss,
}: {
  notice: string
  onDismiss: () => void
}) {
  return (
    <Alert role="alert">
      <AlertDescription className="flex items-start justify-between gap-3">
        <p>{notice}</p>
        <Button
          size="icon-xs"
          aria-label="Dismiss"
          className="text-foreground"
          onClick={onDismiss}
        >
          <XIcon aria-hidden="true" />
        </Button>
      </AlertDescription>
    </Alert>
  )
}
