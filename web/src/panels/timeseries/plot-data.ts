import type uPlot from "uplot"

import type { Cell } from "./stack"

function xData(data: uPlot.AlignedData): uPlot.AlignedData[0] | undefined {
  return data[0]
}

export function plotXs(u: uPlot): readonly number[] {
  const xs = xData(u.data)
  if (xs === undefined) return []
  return Array.isArray(xs) ? xs : Array.from(xs)
}

export function plotColumn(u: uPlot, index: number): readonly Cell[] {
  const values = u.data[index]
  if (values === undefined) return []
  return Array.isArray(values) ? values : Array.from(values)
}
