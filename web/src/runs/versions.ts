import type { components } from "@/api/schema.gen"
import { browserZoneName } from "@/lib/time"
import { isDataPanel, isPanelQuery, type Panel } from "@/spec"

type RunVersion = components["schemas"]["RunVersion"]
type Claim = components["schemas"]["FindingClaim"]
type Figure = components["schemas"]["FindingClaimFigure"]
type PanelData = components["schemas"]["PanelData"]

type VersionTimes = Pick<RunVersion, "from" | "to" | "as_of" | "created_at">

function dayKey(at: Date, zone: string | undefined): string {
  return new Intl.DateTimeFormat("en-CA", {
    timeZone: zone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(at)
}

function shortDate(at: Date, zone: string | undefined): string {
  return new Intl.DateTimeFormat("en-GB", {
    timeZone: zone,
    day: "numeric",
    month: "short",
  }).format(at)
}

function clock(at: Date, zone: string | undefined): string {
  return new Intl.DateTimeFormat("en-GB", {
    timeZone: zone,
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).format(at)
}

export function dayWord(iso: string, now: Date, zone?: string): string {
  const at = new Date(iso)
  const day = dayKey(at, zone)
  if (day === dayKey(now, zone)) return "Today"
  const yesterday = new Date(now.getTime() - 86_400_000)
  if (day === dayKey(yesterday, zone)) return "Yesterday"
  return shortDate(at, zone)
}

function windowEnd(version: VersionTimes): string {
  return version.to ?? version.created_at
}

export function clockRange(from: string, to: string, zone?: string): string {
  const start = new Date(from)
  const end = new Date(to)
  const startText =
    dayKey(start, zone) === dayKey(end, zone)
      ? clock(start, zone)
      : `${shortDate(start, zone)} ${clock(start, zone)}`
  return `${startText} to ${clock(end, zone)} ${browserZoneName(end, zone)}`
}

export function versionLabel(
  version: VersionTimes,
  now: Date,
  zone?: string
): string {
  const end = windowEnd(version)
  const day = dayWord(end, now, zone)
  const time = clock(new Date(end), zone)
  return day === "Today" || day === "Yesterday"
    ? `${time} ${day.toLowerCase()}`
    : `${day} ${time}`
}

export function newestWindowFirst<T extends VersionTimes>(
  versions: readonly T[]
): T[] {
  return [...versions].sort((a, b) => {
    const byWindow = Date.parse(windowEnd(b)) - Date.parse(windowEnd(a))
    return byWindow !== 0
      ? byWindow
      : Date.parse(b.created_at) - Date.parse(a.created_at)
  })
}

export type ClaimRow = {
  left: Claim | null
  right: Claim | null
  moved: boolean
}

function words(text: string): string {
  return text.trim().toLowerCase().replace(/\s+/g, " ")
}

function quantities(claim: Claim): Map<string, Figure> {
  const named = new Map<string, Figure>()
  for (const figure of claim.figures) {
    if (figure.quantity === null || figure.quantity.trim() === "") continue
    const key = words(figure.quantity)
    if (!named.has(key)) named.set(key, figure)
  }
  return named
}

const movedShare = 0.2

function figureMoved(a: Figure, b: Figure): boolean {
  if ((a.unit ?? "") !== (b.unit ?? "")) return true
  const largest = Math.max(Math.abs(a.value), Math.abs(b.value))
  return largest > 0 && Math.abs(a.value - b.value) / largest >= movedShare
}

function numbersMoved(left: Claim, right: Claim): boolean {
  const leftNamed = quantities(left)
  const rightNamed = quantities(right)
  const shared = [...leftNamed.keys()].filter((key) => rightNamed.has(key))
  if (shared.length > 0) {
    return shared.some((key) => {
      const a = leftNamed.get(key)
      const b = rightNamed.get(key)
      return a === undefined || b === undefined || figureMoved(a, b)
    })
  }
  if (left.figures.length !== right.figures.length) return true
  return left.figures.some((figure, index) => {
    const other = right.figures[index]
    return other === undefined || figureMoved(figure, other)
  })
}

function pairClaims(
  left: readonly Claim[],
  right: readonly Claim[]
): (number | null)[] {
  const pairs: (number | null)[] = left.map(() => null)
  const taken = new Set<number>()
  const rightNamed = right.map(quantities)
  left.forEach((claim, leftIndex) => {
    const named = quantities(claim)
    if (named.size === 0) return
    let best = -1
    let bestShared = 0
    for (const [rightIndex, other] of rightNamed.entries()) {
      if (taken.has(rightIndex)) continue
      const shared = [...named.keys()].filter((key) => other.has(key)).length
      if (shared > bestShared) {
        best = rightIndex
        bestShared = shared
      }
    }
    if (best >= 0) {
      pairs[leftIndex] = best
      taken.add(best)
    }
  })
  left.forEach((claim, leftIndex) => {
    if (pairs[leftIndex] !== null) return
    const text = words(claim.text)
    const match = right.findIndex(
      (other, rightIndex) =>
        !taken.has(rightIndex) && words(other.text) === text
    )
    if (match >= 0) {
      pairs[leftIndex] = match
      taken.add(match)
    }
  })
  return pairs
}

export function compareClaims(
  left: readonly Claim[],
  right: readonly Claim[]
): ClaimRow[] {
  const pairs = pairClaims(left, right)
  const rows: { row: ClaimRow; rightIndex: number | null }[] = left.map(
    (claim, index) => {
      const rightIndex = pairs[index] ?? null
      const other = rightIndex === null ? null : (right[rightIndex] ?? null)
      return {
        row: {
          left: claim,
          right: other,
          moved: other !== null && numbersMoved(claim, other),
        },
        rightIndex,
      }
    }
  )
  const paired = new Set(pairs.filter((index) => index !== null))
  right.forEach((claim, rightIndex) => {
    if (paired.has(rightIndex)) return
    let after = -1
    rows.forEach((entry, position) => {
      if (entry.rightIndex !== null && entry.rightIndex < rightIndex) {
        after = position
      }
    })
    rows.splice(after + 1, 0, {
      row: { left: null, right: claim, moved: false },
      rightIndex,
    })
  })
  return rows.map((entry) => entry.row)
}

export function movedCountText(rows: readonly ClaimRow[]): string {
  const moved = rows.filter((row) => row.moved).length
  if (moved === 0) return "No claim's numbers moved."
  return moved === 1
    ? "1 claim's numbers moved."
    : `${moved} claims' numbers moved.`
}

export type TextPart = { text: string; figure: boolean }

export function figureParts(
  text: string,
  figures: readonly Pick<Figure, "text">[]
): TextPart[] {
  const parts: TextPart[] = []
  let cursor = 0
  for (const figure of figures) {
    const at = text.indexOf(figure.text, cursor)
    if (figure.text === "" || at < 0) continue
    if (at > cursor) parts.push({ text: text.slice(cursor, at), figure: false })
    parts.push({ text: figure.text, figure: true })
    cursor = at + figure.text.length
  }
  if (cursor < text.length) {
    parts.push({ text: text.slice(cursor), figure: false })
  }
  return parts
}

function readOf(panel: Panel): string | null {
  if (!isDataPanel(panel) || panel.type !== "timeseries") return null
  const queries = panel.queries.filter(isPanelQuery)
  if (queries.length !== 1) return null
  return JSON.stringify(
    queries.map((query) => [
      query.datasource ?? panel.datasource ?? "",
      words(query.query),
    ])
  )
}

export type SharedRead = { left: Panel; right: Panel }

export function sharedRead(
  left: readonly Panel[],
  right: readonly Panel[]
): SharedRead | null {
  for (const panel of left) {
    const read = readOf(panel)
    if (read === null) continue
    const other = right.find((candidate) => readOf(candidate) === read)
    if (other !== undefined) return { left: panel, right: other }
  }
  return null
}

export type OverlayPoint = { offset: number; value: number }

export function overlayPoints(data: PanelData): OverlayPoint[] | null {
  const frame = data.frames[0]
  if (data.frames.length !== 1 || frame === undefined) return null
  const time = frame.fields.find((field) => field.type === "time")
  const numbers = frame.fields.filter((field) => field.type === "number")
  const value = numbers[0]
  if (time === undefined || value === undefined || numbers.length !== 1) {
    return null
  }
  const start = Date.parse(data.meta.from)
  if (Number.isNaN(start)) return null
  const points: OverlayPoint[] = []
  time.values.forEach((at, index) => {
    const reading = value.values[index]
    if (typeof at !== "number" || typeof reading !== "number") return
    points.push({ offset: at - start, value: reading })
  })
  return points.length === 0 ? null : points
}

export function niceCeiling(value: number): number {
  if (!(value > 0)) return 1
  const power = 10 ** Math.floor(Math.log10(value))
  const step = [1, 2, 2.5, 5, 10].find((each) => each * power >= value) ?? 10
  return step * power
}

const dayMs = 86_400_000

export function sameWindowDayBefore(
  version: Pick<RunVersion, "from" | "to">
): { from: string; to: string } | null {
  if (version.from === null || version.to === null) return null
  const from = new Date(version.from).getTime()
  const to = new Date(version.to).getTime()
  if (Number.isNaN(from) || Number.isNaN(to)) return null
  return { from: String(from - dayMs), to: String(to - dayMs) }
}

const workingStates: readonly RunVersion["state"][] = [
  "queued",
  "running",
  "canceling",
  "input_required",
]

type VersionState = Pick<RunVersion, "id" | "state">

export function newerVersion(
  id: string,
  versions: readonly VersionState[] | undefined
): VersionState | null {
  const newest = versions?.at(-1)
  if (newest === undefined || newest.id === id) return null
  return versions?.some((version) => version.id === id) === true ? newest : null
}

export function foldsIntoNewer(newestState: RunVersion["state"]): boolean {
  return !workingStates.includes(newestState)
}
