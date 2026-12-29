import { useId, useMemo, useState } from "react"
import { useQuery } from "@tanstack/react-query"

import { PageHeader } from "@/components/page-header"
import { foldersQuery } from "@/folders/queries"

import { DatasourcesCard } from "./datasources-card"
import { FolderCard } from "./folder-card"
import {
  automaticFolder,
  defaultFolder,
  folderChoices,
  readRememberedFolder,
  requestedFolder,
} from "./folder-choice"
import { FinishedActions, ImportActions } from "./import-actions"
import { ImportStatus } from "./import-status"
import type { Mapping, Source } from "./queries"
import { ReportCard } from "./report-card"
import { SourceCard } from "./source-card"
import { readSpecSource, specSummaryLine, type SpecSource } from "./spec-source"
import { useDroppedSource } from "./use-dropped-source"
import { useImportPreview, type ImportPreview } from "./use-import-preview"
import { useImportSource } from "./use-import-source"
import { useRunImport, type RunImport } from "./use-run-import"

function useFolderPick() {
  const folders = useQuery(foldersQuery())
  const [picked, setPicked] = useState<string | null>(null)
  const [remembered] = useState(readRememberedFolder)
  const choices = useMemo(
    () => folderChoices(folders.data ?? []),
    [folders.data]
  )
  const title = requestedFolder(
    picked ?? defaultFolder(remembered, choices),
    choices
  )
  return {
    choices,
    title,
    id: folders.data?.find((folder) => folder.title === title)?.id,
    failed: folders.isError,
    pick: setPicked,
  }
}

type SourceDetailsProps = {
  source: Source
  specSource: SpecSource | null
  mapping: Mapping
  folder: ReturnType<typeof useFolderPick>
  preview: ImportPreview
  run: RunImport
  onPickDatasource: (key: string, uid: string) => void
  onStartOver: () => void
}

function SourceDetails({
  source,
  specSource,
  mapping,
  folder,
  preview,
  run,
  onPickDatasource,
  onStartOver,
}: SourceDetailsProps) {
  const statusId = useId()
  const { created, result, saving } = run
  const { stale, notReadyReason, unreadable } = preview
  const fromSpec = specSource !== null
  const settled = created !== null || saving
  const existing = fromSpec ? null : (preview.data?.existing ?? null)
  const datasources =
    result?.import.datasources ??
    run.error?.datasources ??
    preview.data?.datasources
  const report = result?.import.report ?? preview.data?.report

  function start(update?: string) {
    if (specSource) {
      run.createFromSpec({ spec: specSource.spec, folderId: folder.id })
      return
    }
    run.importDashboard({ source, mapping, folder: folder.title, update })
  }

  return (
    <>
      {unreadable ? null : (
        <FolderCard
          choices={folder.choices}
          value={folder.title ?? automaticFolder}
          failed={folder.failed}
          disabled={settled}
          onChange={folder.pick}
        />
      )}
      {datasources ? (
        <DatasourcesCard
          datasources={datasources}
          mapping={mapping}
          onPick={onPickDatasource}
          disabled={stale || settled}
          busy={stale}
        />
      ) : null}
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <ImportStatus
          id={statusId}
          run={run}
          fromSpec={fromSpec}
          notReadyReason={notReadyReason}
          existing={existing}
        />
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {created ? (
            <FinishedActions created={created} onStartOver={onStartOver} />
          ) : (
            <ImportActions
              existing={existing}
              fromSpec={fromSpec}
              saving={saving}
              preview={preview}
              statusId={statusId}
              onImport={start}
            />
          )}
        </div>
      </div>
      {report ? (
        <ReportCard
          key={result ? "imported" : source.id}
          report={report}
          imported={result !== null}
          busy={stale}
        />
      ) : null}
    </>
  )
}

export function ImportPage({ admin }: { admin: boolean }) {
  const folder = useFolderPick()
  const run = useRunImport()
  const chosen = useImportSource({
    admin,
    saving: run.saving,
    onChange: run.reset,
  })
  const { source, mapping, refusal } = chosen
  const specSource = useMemo(
    () => (source ? readSpecSource(source.text) : null),
    [source]
  )
  const preview = useImportPreview(specSource ? null : source, mapping)
  const dragging = useDroppedSource(chosen.acceptFile, chosen.acceptJson)

  if (preview.error?.resetMapping && Object.keys(mapping).length > 0) {
    chosen.clearMapping()
  }

  return (
    <div className="mx-auto flex w-full max-w-[1080px] flex-col gap-4">
      <PageHeader
        title={specSource ? "Import a dashboard" : "Import from Grafana"}
      />
      <SourceCard
        source={source}
        admin={admin}
        fetching={chosen.fetching}
        hint={specSource ? specSummaryLine(specSource) : preview.hint}
        dragging={dragging && !run.saving}
        error={refusal ? { message: refusal, retry: false } : preview.error}
        onFile={chosen.acceptFile}
        onText={chosen.acceptPasted}
        onRetry={preview.retry}
      />
      {source ? (
        <SourceDetails
          source={source}
          specSource={specSource}
          mapping={mapping}
          folder={folder}
          preview={preview}
          run={run}
          onPickDatasource={chosen.pickDatasource}
          onStartOver={chosen.startOver}
        />
      ) : null}
    </div>
  )
}
