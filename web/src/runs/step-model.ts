import type { components } from "@/api/schema.gen"
type Scope = components["schemas"]["Scope"]

export type RerunWindow = { label: string; from: string; to: string }

type WindowedRun = {
  from: string | null
  to: string | null
  scope?: Pick<Scope, "from" | "to"> | null | undefined
}

function windowMs(run: WindowedRun): { start: number; end: number } | null {
  if (run.from === null || run.to === null) return null
  const start = Date.parse(run.from)
  const end = Date.parse(run.to)
  if (Number.isNaN(start) || Number.isNaN(end) || end <= start) return null
  return { start, end }
}

export function sameWindow(run: WindowedRun): RerunWindow | null {
  const from = run.scope?.from ?? null
  const to = run.scope?.to ?? null
  if (from !== null && from !== "" && to !== null && to !== "") {
    return { label: "", from, to }
  }
  const window = windowMs(run)
  if (window === null) return null
  return { label: "", from: String(window.start), to: String(window.end) }
}
