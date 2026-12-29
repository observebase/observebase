import type { components } from "@/api/schema.gen"

type Finding = components["schemas"]["Finding"]
type NotChecked = components["schemas"]["FindingNotChecked"]
type CheckedDatasource = components["schemas"]["FindingCheckedDatasource"]

export type EvidenceItem = {
  id: string
  label: string
  title: string
  from: string
  to: string
  own: boolean
}

function evidenceNumber(id: string): number | null {
  const match = /^evidence-([0-9]+)$/.exec(id)
  return match === null ? null : Number(match[1])
}

export function evidenceItems(
  finding: Pick<Finding, "evidence" | "evidence_windows" | "from" | "to">
): EvidenceItem[] {
  return finding.evidence.map((panel, index) => {
    const id = typeof panel.id === "string" ? panel.id : `evidence-${index + 1}`
    const title = typeof panel.title === "string" ? panel.title : ""
    const window = finding.evidence_windows?.find(
      (item) => item.panel_id === id
    )
    return {
      id,
      label: `E${evidenceNumber(id) ?? index + 1}`,
      title: title === "" ? `Evidence ${index + 1}` : title,
      from: window?.from ?? finding.from,
      to: window?.to ?? finding.to,
      own: window?.own ?? false,
    }
  })
}

const reasonWords: Record<NotChecked["reason"], string> = {
  unreachable: "unreachable",
  no_access: "no access",
  no_match: "nothing matched",
  timed_out: "timed out",
  out_of_scope: "outside the question",
  not_a_source: "holds nothing about this",
}

export function datasourceNames(
  finding: {
    checked_datasources?: readonly CheckedDatasource[] | undefined
    not_checked?: readonly NotChecked[] | undefined
  },
  fallback: ReadonlyMap<string, string> = new Map()
): ReadonlyMap<string, string> {
  const names = new Map(fallback)
  for (const item of finding.checked_datasources ?? []) {
    if (item.name !== null) names.set(item.uid, item.name)
  }
  for (const item of finding.not_checked ?? []) {
    if (item.datasource !== null && typeof item.datasource_name === "string")
      names.set(item.datasource, item.datasource_name)
  }
  return names
}

export function refusedText(count: number): string | null {
  if (count <= 0) return null
  return `${count} ${count === 1 ? "read was" : "reads were"} refused before the answer was saved, so counts may be partial.`
}

export function strengthText(
  finding: Pick<Finding, "strength" | "confidence">
): string | null {
  const reads = finding.strength
  if (reads === null || reads === undefined) return null
  if (reads === 0) return "Not confirmed by any read"
  return `Confirmed by ${reads} ${reads === 1 ? "read" : "reads"}`
}

export function claimEvidenceLabel(
  id: string,
  items: readonly EvidenceItem[]
): string {
  return items.find((item) => item.id === id)?.label ?? id
}

type Cause = components["schemas"]["FindingCause"]
type Figure = components["schemas"]["FindingClaimFigure"]

export type TextPart = { kind: "text" | "figure" | "code"; text: string }

type Span = { start: number; end: number; kind: "figure" | "code" }

