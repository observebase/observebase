import type { DisplayOption, NumberRule } from "./types"
import {
  fieldOption,
  legend,
  legendMode,
  legendSortBy,
  legendSortDesc,
  legendValues,
  legendWidth,
  orientation,
  showValues,
  tooltip,
  tooltipHideZeros,
  tooltipMaxHeight,
  tooltipMaxWidth,
  tooltipSort,
} from "./shared"

const share: NumberRule = { min: 0, minExclusive: true, max: 1 }

export const barchart: readonly DisplayOption[] = [
  orientation,
  fieldOption("xField", "X field", "First text or time field"),
  fieldOption("colorByField", "Color by field", "Color by each series"),
  showValues,
  {
    kind: "number",
    key: "valueSize",
    label: "Value text size",
    rule: { min: 6, max: 100, integer: true },
  },
  {
    kind: "number",
    key: "barWidth",
    label: "Bar width",
    rule: share,
  },
  {
    kind: "number",
    key: "groupWidth",
    label: "Group width",
    rule: share,
  },
  {
    kind: "number",
    key: "barRadius",
    label: "Bar radius",
    rule: { min: 0, max: 0.5 },
  },
  {
    kind: "toggle",
    key: "fullHighlight",
    label: "Highlight the whole category",
  },
  {
    kind: "number",
    key: "xTickRotation",
    label: "X label rotation",
    rule: { min: -90, max: 90, integer: true },
  },
  {
    kind: "number",
    key: "xTickSpacing",
    label: "X label spacing",
    rule: { min: 0, max: 500, integer: true },
  },
  {
    kind: "number",
    key: "xTickMaxLength",
    label: "X label max length",
    rule: { min: 1, max: 200, integer: true },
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
