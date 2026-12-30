import { useId, useMemo, useState, useSyncExternalStore } from "react"
import { useQuery } from "@tanstack/react-query"
import {
  ChevronRightIcon,
  FilterXIcon,
  ListTreeIcon,
  PanelLeftCloseIcon,
} from "lucide-react"

import { Alert, AlertDescription } from "@/components/ui/alert"
import { fieldsWidth, storedWidth } from "@/components/dock/card-width"
import { ResizeHandle } from "@/components/dock/resize-handle"
import { Button } from "@/components/ui/button"
import { Count } from "@/components/ui/count"
import { Input } from "@/components/ui/input"
import { Sheet, SheetContent, SheetTrigger } from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { useAfterMainQuery } from "@/lib/use-after-main-query"
import { cn } from "@/lib/utils"
import { labelNamesQuery } from "@/panel-editor/queries"

import { shownError } from "./explore"
import {
  barPercent,
  basisNote,
  facetBasis,
  facetCountText,
  facetsErrorText,
  fieldRows,
  fieldsNote,
  filterQuery,
  kindBadge,
  kindTitle,
  logFacetsQuery,
  splitFields,
  storedFacetsOpen,
  storeFacetsOpen,
  topValues,
  topValuesTitle,
  type FacetField,
  type FacetValue,
  type FieldRow,
  type FilterMode,
  type LogFacets,
} from "./facets"
import { defaultLanguage, editableQuery } from "./query-form"
import { useLogsWorkspace } from "./workspace"

const iconButtonClass = "size-5 text-muted-foreground"

type Filter = (field: string, value: string, mode: FilterMode) => string | null

type Base = { data: LogFacets | undefined; pending: boolean }

function ValueRow({
  field,
  value,
  filter,
  apply,
}: {
  field: FacetField
  value: FacetValue
  filter: Filter
  apply: (query: string) => void
}) {
  const count = facetCountText(field, value)
  const unit = field.unit === "bytes" ? "" : " lines"
  const included = filter(field.name, value.value, "in")
  const excluded = filter(field.name, value.value, "out")
  return (
    <div
      role="group"
      aria-label={`${value.value}, ${count}${unit}`}
      className="grid grid-cols-[minmax(0,1fr)_2.5rem_auto] items-center gap-1.5 rounded-control py-0.5 pl-1 hover:bg-muted"
    >
      <div className="flex min-w-0 flex-col gap-0.5">
        <button
          type="button"
          title={value.value}
          aria-label={`Include ${field.name} ${value.value}`}
          disabled={included === null}
          className="truncate text-left font-mono text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed"
          onClick={() => included !== null && apply(included)}
        >
          {value.value === "" ? "(empty)" : value.value}
        </button>
        <span
          aria-hidden="true"
          className="h-1 rounded-control bg-series-1/60"
          style={{ width: `${barPercent(field, value)}%` }}
        />
      </div>
      <span className="text-right text-xs text-muted-foreground tabular-nums">
        {count}
      </span>
      <Tooltip>
        <TooltipTrigger
          render={
            <Button
              type="button"
              size="icon-xs"
              className={iconButtonClass}
              aria-label={`Exclude ${field.name} ${value.value}`}
              disabled={excluded === null}
              onClick={() => excluded !== null && apply(excluded)}
            />
          }
        >
          <FilterXIcon aria-hidden="true" />
        </TooltipTrigger>
        <TooltipContent>
          {excluded === null ? "Cannot edit this query" : "Exclude"}
        </TooltipContent>
      </Tooltip>
    </div>
  )
}

