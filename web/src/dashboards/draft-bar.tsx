import { useMemo, useRef, type KeyboardEvent } from "react"
import { keepPreviousData, useQuery } from "@tanstack/react-query"

import { LoadProblem } from "@/components/load-problem"
import { segmentedItem, segmentedTrack } from "@/components/ui/segmented"
import { loadProblemText } from "@/api/errors"
import { couldNotLoad } from "@/lib/copy"
import { buildQuery } from "@/observebase/build"
import {
  changedText,
  saveDraftLabel,
  type DashboardDraft,
} from "@/observebase/draft"
import { DraftActions } from "@/observebase/draft-actions"

import type { VariableSource } from "./panel-source"
import { asDashboardSpec } from "./queries"
import { ReadOnlyGrid } from "./read-only-grid"

export type DraftView = "unsaved" | "saved"

const views: { view: DraftView; label: string }[] = [
  { view: "saved", label: "Saved" },
  { view: "unsaved", label: "Unsaved" },
]

function DraftViewSwitch({
  view,
  onChange,
}: {
  view: DraftView
  onChange: (view: DraftView) => void
}) {
  const buttons = useRef(new Map<DraftView, HTMLButtonElement>())

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const step =
      event.key === "ArrowRight" || event.key === "ArrowDown"
        ? 1
        : event.key === "ArrowLeft" || event.key === "ArrowUp"
          ? -1
          : 0
    if (step === 0) return
    event.preventDefault()
    const at = views.findIndex((item) => item.view === view)
    const next = views[(at + step + views.length) % views.length]?.view
    if (next === undefined) return
    onChange(next)
    buttons.current.get(next)?.focus()
  }

  return (
    <div
      role="radiogroup"
      aria-label="Show"
      onKeyDown={onKeyDown}
      className={segmentedTrack}
    >
      {views.map((item) => {
        const checked = item.view === view
        return (
          <button
            key={item.view}
            ref={(node) => {
              if (node) buttons.current.set(item.view, node)
              else buttons.current.delete(item.view)
            }}
            type="button"
            role="radio"
            aria-checked={checked}
            tabIndex={checked ? 0 : -1}
            onClick={() => onChange(item.view)}
            data-active={checked ? "" : undefined}
            className={segmentedItem}
          >
            {item.label}
          </button>
        )
      })}
    </div>
  )
}

export function DraftBar({
  draft,
  latestVersion,
  titles,
  view,
  onView,
}: {
  draft: DashboardDraft
  latestVersion: number
  titles: ReadonlyMap<string, string>
  view: DraftView
  onView: (view: DraftView) => void
}) {
  return (
    <div
      role="region"
      aria-label="Unsaved changes"
      className="mx-4 mb-2 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-control border border-border px-3 py-2"
    >
      <p className="min-w-0 flex-1 text-13 wrap-anywhere">
        {changedText(draft.summary)}
      </p>
      <DraftViewSwitch view={view} onChange={onView} />
      <DraftActions
        runId={draft.run_id}
        saveLabel={saveDraftLabel(draft.can_save, latestVersion)}
        discards
        titles={titles}
        size="sm"
      />
    </div>
  )
}

export function DraftGrid({ draft }: { draft: DashboardDraft }) {
  const build = useQuery({
    ...buildQuery(draft.run_id, draft.saves),
    placeholderData: keepPreviousData,
  })
  const loaded = build.data
  const spec = useMemo(
    () => (loaded === undefined ? undefined : asDashboardSpec(loaded.spec)),
    [loaded]
  )
  const source = useMemo<VariableSource>(
    () => ({ kind: "build", requestId: draft.run_id, saves: draft.saves }),
    [draft.run_id, draft.saves]
  )
  const changed = useMemo(
    () => new Set(draft.panels_changed),
    [draft.panels_changed]
  )
  if (build.isError && loaded === undefined) {
    return (
      <LoadProblem
        title={couldNotLoad("the unsaved changes")}
        detail={loadProblemText(build.error)}
        retrying={build.isFetching}
        onRetry={() => void build.refetch()}
      />
    )
  }
  if (spec === undefined) return null
  return (
    <ReadOnlyGrid
      gridId={`draft:${draft.run_id}`}
      source={source}
      spec={spec}
      highlighted={changed}
    />
  )
}
