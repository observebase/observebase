import { useId, useMemo, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { LoaderCircleIcon, PuzzleIcon } from "lucide-react"

import { StatusLabel } from "@/components/status-label"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { useDisabledReason } from "@/components/ui/disabled-reason"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { datasourceKindLabel } from "@/import/report"

import { grafanaProblemText } from "./connection-problems"
import {
  mappingToSend,
  openMatches,
  prefilledMapping,
  supported,
  unsupported,
  type GrafanaDatasource,
  type Picks,
} from "./mapping"
import {
  grafanaDatasourcesQuery,
  grafanaFoldersQuery,
  useStartImport,
  type GrafanaConnection,
  type GrafanaFolder,
  type GrafanaImport,
} from "./queries"
import { SettingsCard, SettingsProblem } from "@/settings/settings-card"

function datasourceId(datasource: GrafanaDatasource): string {
  return datasource.uid
}

type Props = {
  connection: GrafanaConnection
  onCancel: () => void
  onStarted: (sync: GrafanaImport) => void
}

type Scope = "all" | "some"

function plural(n: number, one: string, many: string) {
  return `${n} ${n === 1 ? one : many}`
}

export function ImportLauncher({ connection, onCancel, onStarted }: Props) {
  const folders = useQuery(grafanaFoldersQuery(connection.id))
  const datasources = useQuery(grafanaDatasourcesQuery(connection.id))
  const start = useStartImport()
  const [scope, setScope] = useState<Scope>("all")
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set())
  const [changes, setChanges] = useState<Picks>({})
  const picks = useMemo(
    () => ({ ...prefilledMapping(datasources.data ?? []), ...changes }),
    [datasources.data, changes]
  )
  const nothingChosen = scope === "some" && chosen.size === 0
  const chooseReason = useDisabledReason(nothingChosen ? "Pick a folder" : null)
  const title = `Import from ${connection.name}`

  if (folders.isError || datasources.isError) {
    const failed = folders.isError ? folders : datasources
    return (
      <SettingsCard title={title}>
        <SettingsProblem
          title="Could not read this Grafana"
          detail={grafanaProblemText(failed.error)}
          retrying={failed.isFetching}
          onRetry={() => void failed.refetch()}
        />
      </SettingsCard>
    )
  }
  if (folders.data === undefined || datasources.data === undefined) {
    return (
      <SettingsCard title={title}>
        <div className="flex flex-col gap-2 p-4" aria-busy="true">
          <Skeleton className="h-4 w-48" />
          <Skeleton className="h-4 w-64" />
        </div>
      </SettingsCard>
    )
  }

  const list = datasources.data
  const open = openMatches(list, picks)

  function toggle(uid: string, on: boolean) {
    setChosen((current) => {
      const next = new Set(current)
      if (on) next.add(uid)
      else next.delete(uid)
      return next
    })
  }

  function begin() {
    if (nothingChosen || start.isPending) return
    const mapping = mappingToSend(list, picks)
    start.mutate(
      {
        connectionId: connection.id,
        body: {
          folders: scope === "all" ? "all" : [...chosen],
          ...(Object.keys(mapping).length === 0 ? {} : { mapping }),
        },
      },
      { onSuccess: onStarted }
    )
  }

  return (
    <SettingsCard title={title}>
      <FolderChoice
        folders={folders.data}
        scope={scope}
        chosen={chosen}
        onScope={setScope}
        onToggle={toggle}
      />
      <DatasourceChoice
        datasources={list}
        picks={picks}
        onPick={(uid, pick) =>
          setChanges((current) => ({ ...current, [uid]: pick }))
        }
      />
      <div className="flex flex-col gap-3 px-4 py-3">
        {open > 0 ? (
          <StatusLabel tone="warning">
            {plural(open, "datasource", "datasources")} with no match
          </StatusLabel>
        ) : null}
        {start.isError ? (
          <Alert variant="destructive">
            <AlertDescription>
              {grafanaProblemText(start.error)}
            </AlertDescription>
          </Alert>
        ) : null}
        <div className="flex flex-wrap items-center gap-2">
          <Button
            disabled={nothingChosen || start.isPending}
            focusableWhenDisabled
            aria-busy={start.isPending}
            onClick={begin}
            {...chooseReason.props}
          >
            {start.isPending ? (
              <LoaderCircleIcon
                aria-hidden="true"
                className="motion-safe:animate-spin"
              />
            ) : null}
            Start import
          </Button>
          <Button variant="outline" onClick={onCancel}>
            Cancel
          </Button>
          {chooseReason.hint}
        </div>
      </div>
    </SettingsCard>
  )
}

