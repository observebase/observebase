import {
  dashboardQuery,
  dashlistPanel,
  dataPanel,
  expressionQuery,
  newsPanel,
  panelQuery,
  placeholderPanel,
  rowPanel,
  textPanel,
  validate,
} from "./validate.gen"
import type { Dashboard } from "./observespec.gen"
import { isDataPanelType } from "./panels"

export type SpecIssue = { path: string; message: string }

export type SpecValidation =
  { valid: true; spec: Dashboard } | { valid: false; issues: SpecIssue[] }

type AjvError = {
  instancePath: string
  schemaPath: string
  keyword: string
  message?: string
  params: Record<string, unknown>
}

type AjvValidate = ((
  value: unknown,
  context?: { instancePath: string }
) => boolean) & {
  errors?: AjvError[] | null
}

type SpecValidate = ((value: unknown) => value is Dashboard) & {
  errors?: AjvError[] | null
}

function isValidator(fn: unknown): fn is AjvValidate {
  return typeof fn === "function"
}

function isSpecValidator(fn: unknown): fn is SpecValidate {
  return typeof fn === "function"
}

function validator(fn: unknown): AjvValidate {
  if (!isValidator(fn)) throw new Error("validate.gen.ts exports no validator")
  return fn
}

function specValidator(fn: unknown): SpecValidate {
  if (!isSpecValidator(fn)) {
    throw new Error("validate.gen.ts exports no validator")
  }
  return fn
}

const run = specValidator(validate)

const dataPanelBranch = validator(dataPanel)

const panelBranches: Record<string, AjvValidate> = {
  text: validator(textPanel),
  placeholder: validator(placeholderPanel),
  row: validator(rowPanel),
  dashlist: validator(dashlistPanel),
  news: validator(newsPanel),
}

const queryBranches = {
  query: validator(panelQuery),
  expression: validator(expressionQuery),
  source: validator(dashboardQuery),
}

function isDataPanelSite(panel: Record<string, unknown>): boolean {
  return typeof panel.type === "string" && isDataPanelType(panel.type)
}

function branchFor(panel: Record<string, unknown>): AjvValidate | undefined {
  const type = panel.type
  if (typeof type !== "string") return undefined
  if (isDataPanelType(type)) return dataPanelBranch
  return Object.hasOwn(panelBranches, type) ? panelBranches[type] : undefined
}

function toIssue(error: AjvError): SpecIssue {
  if (error.keyword === "required") {
    return {
      path: error.instancePath,
      message: `missing property "${error.params.missingProperty}"`,
    }
  }
  if (error.keyword === "additionalProperties") {
    return {
      path: error.instancePath,
      message: `unknown property "${error.params.additionalProperty}"`,
    }
  }
  return { path: error.instancePath, message: error.message ?? "invalid value" }
}

const aggregateKeywords = new Set(["oneOf", "anyOf", "if"])

function isNoise(error: AjvError): boolean {
  return (
    aggregateKeywords.has(error.keyword) ||
    (error.keyword === "const" && error.instancePath.endsWith("/type"))
  )
}

type PanelSite = { pointer: string; panel: Record<string, unknown> }

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}

function panelSites(value: unknown): PanelSite[] {
  if (!isRecord(value) || !Array.isArray(value.panels)) return []
  const sites: PanelSite[] = []
  value.panels.forEach((panel, i) => {
    if (!isRecord(panel)) return
    sites.push({ pointer: `/panels/${i}`, panel })
    if (panel.type !== "row" || !Array.isArray(panel.panels)) return
    panel.panels.forEach((child, j) => {
      if (isRecord(child)) {
        sites.push({ pointer: `/panels/${i}/panels/${j}`, panel: child })
      }
    })
  })
  return sites
}

function isWithin(path: string, pointer: string): boolean {
  return path === pointer || path.startsWith(pointer + "/")
}

