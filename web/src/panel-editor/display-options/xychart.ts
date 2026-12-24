import type { DisplayOption } from "./types"
import {
  fieldOption,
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

export const xychart: readonly DisplayOption[] = [
  fieldOption("xField", "X field", "First number field"),
  {
    kind: "choice",
    key: "show",
    label: "Show",
    options: [
      { value: "points", label: "Points" },
      { value: "lines", label: "Lines" },
      { value: "points+lines", label: "Points and lines" },
    ],
  },
  {
    kind: "number",
    key: "pointSize",
    label: "Point size",
    rule: { min: 1, max: 40, integer: true },
  },
  {
    kind: "number",
    key: "pointSizeMin",
    label: "Smallest point size",
    rule: { min: 1, max: 100, integer: true },
  },
  {
    kind: "number",
    key: "pointSizeMax",
    label: "Largest point size",
    rule: { min: 1, max: 100, integer: true },
  },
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