function FolderChoice({
  folders,
  scope,
  chosen,
  onScope,
  onToggle,
}: {
  folders: GrafanaFolder[]
  scope: Scope
  chosen: ReadonlySet<string>
  onScope: (scope: Scope) => void
  onToggle: (uid: string, on: boolean) => void
}) {
  const legendId = useId()
  const total = folders.reduce((sum, folder) => sum + folder.dashboards, 0)
  return (
    <div
      role="group"
      aria-labelledby={legendId}
      className="flex flex-col gap-2 border-b px-4 py-3"
    >
      <h3 id={legendId} className="mb-1 text-13 font-medium">
        Folders
      </h3>
      <RadioGroup
        value={scope}
        onValueChange={(next: unknown) => {
          if (next === "all" || next === "some") onScope(next)
        }}
      >
        <label className="flex items-center gap-2 text-13">
          <RadioGroupItem value="all" />
          All folders ({plural(total, "dashboard", "dashboards")})
        </label>
        <label className="flex items-center gap-2 text-13">
          <RadioGroupItem value="some" />
          Choose folders
        </label>
      </RadioGroup>
      {scope === "some" ? (
        <div className="flex flex-col gap-1.5 pl-6">
          <ul className="flex flex-col gap-1.5">
            {folders.map((folder) => (
              <li key={folder.uid}>
                <label className="flex items-center gap-2 text-13">
                  <Checkbox
                    checked={chosen.has(folder.uid)}
                    onCheckedChange={(on) => onToggle(folder.uid, on)}
                  />
                  <span className="wrap-anywhere">{folder.title}</span>
                  <span className="text-muted-foreground">
                    ({folder.dashboards})
                  </span>
                </label>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </div>
  )
}

function Match({
  datasource,
  value,
  onPick,
}: {
  datasource: GrafanaDatasource
  value: string | null
  onPick: (uid: string, pick: string) => void
}) {
  const kind = datasourceKindLabel(datasource.kind ?? "")
  if (datasource.candidates.length === 0) {
    return (
      <span className="inline-flex items-center gap-1.5 text-muted-foreground">
        <PuzzleIcon aria-hidden="true" className="size-3.5 flex-none" />
        No {kind} datasource configured, shown as placeholders
      </span>
    )
  }
  const items = datasource.candidates.map((uid) => ({
    value: uid,
    label: `${uid} (${kind})`,
  }))
  return (
    <Select
      items={items}
      value={value}
      onValueChange={(pick) => pick && onPick(datasource.uid, pick)}
    >
      <SelectTrigger
        aria-label={`Datasource for ${datasource.name}`}
        className="w-full max-w-60"
      >
        <SelectValue placeholder="Choose a datasource" />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function datasourceColumns(
  picks: Picks,
  onPick: (uid: string, pick: string) => void
): DataGridColumn<GrafanaDatasource>[] {
  return [
    {
      id: "name",
      header: "In Grafana",
      minWidth: 160,
      autoHeight: true,
      cell: (datasource) => (
        <span className="py-2 wrap-anywhere">{datasource.name}</span>
      ),
    },
    {
      id: "type",
      header: "Type",
      width: 140,
      cell: (datasource) => (
        <span className="font-mono text-xs">{datasource.type}</span>
      ),
    },
    {
      id: "use",
      header: "Use in Observebase",
      minWidth: 220,
      flex: 1.5,
      cell: (datasource) => (
        <Match
          datasource={datasource}
          value={picks[datasource.uid] ?? null}
          onPick={onPick}
        />
      ),
    },
  ]
}

function DatasourceChoice({
  datasources,
  picks,
  onPick,
}: {
  datasources: GrafanaDatasource[]
  picks: Picks
  onPick: (uid: string, pick: string) => void
}) {
  const matchable = supported(datasources)
  const others = unsupported(datasources).length
  return (
    <div className="flex flex-col gap-2 border-b px-4 py-3">
      <h3 className="text-13 font-medium">Datasources</h3>
      {matchable.length > 0 ? (
        <DataGrid
          label="Datasources"
          rows={matchable}
          columns={datasourceColumns(picks, onPick)}
          rowId={datasourceId}
        />
      ) : (
        <p className="text-13 text-muted-foreground">
          No supported datasources
        </p>
      )}
      {others > 0 ? (
        <p className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
          <PuzzleIcon aria-hidden="true" className="size-3.5 flex-none" />
          {plural(others, "datasource", "datasources")} not supported
        </p>
      ) : null}
    </div>
  )
}