function panelErrors(value: unknown, errors: AjvError[]): AjvError[] {
  const checked = panelSites(value).flatMap((site) => {
    const branch = branchFor(site.panel)
    return branch ? [{ site, branch }] : []
  })
  const sites = checked.map(({ site }) => site)
  const kept = errors.filter(
    (error) => !sites.some((site) => isWithin(error.instancePath, site.pointer))
  )
  for (const { site, branch } of checked) {
    branch(site.panel, { instancePath: site.pointer })
    const deeper = sites.filter(
      (other) => other !== site && other.pointer.startsWith(site.pointer + "/")
    )
    for (const error of branch.errors ?? []) {
      if (
        !deeper.some((other) => isWithin(error.instancePath, other.pointer))
      ) {
        kept.push(error)
      }
    }
  }
  return sites
    .filter((site) => isDataPanelSite(site.panel))
    .reduce(queryErrors, kept)
}

function queryErrors(errors: AjvError[], site: PanelSite): AjvError[] {
  const queries = site.panel.queries
  if (!Array.isArray(queries)) return errors
  let out = errors
  queries.forEach((query, i) => {
    if (!isRecord(query)) return
    const pointer = `${site.pointer}/queries/${i}`
    const branch = Object.hasOwn(query, "expression")
      ? queryBranches.expression
      : Object.hasOwn(query, "source")
        ? queryBranches.source
        : queryBranches.query
    branch(query, { instancePath: pointer })
    out = [
      ...out.filter((error) => !isWithin(error.instancePath, pointer)),
      ...(branch.errors ?? []),
    ]
  })
  return out
}

const exclusiveMembers = [
  {
    path: /\/overrides\/\d+\/match$/,
    keys: [
      "query",
      "series",
      "seriesRegex",
      "field",
      "fieldType",
      "value",
      "fields",
    ],
    message:
      "match must have exactly one of query, series, seriesRegex, field, fieldType, value, fields",
  },
  {
    path: /\/mappings\/\d+$/,
    keys: ["value", "range", "regex", "special"],
    message: "mapping must have exactly one of value, range, regex, special",
  },
]

const shapeKeywords = new Set(["required", "additionalProperties", "oneOf"])

const branchShape = /\/oneOf\/(\d+)\/(?:required|additionalProperties)$/

function branchOf(error: AjvError): number | undefined {
  const match = branchShape.exec(error.schemaPath)
  return match ? Number(match[1]) : undefined
}

function presentBranch(
  errors: AjvError[],
  path: string,
  keyCount: number
): number | undefined {
  const missing = new Set(
    errors
      .filter(
        (error) => error.instancePath === path && error.keyword === "required"
      )
      .map(branchOf)
  )
  const present = Array.from({ length: keyCount }, (_, i) => i).filter(
    (i) => !missing.has(i)
  )
  return present.length === 1 ? present[0] : undefined
}

function collapseExclusiveMembers(errors: AjvError[]): {
  errors: AjvError[]
  issues: SpecIssue[]
} {
  const issues: SpecIssue[] = []
  let rest = errors
  for (const error of errors) {
    const rule = exclusiveMembers.find((r) => r.path.test(error.instancePath))
    if (error.keyword !== "oneOf" || !rule) continue
    const path = error.instancePath
    const present = presentBranch(rest, path, rule.keys.length)
    if (present !== undefined) {
      rest = rest.filter((other) => {
        const branch = branchOf(other)
        return (
          other.instancePath !== path ||
          branch === undefined ||
          branch === present
        )
      })
      continue
    }
    const onlyShape = rest.every(
      (other) =>
        !isWithin(other.instancePath, path) ||
        (other.instancePath === path && shapeKeywords.has(other.keyword))
    )
    if (!onlyShape) continue
    rest = rest.filter((other) => other.instancePath !== path)
    issues.push({ path, message: rule.message })
  }
  return { errors: rest, issues }
}

export function validateSpecSchema(value: unknown): SpecValidation {
  if (run(value)) {
    return { valid: true, spec: value }
  }
  const collapsed = collapseExclusiveMembers(
    panelErrors(value, [...(run.errors ?? [])])
  )
  const seen = new Set<string>()
  const issues = [
    ...collapsed.errors.filter((error) => !isNoise(error)).map(toIssue),
    ...collapsed.issues,
  ].filter((issue) => {
    const key = `${issue.path}\u0000${issue.message}`
    if (seen.has(key)) return false
    seen.add(key)
    return true
  })
  return { valid: false, issues }
}

export type SpecValidator = typeof validateSpecSchema
