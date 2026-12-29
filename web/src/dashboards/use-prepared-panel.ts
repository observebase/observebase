import { useMemo } from "react"

import type { Selections } from "@/api/keys"
import { createFieldResolver } from "@/panels/field-config"
import { panelHasData } from "@/panels/panel-has-data"
import { reusedFilterOf, reusePanel } from "@/panels/transforms/reuse-panel"
import {
  isDataPanel,
  panelTitle,
  type DataPanel,
  type LayoutPanel,
  type Variable,
} from "@/spec"

import type { PanelState } from "./panel-chrome"
import { failedWithoutData, failureOf } from "./panel-stale"
import type { usePanelData } from "./use-panel-data"
import { VariableLoadError } from "./variables"

export function usePreparedPanel({
  panel: sourcePanel,
  title,
  reused,
  variables,
  selections,
}: {
  panel: LayoutPanel
  title: string
  reused: DataPanel | undefined
  variables: readonly Variable[]
  selections: Selections
}) {
  const panel = useMemo(
    () =>
      title === panelTitle(sourcePanel)
        ? sourcePanel
        : { ...sourcePanel, title },
    [sourcePanel, title]
  )
  const dataPanel = useMemo(
    () => (isDataPanel(panel) ? reusePanel(panel, reused) : undefined),
    [panel, reused]
  )
  const reusedFilter = useMemo(
    () =>
      isDataPanel(panel)
        ? reusedFilterOf(panel, reused, variables, selections)
        : undefined,
    [panel, reused, variables, selections]
  )
  const fields = useMemo(
    () => (dataPanel ? createFieldResolver(dataPanel, selections) : undefined),
    [dataPanel, selections]
  )
  return { panel, dataPanel, reusedFilter, fields }
}

type PreparedPanel = ReturnType<typeof usePreparedPanel>
type PanelQueryResult = ReturnType<typeof usePanelData>

export function usePanelState(
  { dataPanel, reusedFilter, fields }: PreparedPanel,
  query: PanelQueryResult,
  {
    supported,
    blockedBy,
    selections,
  }: {
    supported: boolean
    blockedBy: string | undefined
    selections: Selections
  }
): PanelState {
  const populated = useMemo(
    () =>
      dataPanel !== undefined &&
      fields !== undefined &&
      query.data !== undefined &&
      panelHasData(
        dataPanel,
        query.data.frames,
        fields,
        reusedFilter,
        selections
      ),
    [dataPanel, fields, query.data, reusedFilter, selections]
  )
  if (!supported) return "unsupported"
  if (!dataPanel) return "ready"
  if (query.data) return populated ? "ready" : "empty"
  return blockedBy !== undefined || failedWithoutData(query)
    ? "error"
    : "loading"
}

export function useBlockedError(
  blockedBy: string | undefined
): VariableLoadError | undefined {
  return useMemo(
    () =>
      blockedBy === undefined ? undefined : new VariableLoadError(blockedBy),
    [blockedBy]
  )
}

export function panelErrorOf(
  query: PanelQueryResult,
  blockedError: VariableLoadError | undefined
): unknown {
  return query.data ? query.error : (blockedError ?? failureOf(query))
}
