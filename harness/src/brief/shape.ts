import { z } from "zod"

export type GridPos = z.infer<typeof gridPos>

export type Panel = {
  id: string
  type: string
  title?: string | undefined
  gridPos: GridPos
  panels?: Panel[] | undefined
}

const gridPos = z.object({
  x: z.number(),
  y: z.number(),
  w: z.number(),
  h: z.number(),
})

const panel: z.ZodType<Panel> = z.lazy(() =>
  z.object({
    id: z.string(),
    type: z.string(),
    title: z.string().optional(),
    gridPos,
    panels: z.array(panel).optional(),
  })
)

const dashboard = z.object({
  title: z.string(),
  time: z.unknown(),
  refresh: z.string().optional(),
  tags: z.array(z.string()).optional(),
  links: z.array(z.unknown()).optional(),
  variables: z.array(z.object({ name: z.string() })).optional(),
  panels: z.array(panel),
})

export type Dashboard = z.infer<typeof dashboard>

const issues = z
  .array(z.object({ code: z.string(), message: z.string() }))
  .nullish()

const unverified = z.object({
  panels: z.array(z.object({ panel_id: z.string(), issues })).nullish(),
  variables: z.array(z.object({ name: z.string(), issues })).nullish(),
})

export type Unverified = z.infer<typeof unverified>
export type Issue = { code: string; message: string }

const attention = z.object({
  panel_id: z.string(),
  title: z.string(),
  status: z.string(),
  reason: z.string(),
})

export type Attention = z.infer<typeof attention>

const labels = z.record(z.string(), z.string())

const anchor = z.object({
  kind: z.string(),
  pos: z.object({ x: z.number(), y: z.number() }).optional(),
  from: z.string().optional(),
  to: z.string().optional(),
  series: labels.optional(),
  row: labels.optional(),
  column: z.string().optional(),
  category: z.string().optional(),
  id: z.string().optional(),
  quote: z.string().optional(),
  shown: z.string().optional(),
  window: z.object({ from: z.string(), to: z.string() }).optional(),
})

export type Anchor = z.infer<typeof anchor>

const pointer = z.object({
  anchor: anchor.nullish(),
  block_id: z.string().nullish(),
  observation_id: z.string().nullish(),
  thread_ask: z.boolean().optional(),
})

export type Pointer = z.infer<typeof pointer>

function conforms<S extends z.ZodType>(
  schema: S,
  value: unknown
): value is z.infer<S> {
  return schema.safeParse(value).success
}

function checked<S extends z.ZodType>(
  what: string,
  schema: S,
  value: unknown
): z.infer<S> {
  if (!conforms(schema, value)) {
    const path = schema.safeParse(value).error?.issues[0]?.path.join(".")
    throw new TypeError(
      `${what} does not have the expected shape at ${path ?? ""}`
    )
  }
  return value
}

export function dashboardOf(spec: unknown): Dashboard {
  return checked("spec", dashboard, spec)
}

export function unverifiedOf(value: unknown): Unverified {
  return checked("unverified", unverified, value)
}

export function attentionOf(value: unknown): Attention[] {
  return checked("conversion", z.array(attention), value)
}

export function pointerOf(value: unknown): Pointer {
  return checked("pointer", pointer, value)
}