function FieldValues({
  row,
  base,
  filter,
  apply,
}: {
  row: FieldRow
  base: Base
  filter: Filter
  apply: (query: string) => void
}) {
  const { datasource, search, effectiveQuery, range } = useLogsWorkspace()
  const q = search.q
  const own = useQuery({
    ...logFacetsQuery(datasource.uid, {
      query: effectiveQuery ?? "",
      from: range.from,
      to: range.to,
      limit: topValues,
      fields: [row.name],
    }),
    enabled: q !== undefined && row.facet === null && !base.pending,
  })
  if (q === undefined) {
    return <p className="m-0 text-muted-foreground">Run a query first.</p>
  }
  const source = row.facet === null ? own.data : base.data
  const field =
    row.facet ?? own.data?.fields.find((item) => item.name === row.name)
  if (base.pending || (row.facet === null && own.isPending)) {
    return <Skeleton aria-hidden="true" className="h-8" />
  }
  if (
    source === undefined ||
    field === undefined ||
    field.values.length === 0
  ) {
    return <p className="m-0 text-muted-foreground">No values in this range.</p>
  }
  return (
    <>
      <div className="flex items-center justify-between gap-2">
        <span className="font-medium">
          {topValuesTitle(field.values.length)}
        </span>
        <span
          className="text-muted-foreground"
          title={basisNote(source, field)}
        >
          {facetBasis(source, field)}
        </span>
      </div>
      <div className="flex flex-col">
        {field.values.map((value) => (
          <ValueRow
            key={value.value}
            field={field}
            value={value}
            filter={filter}
            apply={apply}
          />
        ))}
      </div>
      <p className="m-0 text-muted-foreground">{basisNote(source, field)}</p>
    </>
  )
}

function FieldItem({
  row,
  expanded,
  onToggle,
  base,
  filter,
  apply,
}: {
  row: FieldRow
  expanded: boolean
  onToggle: () => void
  base: Base
  filter: Filter
  apply: (query: string) => void
}) {
  const panelId = useId()
  return (
    <li>
      <button
        type="button"
        aria-expanded={expanded}
        aria-controls={panelId}
        className="flex h-7 w-full items-center gap-1.5 rounded-control pr-1 pl-1.5 text-left text-xs outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring aria-expanded:bg-selection"
        onClick={onToggle}
      >
        <ChevronRightIcon
          aria-hidden="true"
          className={cn(
            "size-3 shrink-0 text-muted-foreground",
            expanded && "rotate-90"
          )}
        />
        <span
          aria-label={row.facet?.kind}
          title={row.facet ? kindTitle(row.facet.kind) : undefined}
          className="inline-grid h-4 w-[18px] shrink-0 place-items-center rounded-control bg-muted font-mono text-[9px] font-semibold text-muted-foreground"
        >
          {row.facet ? kindBadge(row.facet.kind) : null}
        </span>
        <span className="min-w-0 flex-1 truncate font-mono" title={row.name}>
          {row.name}
        </span>
      </button>
      {expanded ? (
        <div
          id={panelId}
          role="group"
          aria-label={`Top values of ${row.name}`}
          className="flex flex-col gap-1.5 py-1.5 pr-1 pl-5 text-xs"
        >
          <FieldValues row={row} base={base} filter={filter} apply={apply} />
        </div>
      ) : null}
    </li>
  )
}

function FieldGroup({
  title,
  rows,
  openField,
  setOpenField,
  base,
  filter,
  apply,
}: {
  title: string
  rows: readonly FieldRow[]
  openField: string | null
  setOpenField: (name: string | null) => void
  base: Base
  filter: Filter
  apply: (query: string) => void
}) {
  if (rows.length === 0) return null
  return (
    <section
      aria-label={`${title} fields`}
      className="flex flex-col gap-0.5 py-1"
    >
      <h3 className="m-0 flex items-center px-1.5 py-1 text-xs font-medium text-muted-foreground">
        {title}
        <Count value={rows.length} />
      </h3>
      <ul className="m-0 flex list-none flex-col gap-px p-0">
        {rows.map((row) => (
          <FieldItem
            key={row.name}
            row={row}
            expanded={openField === row.name}
            onToggle={() =>
              setOpenField(openField === row.name ? null : row.name)
            }
            base={base}
            filter={filter}
            apply={apply}
          />
        ))}
      </ul>
    </section>
  )
}

const noRoomQuery = "(max-width: 1000px)"