const identifierPattern = /\b[A-Za-z][A-Za-z0-9]*(?:_[A-Za-z0-9]+)+\b/g
const codeSpanPattern = /`([^`\n]+)`/g
const numberPattern =
  /\b\d+ in \d[\d,]*\b|\b\d[\d,.:]*(?:\s?(?:ms|s|\/min|\/s)\b|%|x\b)?/g

function spansOf(pattern: RegExp, text: string, kind: Span["kind"]): Span[] {
  return Array.from(text.matchAll(pattern), (match) => ({
    start: match.index,
    end: match.index + match[0].length,
    kind,
  }))
}

function figureSpans(text: string, figures: readonly string[]): Span[] {
  const spans: Span[] = []
  let cursor = 0
  for (const figure of figures) {
    if (figure === "") continue
    let at = text.indexOf(figure, cursor)
    if (at < 0) at = text.indexOf(figure)
    if (at < 0) continue
    spans.push({ start: at, end: at + figure.length, kind: "figure" })
    cursor = at + figure.length
  }
  return spans
}

export function textParts(
  text: string,
  figures: readonly string[],
  numbers = false
): TextPart[] {
  const candidates = [
    ...spansOf(codeSpanPattern, text, "code"),
    ...figureSpans(text, figures),
    ...spansOf(identifierPattern, text, "code"),
    ...(numbers ? spansOf(numberPattern, text, "figure") : []),
  ]
  const kept: Span[] = []
  for (const span of candidates) {
    if (kept.some((other) => span.start < other.end && other.start < span.end))
      continue
    kept.push(span)
  }
  kept.sort((a, b) => a.start - b.start)
  const parts: TextPart[] = []
  let cursor = 0
  for (const span of kept) {
    if (span.start > cursor)
      parts.push({ kind: "text", text: text.slice(cursor, span.start) })
    const raw = text.slice(span.start, span.end)
    const quoted = raw.length > 1 && raw.startsWith("`") && raw.endsWith("`")
    parts.push({ kind: span.kind, text: quoted ? raw.slice(1, -1) : raw })
    cursor = span.end
  }
  if (cursor < text.length)
    parts.push({ kind: "text", text: text.slice(cursor) })
  return parts
}

export function claimParts(claim: {
  text: string
  figures: readonly Pick<Figure, "text">[]
}): TextPart[] {
  return textParts(
    claim.text,
    claim.figures.map((figure) => figure.text)
  )
}

const leadLength = 200

function plainLine(line: string): string {
  return line
    .replace(/^[#>\-*+\s]+/, "")
    .replace(/\*\*|__/g, "")
    .trim()
}

function sameText(a: string, b: string): boolean {
  const flat = (text: string) => text.replace(/\s+/g, " ").trim().toLowerCase()
  return flat(a) === flat(b)
}

export function leadSentence(
  finding: Pick<Finding, "markdown" | "claims">
): string | null {
  const claims = finding.claims ?? []
  if (claims.length === 0) return null
  const first = finding.markdown
    .split("\n")
    .map((line) => line.trim())
    .find((line) => line !== "")
  if (first === undefined) return null
  const line = plainLine(first)
  if (line === "" || claims.some((claim) => sameText(claim.text, line)))
    return null
  const chars = Array.from(line)
  return chars.length > leadLength
    ? chars.slice(0, leadLength).join("").trimEnd()
    : line
}

export function leadParts(
  lead: string,
  claims: readonly { figures: readonly Pick<Figure, "text">[] }[]
): TextPart[] {
  return textParts(
    lead,
    claims.flatMap((claim) => claim.figures.map((figure) => figure.text)),
    true
  )
}

export function evidenceNumeral(label: string): string {
  return label.replace(/^E/, "")
}

export function panelDatasource(panel: unknown): string | null {
  if (typeof panel !== "object" || panel === null) return null
  if ("datasource" in panel && typeof panel.datasource === "string")
    return panel.datasource
  if (!("queries" in panel) || !Array.isArray(panel.queries)) return null
  const queries: unknown[] = panel.queries
  for (const query of queries) {
    if (
      typeof query === "object" &&
      query !== null &&
      "datasource" in query &&
      typeof query.datasource === "string"
    )
      return query.datasource
  }
  return null
}

export function notCheckedLine(
  item: NotChecked,
  names: ReadonlyMap<string, string>
): { name: string; why: string } {
  const name =
    item.datasource !== null && item.name === item.datasource
      ? (names.get(item.datasource) ?? item.name)
      : item.name
  return { name, why: item.note ?? reasonWords[item.reason] }
}

function zoned(zone: string | undefined) {
  return zone === undefined ? {} : { timeZone: zone }
}

function dayOf(at: Date, zone: string | undefined, year: boolean): string {
  return new Intl.DateTimeFormat("en-GB", {
    day: "numeric",
    month: "short",
    ...(year ? { year: "numeric" } : {}),
    ...zoned(zone),
  }).format(at)
}

function clockOf(at: Date, zone: string | undefined): string {
  return new Intl.DateTimeFormat("en-GB", {
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
    ...zoned(zone),
  }).format(at)
}

function isInstant(text: string): boolean {
  return /^\d{4}-\d{2}-\d{2}T/.test(text) && !Number.isNaN(Date.parse(text))
}

export function momentText(
  iso: string,
  zone?: string,
  now: Date = new Date()
): string {
  if (!isInstant(iso)) return iso
  const at = new Date(iso)
  if (dayOf(now, zone, true) === dayOf(at, zone, true)) return clockOf(at, zone)
  const year = new Intl.DateTimeFormat("en-GB", {
    year: "numeric",
    ...zoned(zone),
  })
  const sameYear = year.format(at) === year.format(now)
  return `${dayOf(at, zone, !sameYear)} ${clockOf(at, zone)}`
}

export function captionWindow(
  from: string,
  to: string,
  zone?: string,
  now: Date = new Date()
): string | null {
  if (!isInstant(from) || !isInstant(to)) return null
  const start = new Date(from)
  const end = new Date(to)
  const startText = momentText(from, zone, now)
  if (dayOf(start, zone, true) !== dayOf(end, zone, true))
    return `${startText} to ${momentText(to, zone, now)}`
  return `${startText} to ${clockOf(end, zone)}`
}

function rootCauseOf(finding: Pick<Finding, "causes">): Cause | undefined {
  const causes = finding.causes ?? []
  return (
    causes.find((cause) => cause.stated && cause.relation !== "knock_on") ??
    causes[0]
  )
}

function triggerText(trigger: NonNullable<Cause["trigger"]>): string {
  const { key, value } = trigger
  switch (trigger.kind) {
    case "deploy":
      return value === null ? `deploy ${key}` : `deploy ${key} ${value}`
    case "feature_flag":
      return value === null ? `flag ${key}` : `flag ${key} set to ${value}`
    case "config_value":
      return value === null ? key : `${key} set to ${value}`
    default:
      return value === null ? key : `${key} ${value}`
  }
}

export type LeadMoment = {
  at: string
  clock: string
  trigger: string | null
  label: string
}

export function leadMoment(
  finding: Pick<Finding, "onset" | "causes">,
  zone?: string,
  now: Date = new Date()
): LeadMoment | null {
  const cause = rootCauseOf(finding)
  const at = finding.onset ?? cause?.onset ?? null
  if (at === null || !isInstant(at)) return null
  const clock = momentText(at, zone, now)
  const trigger = cause?.trigger == null ? null : triggerText(cause.trigger)
  return {
    at,
    clock,
    trigger,
    label: trigger === null ? `Started at ${clock}` : `${trigger} at ${clock}`,
  }
}

export function leadItem(
  finding: Pick<Finding, "causes" | "claims">,
  items: readonly EvidenceItem[],
  isChart: (id: string) => boolean
): EvidenceItem | null {
  const ids = [
    ...(rootCauseOf(finding)?.evidence.panels ?? []),
    ...(finding.claims ?? []).flatMap((claim) =>
      claim.inferred ? [] : claim.evidence
    ),
    ...items.map((item) => item.id),
  ]
  const ordered = ids
    .map((id) => items.find((item) => item.id === id))
    .filter((item) => item !== undefined)
  return ordered.find((item) => isChart(item.id)) ?? ordered[0] ?? null
}

export type CitedText = { text: string; evidence: readonly string[] }

export type CauseRow = {
  summary: string
  mechanism: string | null
  evidence: readonly string[]
}

export function causeRow(
  finding: Pick<Finding, "root_cause" | "causes" | "claims">
): CauseRow | null {
  const root = finding.root_cause ?? null
  if (root === null) return null
  const cause = rootCauseOf(finding)
  const mechanism = cause?.mechanism.trim() ?? ""
  const cited = cause?.evidence.panels ?? []
  const firstClaim = (finding.claims ?? []).find((claim) => !claim.inferred)
  return {
    summary: root.summary,
    mechanism:
      mechanism === "" || sameText(mechanism, root.summary) ? null : mechanism,
    evidence: cited.length > 0 ? cited : (firstClaim?.evidence ?? []),
  }
}

export function strengthDetail(
  finding: Pick<Finding, "hypotheses">
): CitedText | null {
  const confirmed = (finding.hypotheses ?? []).find(
    (hypothesis) => hypothesis.status === "confirmed"
  )
  if (confirmed?.detail == null) return null
  return { text: confirmed.detail, evidence: confirmed.evidence }
}

export function ruledOutItems(
  finding: Pick<Finding, "hypotheses" | "ruled_out">
): CitedText[] {
  const ruled = (finding.hypotheses ?? []).filter(
    (hypothesis) => hypothesis.status === "ruled_out"
  )
  if (ruled.length > 0)
    return ruled.map((hypothesis) => ({
      text: hypothesis.text,
      evidence: hypothesis.evidence,
    }))
  return (finding.ruled_out ?? []).map((text) => ({ text, evidence: [] }))
}

export function startsWithText(parts: {
  cause: boolean
  evidence: string | null
  ledger: boolean
}): string | null {
  const named = [
    parts.cause ? "the cause" : null,
    parts.evidence,
    parts.ledger ? "the ledger" : null,
  ].filter((part) => part !== null)
  if (!parts.cause || named.length === 0) return null
  const last = named.pop()
  const list = named.length === 0 ? last : `${named.join(", ")} and ${last}`
  return `The observation starts with ${list}.`
}
