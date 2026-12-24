import type { DisplayOption } from "./types"
import { calculation, allValues, reduceFields, rowLimit } from "./shared"

export const gauge: readonly DisplayOption[] = [
  calculation,
  allValues,
  rowLimit,
  reduceFields,
  { kind: "toggle", key: "thresholdMarkers", label: "Show threshold markers" },
  { kind: "toggle", key: "thresholdLabels", label: "Show threshold labels" },
  {
    kind: "number",
    key: "minWidth",
    label: "Minimum gauge width",
    rule: { min: 1, max: 2000, integer: true },
  },
  {
    kind: "number",
    key: "minHeight",
    label: "Minimum gauge height",
    rule: { min: 1, max: 2000, integer: true },
  },
  {
    kind: "number",
    key: "titleSize",
    label: "Title size",
    rule: { min: 1, max: 200, integer: true },
  },
  {
    kind: "number",
    key: "valueSize",
    label: "Value size",
    rule: { min: 1, max: 200, integer: true },
  },
]
