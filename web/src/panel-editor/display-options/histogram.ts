import type { DisplayOption } from "./types"
import {
  legend,
  legendMode,
  legendSortBy,
  legendSortDesc,
  legendValues,
  legendWidth,
  tooltip,
  tooltipHideZeros,
  tooltipMaxHeight,
  tooltipMaxWidth,
  tooltipSort,
} from "./shared"

export const histogram: readonly DisplayOption[] = [
  {
    kind: "number",
    key: "bucketSize",
    label: "Bucket size",
    rule: { min: 0, minExclusive: true, max: Infinity },
  },
  {
    kind: "number",
    key: "bucketCount",
    label: "Bucket count",
    rule: { min: 1, max: 1000, integer: true },
  },
  {
    kind: "number",
    key: "bucketOffset",
    label: "Bucket offset",
    rule: { min: -Infinity, max: Infinity },
  },
  {
    kind: "choice",
    key: "stack",
    label: "Stacking",
    options: [
      { value: "normal", label: "Stacked" },
      { value: "percent", label: "Percent" },
      { value: "none", label: "Overlaid" },
    ],
  },
  { kind: "toggle", key: "combine", label: "Combine all series" },
  legend,
  legendMode,
  legendValues,
  legendSortBy,
  legendSortDesc,
  legendWidth,
  tooltip,
  tooltipSort,
  tooltipHideZeros,
  tooltipMaxWidth,
  tooltipMaxHeight,
]
