import * as z from "zod/mini"

import { parseJson } from "@/lib/parse"

export type SpecSource = {
  title: string
  panels: number
  variables: number
  spec: Record<string, unknown>
}

type Nested = { panels?: unknown[] }

const nested = z.looseObject({ panels: z.exactOptional(z.array(z.unknown())) })

function countPanels(panels: unknown[]): number {
  let total = 0
  for (const panel of panels) {
    const parsed = z.safeParse(nested, panel)
    if (!parsed.success) continue
    const inner: Nested = parsed.data
    total += inner.panels === undefined ? 1 : countPanels(inner.panels)
  }
  return total
}

const specShape = z.looseObject({
  specVersion: z.string(),
  panels: z.array(z.unknown()),
  title: z.catch(z.string(), ""),
  variables: z.catch(z.array(z.unknown()), []),
})

export function readSpecSource(text: string): SpecSource | null {
  if (!text.trimStart().startsWith("{")) return null
  const spec = parseJson(z.record(z.string(), z.unknown()), text, null)
  if (spec === null) return null
  const parsed = z.safeParse(specShape, spec)
  if (!parsed.success) return null
  return {
    title: parsed.data.title,
    panels: countPanels(parsed.data.panels),
    variables: parsed.data.variables.length,
    spec,
  }
}

export function specSummaryLine(source: SpecSource): string {
  const panels = `${source.panels} panel${source.panels === 1 ? "" : "s"}`
  const variables = `${source.variables} variable${source.variables === 1 ? "" : "s"}`
  return `ObserveSpec dashboard · ${panels} · ${variables}`
}
