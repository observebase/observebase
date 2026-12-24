import type { components } from "@/api/schema.gen"
import type { Variable } from "@/spec"

import type { PublicMode } from "./supported"

export type PublicLink = components["schemas"]["PublicLink"]

export type ExpiryChoice = "none" | "1d" | "7d" | "30d" | "date"

export const expiryChoices: { value: ExpiryChoice; label: string }[] = [
  { value: "none", label: "No expiry" },
  { value: "1d", label: "1 day" },
  { value: "7d", label: "7 days" },
  { value: "30d", label: "30 days" },
  { value: "date", label: "On a date" },
]

export const modeChoices: { value: PublicMode; label: string }[] = [
  { value: "frozen", label: "Frozen: the values selected now" },
  { value: "free", label: "Free: viewers choose" },
]

const dayMs = 86_400_000
const days: Record<Exclude<ExpiryChoice, "none" | "date">, number> = {
  "1d": 1,
  "7d": 7,
  "30d": 30,
}
const datePattern = /^(\d{4})-(\d{2})-(\d{2})$/

export type Expiry =
  { ok: true; expiresAt: string | null } | { ok: false; problem: string }

export function expiryFor(
  choice: ExpiryChoice,
  date: string,
  now = Date.now()
): Expiry {
  if (choice === "none") return { ok: true, expiresAt: null }
  if (choice !== "date") {
    return {
      ok: true,
      expiresAt: new Date(now + days[choice] * dayMs).toISOString(),
    }
  }
  const match = datePattern.exec(date)
  if (match === null) return { ok: false, problem: "Choose a date." }
  const [year = 0, month = 0, day = 0] = match.slice(1).map(Number)
  const chosen = new Date(year, month - 1, day)
  if (chosen.getMonth() !== month - 1 || chosen.getDate() !== day) {
    return { ok: false, problem: "Choose a date." }
  }
  const endOfDay = new Date(year, month - 1, day + 1)
  if (endOfDay.getTime() <= now) {
    return { ok: false, problem: "Choose today or a later date." }
  }
  return { ok: true, expiresAt: endOfDay.toISOString() }
}

export function expiryDraft(expiresAt: string | null): {
  choice: ExpiryChoice
  date: string
} {
  if (expiresAt === null) return { choice: "none", date: "" }
  const lastMoment = new Date(Date.parse(expiresAt) - 1)
  const pad = (value: number) => String(value).padStart(2, "0")
  return {
    choice: "date",
    date: `${String(lastMoment.getFullYear())}-${pad(lastMoment.getMonth() + 1)}-${pad(lastMoment.getDate())}`,
  }
}

export const expiryProblems = {
  codes: {
    invalid_expiry: "Choose today or a later date.",
    too_many_links:
      "This already has 20 working public links. Revoke one before you open this one again.",
  },
  notFound: "This public link no longer exists.",
}

const unusableText: Record<
  NonNullable<PublicLink["unusable_reason"]>,
  string
> = {
  expired: "Expired",
  admins_only_folder:
    "Not usable: the dashboard is in a folder only Admins can read",
  user_scoped: "Not usable: uses the viewer's identity",
  restricted_datasource: "Not usable: reads a datasource only Admins can query",
}

export function linkStatus(
  link: Pick<PublicLink, "unusable_reason">
): string | null {
  return link.unusable_reason === null
    ? null
    : unusableText[link.unusable_reason]
}

export function modeLabel(mode: PublicMode): string {
  return mode === "frozen" ? "Frozen variables" : "Free variables"
}

export function frozenSelections(
  variables: readonly Variable[] | undefined,
  vars: Record<string, string[]>
): Record<string, string[]> {
  const out: Record<string, string[]> = {}
  for (const variable of variables ?? []) {
    const values = vars[variable.name]
    if (values !== undefined && values.length > 0) out[variable.name] = values
  }
  return out
}

export function frozenValuesText(
  link: Pick<PublicLink, "variables" | "selections">
): string | null {
  if (link.variables !== "frozen") return null
  const entries = Object.entries(link.selections)
  if (entries.length === 0) return "Uses the dashboard's default values"
  return entries
    .map(([name, values]) => `${name}: ${values.join(", ")}`)
    .join("; ")
}
