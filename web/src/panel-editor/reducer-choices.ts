import { anyReducerIds, reducerIds, reducerLabel } from "@/panels/reducers"
import type { AnyReducer } from "@/spec"

import type { ReducerPool } from "./display-options/types"
import type { Option } from "./field-controls"

export const reducerPools: Record<ReducerPool, readonly AnyReducer[]> = {
  reducer: reducerIds,
  anyReducer: anyReducerIds,
}

export function reducerChoices(
  curated: readonly Option[],
  selected: readonly string[],
  pool: readonly AnyReducer[]
): { shown: Option[]; offered: AnyReducer[] } {
  const known = new Map<string, AnyReducer>(pool.map((id) => [id, id]))
  const shown = [...curated]
  const shownValues = new Set(curated.map((option) => option.value))
  for (const value of selected) {
    if (value === "" || shownValues.has(value)) continue
    const reducer = known.get(value)
    shownValues.add(value)
    shown.push({
      value,
      label: reducer === undefined ? value : reducerLabel(reducer),
    })
  }
  return {
    shown,
    offered: pool.filter((id) => !shownValues.has(id)),
  }
}

export function reducerMatches(id: AnyReducer, query: string): boolean {
  const needle = query.trim().toLowerCase()
  return (
    id.toLowerCase().includes(needle) ||
    reducerLabel(id).toLowerCase().includes(needle)
  )
}
