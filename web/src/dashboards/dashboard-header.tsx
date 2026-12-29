import { useMemo, type ReactNode } from "react"

import { panelTitles } from "@/history/diff-groups"
import { maxRangeDays } from "@/lib/time"
import type { DashboardDraft } from "@/observebase/draft"

import { DashboardLinks } from "./dashboard-links"
import { DraftBar } from "./draft-bar"
import type { usePanelInputs } from "./use-panel-inputs"
import type { ShownSpec } from "./use-shown-spec"
import type { ViewMode } from "./use-view-mode"
import { VariablesBar } from "./variables-bar"

type Props = {
  dashboardId: string
  shown: ShownSpec
  inputs: ReturnType<typeof usePanelInputs>
  mode: ViewMode
  draft: DashboardDraft | null
  latestVersion: number
  topRow: ReactNode
}

export function DashboardHeader({
  dashboardId,
  shown: { latest, spec, unverified },
  inputs: { range, states, selections, select },
  mode: { kiosk, draftView, setDraftView, shownDraft },
  draft,
  latestVersion,
  topRow,
}: Props) {
  const draftTitles = useMemo(() => panelTitles(latest.spec), [latest.spec])
  if (kiosk) return null
  return (
    <>
      {topRow}
      {draft === null ? null : (
        <DraftBar
          draft={draft}
          latestVersion={latestVersion}
          titles={draftTitles}
          view={draftView}
          onView={setDraftView}
        />
      )}
      {shownDraft !== null ? null : (
        <>
          <VariablesBar
            states={states}
            unverified={unverified.variables}
            onSelect={select}
          />
          <DashboardLinks
            links={spec.links}
            dashboardId={dashboardId}
            timeOptions={range.timeOptions}
            scope={{ vars: selections, from: range.from, to: range.to }}
          />
        </>
      )}
      {range.tooLong ? (
        <p role="alert" className="pr-2.5 pb-2.5 pl-4 text-13 text-destructive">
          The time range is longer than {maxRangeDays} days, so panels cannot
          load. Choose a shorter range.
        </p>
      ) : null}
    </>
  )
}