function subscribeRoom(onChange: () => void) {
  const media = window.matchMedia(noRoomQuery)
  media.addEventListener("change", onChange)
  return () => media.removeEventListener("change", onChange)
}

function useNoRoomForAside(): boolean {
  return useSyncExternalStore(
    subscribeRoom,
    () => window.matchMedia(noRoomQuery).matches,
    () => false
  )
}

function useFieldRows() {
  const { datasource, search, effectiveQuery, range, results } =
    useLogsWorkspace()
  const { uid, type } = datasource
  const asked = search.q !== undefined
  const { ready: linesAnswered, slow: timedOut } = useAfterMainQuery(
    results,
    JSON.stringify([uid, effectiveQuery, range.from, range.to])
  )
  const slow =
    timedOut || (shownError(results) !== null && results.data === undefined)
  const names = useQuery({
    ...labelNamesQuery(uid, { from: range.from, to: range.to }),
    enabled: type !== "clickhouse" && linesAnswered && !slow,
  })
  const facets = useQuery({
    ...logFacetsQuery(uid, {
      query: effectiveQuery ?? "",
      from: range.from,
      to: range.to,
      limit: topValues,
    }),
    enabled: asked && linesAnswered && !slow,
  })
  const base: Base = {
    data: facets.data,
    pending: asked && facets.isPending,
  }
  const rows = useMemo(
    () => fieldRows(names.data?.labels ?? [], facets.data?.fields ?? []),
    [names.data, facets.data]
  )
  const facetsError = shownError(facets)
  const problem =
    slow || facetsError === null ? null : facetsErrorText(facetsError)
  const loading =
    !slow &&
    problem === null &&
    rows.length === 0 &&
    (names.isLoading || base.pending)
  return {
    rows,
    base,
    slow,
    problem,
    loading,
    retry: () => void facets.refetch(),
  }
}

function useFieldFilter(onApplied: (() => void) | undefined) {
  const { datasource, search, setDraft, run } = useLogsWorkspace()
  const { q } = search
  const filter: Filter = (field, value, mode) =>
    q === undefined
      ? null
      : filterQuery(
          datasource.type,
          editableQuery(q, defaultLanguage(datasource)),
          field,
          value,
          mode
        )

  function apply(query: string) {
    setDraft(query)
    run(query)
    onApplied?.()
  }

  return { filter, apply }
}

function pendingText(slow: boolean): string {
  return slow ? "Not loaded" : "Reading the fields"
}

function FacetsProblem({
  problem,
  onRetry,
}: {
  problem: ReturnType<typeof facetsErrorText>
  onRetry: () => void
}) {
  return (
    <Alert variant="destructive" className="mx-1.5 w-auto">
      <AlertDescription className="flex flex-col items-start gap-1 text-xs">
        {problem.text}
        {problem.retry ? (
          <Button type="button" size="xs" variant="outline" onClick={onRetry}>
            Retry
          </Button>
        ) : null}
      </AlertDescription>
    </Alert>
  )
}

