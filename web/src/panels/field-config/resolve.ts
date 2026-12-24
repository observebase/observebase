import type { Selections } from "@/api/keys"
import {
  seriesName as preparedSeriesName,
  type PreparedField,
  type PreparedFrame,
} from "@/panels/transforms"
import {
  fieldPropDefaults,
  type Action,
  type DataPanel,
  type FieldProps,
  type Link,
  type Mapping,
  type Threshold,
} from "@/spec"

import type { ColorScheme } from "../color-scheme"
import { interpolateDisplayName } from "./display-name"
import { compileMatch } from "./match"

type ColorMode = NonNullable<FieldProps["colorMode"]>

export type FieldConfig = {
  unit?: string
  decimals?: number
  min?: number
  max?: number
  fieldMinMax: boolean
  thresholds?: Threshold[]
  thresholdMode: "absolute" | "percentage"
  color?: string
  colorMode?: ColorMode
  colorScheme?: ColorScheme
  colorBy: "last" | "min" | "max"
  displayName?: string
  noValue?: string
  mappings: Mapping[]
  links: Link[]
  actions: Action[]
  actionsOverride: number | null
  style: "line" | "bars" | "points"
  fill: number
  lineStyle: "solid" | "dashed" | "dotted" | "square"
  lineDash?: [number, number]
  lineColor?: string
  fillColor?: string
  pointColor?: string
  showValues?: boolean
  lineInterpolation: "linear" | "smooth" | "stepBefore" | "stepAfter"
  lineWidth: number
  points: "auto" | "always" | "never"
  pointSize: number
  pointShape?: "circle" | "square"
  pointStrokeWidth?: number
  spanNulls: boolean | number
  stack: "none" | "normal" | "percent"
  axis: "left" | "right" | "hidden"
  hidden: boolean
  axisLabel?: string
  axisSoftMin?: number
  axisSoftMax?: number
  scale: "linear" | "log" | "symlog"
  logBase: 2 | 10
  linearThreshold?: number
  axisCenteredZero: boolean
  axisWidth?: number
  axisGrid?: boolean
  axisBorder: boolean
  axisColor: "text" | "series"
  cell?: FieldProps["cell"]
  width?: number
  minWidth?: number
  align: "auto" | "left" | "center" | "right"
  filterable: boolean
  inspect: boolean
  hideHeader: boolean
  wrapHeader: boolean
  fieldDescription?: string
  tooltipField?: string
  tooltipPlacement: NonNullable<FieldProps["tooltipPlacement"]>
  valueTransform?: "negativeY" | "constant"
  hideInLegend: boolean
  hideInTooltip: boolean
  stackGroup: string
  fillBelowTo?: string
  insertNulls?: number | true
  neutral?: number
  nullAsZero: boolean
  barAlignment: "before" | "center" | "after"
  barWidthFactor: number
  barMaxWidth: number
  thresholdsStyle: NonNullable<FieldProps["thresholdsStyle"]>
}

export type FieldResolver = {
  configFor: (frame: PreparedFrame, field: PreparedField) => FieldConfig
  isSet: (
    frame: PreparedFrame,
    field: PreparedField,
    key: keyof FieldConfig
  ) => boolean
  seriesName: (frame: PreparedFrame, field: PreparedField) => string
  displayName: (frame: PreparedFrame, field: PreparedField) => string
  panel: DataPanel
}

