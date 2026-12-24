import type { PanelDataMeta } from "@/dashboards/queries"

import type { FieldConfig } from "../field-config"
import type { AlignedFrames } from "./align"
import { pairedAt } from "./paired"
import type { Cell } from "./stack"

export function spanShortGaps(
  times: readonly number[],
  values: readonly Cell[],
  maxGapMs: number
): readonly Cell[] {
  let out: Cell[] | null = null
  let before = -1
  let runStart = 0
  let sawNull = false
  for (let at = 0; at < values.length; at++) {
    const value = values[at]
    if (value === null) {
      sawNull = true
    } else if (typeof value === "number") {
      const joinable =
        before >= 0 &&
        sawNull &&
        (pairedAt(times, at) - pairedAt(times, before)) * 1000 <= maxGapMs
      if (joinable) {
        out ??= [...values]
        for (let fill = runStart; fill < at; fill++) out[fill] = undefined
      }
      before = at
      runStart = at + 1
      sawNull = false
    }
  }
  return out ?? values
}

export type QueryIntervals = Pick<PanelDataMeta, "step_ms" | "queries">

export function queryIntervalMs(meta: QueryIntervals, ref: string): number {
  return (
    meta.queries.find((query) => query.ref === ref)?.step_ms || meta.step_ms
  )
}

export function insertNullsThresholdMs(
  insertNulls: FieldConfig["insertNulls"],
  intervalMs: number
): number | undefined {
  if (insertNulls !== true) return insertNulls
  return intervalMs > 0 ? intervalMs : undefined
}

export function breakingGaps<
  T extends Pick<FieldConfig, "insertNulls" | "spanNulls">,
>(config: T): T {
  if (config.insertNulls !== undefined || config.spanNulls === true) {
    return config
  }
  return { ...config, insertNulls: true }
}

type Grid = { xs: number[]; columns: Cell[][] }

function insertGaps(grid: Grid, target: number, thresholdMs: number): Grid {
  const { xs, columns } = grid
  const values = pairedAt(columns, target)
  const nulled = new Set<number>()
  const midpoints = new Map<number, number>()
  let before = -1
  values.forEach((value, at) => {
    if (typeof value !== "number") return
    if (before < 0) {
      before = at
      return
    }
    const from = pairedAt(xs, before)
    const to = pairedAt(xs, at)
    if ((to - from) * 1000 > thresholdMs) {
      if (at - before > 1) nulled.add(before + 1)
      else midpoints.set(at, (from + to) / 2)
    }
    before = at
  })
  if (nulled.size === 0 && midpoints.size === 0) return grid

  const outXs: number[] = []
  xs.forEach((x, at) => {
    const midpoint = midpoints.get(at)
    if (midpoint !== undefined) outXs.push(midpoint)
    outXs.push(x)
  })
  const out = columns.map((column, index) => {
    const cells: Cell[] = []
    xs.forEach((_x, at) => {
      if (midpoints.has(at)) cells.push(index === target ? null : undefined)
      cells.push(index === target && nulled.has(at) ? null : column[at])
    })
    return cells
  })
  return { xs: outXs, columns: out }
}

function nullsAsZero(
  values: readonly Cell[],
  nonFinite: readonly Cell[] = []
): Cell[] {
  return values.map((value, at) =>
    value === null && typeof nonFinite[at] !== "number" ? 0 : value
  )
}

export function shapeNulls(
  aligned: AlignedFrames,
  configs: readonly Pick<FieldConfig, "insertNulls" | "nullAsZero">[],
  meta: QueryIntervals
): AlignedFrames {
  const shaped = configs.some(
    ({ insertNulls, nullAsZero }) => insertNulls !== undefined || nullAsZero
  )
  if (!shaped) return aligned
  const nonFinite = aligned.series.flatMap((entry, index) =>
    entry.nonFinite === undefined ? [] : [{ index, column: entry.nonFinite }]
  )
  let grid: Grid = {
    xs: aligned.xs,
    columns: [
      ...aligned.series.map(({ values }) => values),
      ...aligned.ghosts,
      ...nonFinite.map(({ column }) => column),
    ],
  }
  configs.forEach(({ insertNulls }, index) => {
    const threshold = insertNullsThresholdMs(
      insertNulls,
      queryIntervalMs(meta, pairedAt(aligned.series, index).frame.ref)
    )
    if (threshold !== undefined) grid = insertGaps(grid, index, threshold)
  })
  const ghostsEnd = aligned.series.length + aligned.ghosts.length
  const shapedNonFinite = new Map(
    nonFinite.map(({ index }, at) => [
      index,
      pairedAt(grid.columns, ghostsEnd + at),
    ])
  )
  const columns = grid.columns.map((column, index) =>
    configs[index]?.nullAsZero
      ? nullsAsZero(column, shapedNonFinite.get(index))
      : column
  )
  return {
    xs: grid.xs,
    series: aligned.series.map((entry, index) => {
      const kept = shapedNonFinite.get(index)
      return {
        ...entry,
        values: pairedAt(columns, index),
        ...(kept === undefined ? {} : { nonFinite: kept }),
      }
    }),
    ghosts: columns.slice(aligned.series.length, ghostsEnd),
  }
}
