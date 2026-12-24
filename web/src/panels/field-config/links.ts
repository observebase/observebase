import type { Selections } from "@/api/keys"
import { resolveTime, type TimeOptions } from "@/lib/time"
import { traceIdToken, validTraceId } from "@/lib/trace-id"
import type { WireFrame } from "@/dashboards/queries"
import { matchesName } from "@/panels/transforms"
import {
  linkDefaults,
  type DashboardLink,
  type DataPanel,
  type Link,
} from "@/spec"

import type { FieldResolver } from "./resolve"
import {
  formatValues,
  identity,
  selectedValues,
  variableFormats,
  type Encode,
} from "./variable-format"
import { optionalOneOf, wireText } from "../display-read"

export type LinkScope = {
  vars: Selections
  from?: string
  to?: string
  row?: { frame: WireFrame; index: number }
  fields?: FieldResolver
  fromMs?: number
  toMs?: number
  labels?: Record<string, string>
  seriesName?: string
  fieldName?: string
  value?: unknown
  valueText?: string
}

export type ResolvedLink = {
  title: string
  href: string
  newTab: boolean
  oneClick?: true
  tooltip?: string
}

const dataTokens = ["${__data.", "${__value", "${__series", "${__field"]
const allowedProtocols = new Set(["http:", "https:", "mailto:"])
const token = /\$\{([^}]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)/g
const wholeToken = new RegExp(`^(?:${token.source})$`)
const dataField = /^__data\.fields(?:\.(.+)|\[\s*(?:"([^"]*)"|'([^']*)')\s*\])$/
const formatSuffix = new RegExp(`^(.+):(${variableFormats.join("|")})$`)
const labelPrefix = "__field.labels."
const plainVar = /^[A-Za-z_][A-Za-z0-9_]*$/

const traceIdName = traceIdToken.slice(2, -1)

const unresolvedRange = /\$\{?__(?:from|to)\b/

export function oneClickLink(links: ResolvedLink[]): ResolvedLink | undefined {
  const [only] = links
  return links.length === 1 && only?.oneClick ? only : undefined
}

export function isDataLink(link: Link): boolean {
  return (
    link.oneClick === true ||
    dataTokens.some(
      (marker) => link.url.includes(marker) || link.title.includes(marker)
    )
  )
}

export function rowValue(scope: LinkScope, name: string): string | null {
  const { row } = scope
  if (!row) return null
  const { fields } = row.frame
  const field =
    fields.find((candidate) => candidate.name === name) ??
    fields.find(
      (candidate) =>
        matchesName(row.frame, candidate, name) ||
        scope.fields?.displayName(row.frame, candidate) === name
    )
  if (!field || row.index < 0 || row.index >= field.values.length) return null
  const value = field.values[row.index]
  return value === null || value === undefined ? "" : wireText(value)
}

function selectionOf(scope: LinkScope, name: string): string[] | null {
  return Object.hasOwn(scope.vars, name) ? (scope.vars[name] ?? null) : null
}

function valuesOf(name: string, scope: LinkScope): string[] | null {
  const field = dataField.exec(name)
  if (field) {
    const fieldName = field[1] ?? field[2] ?? field[3]
    if (fieldName === undefined) return null
    const value = rowValue(scope, fieldName)
    return value === null ? null : [value]
  }
  if (name === "__value.raw") {
    if (scope.value === undefined) return null
    return [scope.value === null ? "" : wireText(scope.value)]
  }
  if (name === traceIdName) {
    const id = validTraceId(scope.value)
    return id === null ? null : [id]
  }
  if (name === "__value.text") {
    return scope.valueText === undefined ? null : [scope.valueText]
  }
  if (name === "__series.name") {
    return scope.seriesName === undefined ? null : [scope.seriesName]
  }
  if (name === "__field.name") {
    return scope.fieldName === undefined ? null : [scope.fieldName]
  }
  if (name.startsWith(labelPrefix)) {
    const key = name.slice(labelPrefix.length)
    const { labels } = scope
    const value = labels && Object.hasOwn(labels, key) ? labels[key] : undefined
    return value === undefined ? null : [value]
  }
  if (name === "__from") {
    return scope.fromMs === undefined ? null : [String(scope.fromMs)]
  }
  if (name === "__to") {
    return scope.toMs === undefined ? null : [String(scope.toMs)]
  }
  if (plainVar.test(name)) {
    return selectedValues(scope.vars, name)
  }
  return null
}

function queryParams(name: string, values: string[], encode: Encode): string[] {
  return values.map((value) => `var-${name}=${encode(value)}`)
}

function tokenValue(
  inner: string,
  scope: LinkScope,
  encode: Encode
): string | null {
  const written = inner.trim()
  if (written === "__url_time_range") {
    if (scope.from === undefined || scope.to === undefined) return null
    return `from=${encode(scope.from)}&to=${encode(scope.to)}`
  }
  if (written === "__all_variables") {
    return Object.entries(scope.vars)
      .flatMap(([name, values]) => queryParams(name, values, encode))
      .join("&")
  }
  const suffix = formatSuffix.exec(written)
  const name = suffix?.[1] ?? written
  const format = optionalOneOf(suffix?.[2], variableFormats)
  if (format === "queryparam") {
    const selected = plainVar.test(name) ? selectionOf(scope, name) : null
    if (!selected) return null
    return queryParams(name, selected, encode).join("&")
  }
  const values = valuesOf(name, scope)
  return values && formatValues(values, format, encode)
}

type Unresolved = (written: string, inner: string) => string

const keepWritten: Unresolved = (written) => written

const blankReferences: Unresolved = (written, inner) =>
  inner.trim().startsWith("__") ? "" : written

function interpolate(
  text: string,
  scope: LinkScope,
  encode: Encode,
  unresolved: Unresolved = keepWritten
): string {
  return text.replace(
    token,
    (written, braced: string | undefined, bare: string | undefined) => {
      const inner = braced ?? bare ?? ""
      return tokenValue(inner, scope, encode) ?? unresolved(written, inner)
    }
  )
}

export function interpolateText(text: string, scope: LinkScope): string {
  return interpolate(text, scope, identity, blankReferences)
}

function isSafeUrl(url: string): boolean {
  try {
    return allowedProtocols.has(new URL(url, location.origin).protocol)
  } catch {
    return false
  }
}

export function resolveLink(link: Link, scope: LinkScope): ResolvedLink | null {
  const encode = wholeToken.test(link.url.trim())
    ? identity
    : encodeURIComponent
  if (link.url.includes(traceIdToken) && valuesOf(traceIdName, scope) === null)
    return null
  const href = interpolate(link.url, scope, encode).trim()
  if (!isSafeUrl(href)) return null
  return {
    title: interpolate(link.title, scope, identity),
    href,
    newTab: link.newTab ?? linkDefaults.newTab,
    ...(link.oneClick ? { oneClick: true as const } : {}),
  }
}

function resolvedLinks(links: Link[], scope: LinkScope): ResolvedLink[] {
  return links
    .flatMap((link) => resolveLink(link, scope) ?? [])
    .filter((link) => !unresolvedRange.test(link.href))
}

export function panelLinks(panel: DataPanel, scope: LinkScope): ResolvedLink[] {
  return resolvedLinks(
    (panel.links ?? []).filter((link) => !isDataLink(link)),
    scope
  )
}

export function appendLinkParams(
  href: string,
  options: Pick<DashboardLink, "keepTime" | "includeVars">,
  scope: Pick<LinkScope, "vars" | "from" | "to">
): string {
  if (/^mailto:/i.test(href)) return href
  const params: [string, string][] = []
  if (options.keepTime && scope.from !== undefined && scope.to !== undefined) {
    params.push(["from", scope.from], ["to", scope.to])
  }
  if (options.includeVars) {
    for (const [name, values] of Object.entries(scope.vars)) {
      for (const value of values) params.push([`var-${name}`, value])
    }
  }
  if (params.length === 0) return href
  const hashAt = href.indexOf("#")
  const path = hashAt < 0 ? href : href.slice(0, hashAt)
  const hash = hashAt < 0 ? "" : href.slice(hashAt)
  const query = params
    .map(([key, value]) => `${key}=${encodeURIComponent(value)}`)
    .join("&")
  const joiner = !path.includes("?") ? "?" : /[?&]$/.test(path) ? "" : "&"
  return `${path}${joiner}${query}${hash}`
}

export function dashboardLinks(
  links: DashboardLink[] | undefined,
  scope: LinkScope,
  now: number,
  timeOptions: TimeOptions
): ResolvedLink[] {
  const fromMs =
    scope.from === undefined
      ? NaN
      : resolveTime(scope.from, now, false, timeOptions)
  const toMs =
    scope.to === undefined ? NaN : resolveTime(scope.to, now, true, timeOptions)
  const full: LinkScope = { ...scope }
  delete full.fromMs
  delete full.toMs
  if (!Number.isNaN(fromMs)) full.fromMs = fromMs
  if (!Number.isNaN(toMs)) full.toMs = toMs
  return (links ?? []).flatMap((link) => {
    if (link.url === undefined) return []
    const resolved = resolveLink(
      {
        title: link.title,
        url: link.url,
        ...(link.newTab === undefined ? {} : { newTab: link.newTab }),
      },
      full
    )
    if (!resolved || unresolvedRange.test(resolved.href)) return []
    return [
      {
        ...resolved,
        href: appendLinkParams(resolved.href, link, scope),
        ...(link.tooltip ? { tooltip: link.tooltip } : {}),
      },
    ]
  })
}