const fieldPropKeyFlags: Record<keyof FieldProps, true> = {
  unit: true,
  decimals: true,
  min: true,
  max: true,
  fieldMinMax: true,
  thresholds: true,
  thresholdMode: true,
  color: true,
  colorMode: true,
  colorScheme: true,
  colorBy: true,
  displayName: true,
  noValue: true,
  mappings: true,
  links: true,
  actions: true,
  style: true,
  fill: true,
  lineStyle: true,
  lineDash: true,
  lineColor: true,
  fillColor: true,
  pointColor: true,
  showValues: true,
  lineInterpolation: true,
  lineWidth: true,
  points: true,
  pointSize: true,
  pointShape: true,
  pointStrokeWidth: true,
  spanNulls: true,
  stack: true,
  axis: true,
  hidden: true,
  axisLabel: true,
  axisSoftMin: true,
  axisSoftMax: true,
  scale: true,
  logBase: true,
  linearThreshold: true,
  axisCenteredZero: true,
  axisWidth: true,
  axisGrid: true,
  axisBorder: true,
  axisColor: true,
  cell: true,
  width: true,
  minWidth: true,
  align: true,
  filterable: true,
  inspect: true,
  hideHeader: true,
  wrapHeader: true,
  fieldDescription: true,
  tooltipField: true,
  tooltipPlacement: true,
  valueTransform: true,
  hideInLegend: true,
  hideInTooltip: true,
  stackGroup: true,
  fillBelowTo: true,
  insertNulls: true,
  neutral: true,
  nullAsZero: true,
  barAlignment: true,
  barWidthFactor: true,
  barMaxWidth: true,
  thresholdsStyle: true,
}

const fieldPropKeys = Object.keys(fieldPropKeyFlags).filter(
  (key): key is keyof FieldProps => Object.hasOwn(fieldPropKeyFlags, key)
)

export function effectiveColorMode(
  config: Pick<FieldConfig, "colorMode" | "color">
): ColorMode {
  return config.colorMode ?? (config.color ? "fixed" : "palette")
}

type Resolved = {
  seriesName: string
  displayName: string
  config: FieldConfig
  given: ReadonlySet<keyof FieldConfig>
}

function withProps(config: FieldConfig, props: FieldProps): FieldConfig {
  const given = fieldPropKeys.flatMap((key) =>
    props[key] === undefined ? [] : [[key, props[key]] as const]
  )
  return { ...config, ...Object.fromEntries(given) }
}

function givenKeys(props: FieldProps): (keyof FieldConfig)[] {
  return fieldPropKeys.filter((key) => props[key] !== undefined)
}

function displayNameOf(
  template: string | undefined,
  frame: PreparedFrame,
  field: PreparedField,
  seriesName: string,
  vars: Selections
): string {
  return template === undefined
    ? seriesName
    : interpolateDisplayName(template, {
        frame,
        fieldName: field.name,
        seriesName,
        vars,
      })
}

export function createFieldResolver(
  panel: DataPanel,
  vars: Selections = {}
): FieldResolver {
  const base = withProps(
    {
      ...fieldPropDefaults,
      mappings: [],
      links: [],
      actions: [],
      actionsOverride: null,
    },
    panel
  )
  const baseGiven = givenKeys(panel)
  const overrides = (panel.overrides ?? []).map((override, index) => ({
    matches: compileMatch(override.match),
    props: override,
    index,
  }))
  const cache = new WeakMap<PreparedFrame, WeakMap<PreparedField, Resolved>>()

  function resolve(frame: PreparedFrame, field: PreparedField): Resolved {
    const seriesName = preparedSeriesName(frame, field)
    let config = field.config ? withProps(base, field.config) : base
    const given = new Set(baseGiven)
    if (field.config) givenKeys(field.config).forEach((key) => given.add(key))
    for (const { matches, props, index } of overrides) {
      if (matches({ frame, field, seriesName })) {
        config = withProps(config, props)
        if (props.actions !== undefined) {
          config = { ...config, actionsOverride: index }
        }
        givenKeys(props).forEach((key) => given.add(key))
      }
    }
    return {
      seriesName,
      displayName: displayNameOf(
        config.displayName,
        frame,
        field,
        seriesName,
        vars
      ),
      config,
      given,
    }
  }

  function resolved(frame: PreparedFrame, field: PreparedField): Resolved {
    let byField = cache.get(frame)
    if (!byField) {
      byField = new WeakMap()
      cache.set(frame, byField)
    }
    let entry = byField.get(field)
    if (!entry) {
      entry = resolve(frame, field)
      byField.set(field, entry)
    }
    return entry
  }

  return {
    configFor: (frame, field) => resolved(frame, field).config,
    isSet: (frame, field, key) => resolved(frame, field).given.has(key),
    seriesName: (frame, field) => resolved(frame, field).seriesName,
    displayName: (frame, field) => resolved(frame, field).displayName,
    panel,
  }
}
