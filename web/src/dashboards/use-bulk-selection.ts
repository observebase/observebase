import { useMemo, useState } from "react"

import type { DashboardSummary } from "./dashboard-columns"
import type { ListSelection } from "./list-selection"

export function useBulkSelection(
  scope: string,
  dashboards: readonly DashboardSummary[],
  canMove: boolean
) {
  const [chosen, setChosen] = useState<{
    scope: string
    ids: ReadonlySet<string>
  }>({ scope, ids: new Set() })
  const selectable = useMemo(
    () =>
      canMove
        ? dashboards
            .filter((dashboard) => dashboard.permissions.edit)
            .map((dashboard) => dashboard.id)
        : [],
    [canMove, dashboards]
  )
  const selected = useMemo(
    () =>
      chosen.scope === scope
        ? new Set(selectable.filter((id) => chosen.ids.has(id)))
        : new Set<string>(),
    [chosen, scope, selectable]
  )
  const choose = (ids: ReadonlySet<string>) => setChosen({ scope, ids })
  const selection: ListSelection | null =
    selectable.length === 0
      ? null
      : {
          selectable,
          selected,
          toggle: (id) => {
            const ids = new Set(selected)
            if (!ids.delete(id)) ids.add(id)
            choose(ids)
          },
          togglePage: () =>
            choose(
              selected.size === selectable.length
                ? new Set()
                : new Set(selectable)
            ),
        }
  return {
    selection,
    selectedDashboards: dashboards.filter((dashboard) =>
      selected.has(dashboard.id)
    ),
    clear: () => choose(new Set()),
    unselect: (ids: readonly string[]) => {
      const left = new Set(selected)
      for (const id of ids) left.delete(id)
      choose(left)
    },
  }
}