function FieldsPanel({
  onHide,
  onApplied,
}: {
  onHide?: () => void
  onApplied?: () => void
}) {
  const { datasource, search } = useLogsWorkspace()
  const [filterText, setFilterText] = useState("")
  const [openField, setOpenField] = useState<string | null>(null)
  const { rows, base, slow, problem, loading, retry } = useFieldRows()
  const selected = useMemo(
    () => (search.cols === undefined ? [] : search.cols.split(",")),
    [search.cols]
  )
  const groups = splitFields(rows, selected, filterText)

  const { filter, apply } = useFieldFilter(onApplied)
  return (
    <>
      <div className="flex items-start justify-between gap-1 px-4 pt-3 pb-2">
        <div className="flex min-w-0 flex-col">
          <h2 className="m-0 text-13 font-medium">Fields</h2>
          <p className="m-0 text-xs text-muted-foreground">
            {slow || loading
              ? pendingText(slow)
              : fieldsNote(
                  datasource.type,
                  datasource.index,
                  rows.length === 0 && problem !== null ? null : rows.length
                )}
          </p>
        </div>
        {onHide === undefined ? null : (
          <Button
            type="button"
            size="icon-xs"
            aria-label="Hide fields"
            aria-expanded
            onClick={onHide}
          >
            <PanelLeftCloseIcon aria-hidden="true" />
          </Button>
        )}
      </div>
      <div className="px-4 pb-2">
        <Input
          aria-label="Search field names"
          placeholder="Search field names"
          value={filterText}
          className="h-7 text-xs"
          onChange={(event) => setFilterText(event.target.value)}
        />
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto px-2.5 pb-3">
        {problem === null ? null : (
          <FacetsProblem problem={problem} onRetry={retry} />
        )}
        {slow ? null : loading ? (
          <div aria-busy="true" className="mx-1.5 flex flex-col gap-1">
            {[0, 1, 2, 3, 4].map((item) => (
              <Skeleton key={item} className="h-6" />
            ))}
          </div>
        ) : (
          <>
            <FieldGroup
              title="Selected"
              rows={groups.selected}
              openField={openField}
              setOpenField={setOpenField}
              base={base}
              filter={filter}
              apply={apply}
            />
            <FieldGroup
              title="Available"
              rows={groups.available}
              openField={openField}
              setOpenField={setOpenField}
              base={base}
              filter={filter}
              apply={apply}
            />
            {rows.length === 0 && problem === null ? (
              <p className="m-0 px-1.5 text-xs text-muted-foreground">
                No fields in this range.
              </p>
            ) : null}
          </>
        )}
      </div>
    </>
  )
}

const fieldsWidthKey = "observebase-logs-fields-width"

export function FieldsAside() {
  const { detail } = useLogsWorkspace()
  const noRoom = useNoRoomForAside()
  const [width, setWidth] = useState(() =>
    storedWidth(fieldsWidthKey, fieldsWidth)
  )
  const [shown, setShown] = useState(storedFacetsOpen)
  const lineOpen = detail.selection !== null
  const [lineWasOpen, setLineWasOpen] = useState(lineOpen)
  const [foldedByLine, setFoldedByLine] = useState(lineOpen)
  if (lineOpen !== lineWasOpen) {
    setLineWasOpen(lineOpen)
    setFoldedByLine(lineOpen)
  }
  const open = shown && !foldedByLine

  function toggle(next: boolean) {
    setShown(next)
    setFoldedByLine(false)
    storeFacetsOpen(next)
  }

  if (noRoom) return null
  if (!open) {
    return (
      <aside
        aria-label="Fields, hidden"
        className="w-9 shrink-0 border-r border-border"
      >
        <Button
          type="button"
          variant="ghost"
          aria-label="Show fields"
          aria-expanded={false}
          className="h-24 w-full rounded-none text-xs"
          onClick={() => toggle(true)}
        >
          <span className="rotate-180 [writing-mode:vertical-rl]">Fields</span>
        </Button>
      </aside>
    )
  }
  return (
    <aside
      aria-label="Fields"
      className="relative flex min-h-0 shrink-0 flex-col border-r border-border text-13"
      style={{ width }}
    >
      <FieldsPanel onHide={() => toggle(false)} />
      <ResizeHandle
        width={width}
        bounds={fieldsWidth}
        onChange={setWidth}
        side="right"
        label="Resize fields"
        fitViewport={false}
        storageKey={fieldsWidthKey}
      />
    </aside>
  )
}

export function FieldsDrawer() {
  const noRoom = useNoRoomForAside()
  const [open, setOpen] = useState(false)
  if (!noRoom) return null
  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="narrow:h-11"
          />
        }
      >
        <ListTreeIcon aria-hidden="true" />
        Fields
      </SheetTrigger>
      <SheetContent side="left" aria-label="Fields" className="gap-0 text-13">
        <FieldsPanel onApplied={() => setOpen(false)} />
      </SheetContent>
    </Sheet>
  )
}
