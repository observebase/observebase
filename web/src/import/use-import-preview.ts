import { useQuery } from "@tanstack/react-query"

import { previewFailure } from "./errors"
import { previewQuery, type Mapping, type Source } from "./queries"
import { summaryLine } from "./read-source"
import { blockingReason } from "./report"

export function useImportPreview(source: Source | null, mapping: Mapping) {
  const preview = useQuery(previewQuery(source, mapping))
  const { data } = preview
  const error = preview.isError ? previewFailure(preview.error) : null
  const notReadyReason =
    data && !data.ready
      ? (blockingReason(data.datasources) ??
        "Some datasources are not configured.")
      : null

  function hint() {
    if (data) return summaryLine(data.summary)
    return error ? "" : "Reading the dashboard..."
  }

  return {
    data,
    error,
    stale: preview.isPlaceholderData,
    notReadyReason,
    unreadable: error !== null && !error.retry && !error.resetMapping,
    hint: hint(),
    retry: () => void preview.refetch(),
  }
}

export type ImportPreview = ReturnType<typeof useImportPreview>
export type ExistingImport = NonNullable<ImportPreview["data"]>["existing"]
