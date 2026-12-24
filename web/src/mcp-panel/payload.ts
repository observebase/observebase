import * as z from "zod/mini"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { PanelDataResponse } from "@/dashboards/queries"
import type { DatasourceRef } from "@/datasources/queries"
import { isRecord } from "@/lib/parse"
import { isDataPanelType, type DataPanel } from "@/spec"

export type PanelPayload = {
  title: string
  panel: DataPanel
  data: PanelDataResponse
  datasources: DatasourceRef[]
  variables: Record<string, string[]>
  timezone?: string
  from: string
  to: string
  open_url: string
}

export const toolResultSchema = z.object({
  content: z.exactOptional(
    z.array(z.object({ type: z.string(), text: z.exactOptional(z.string()) }))
  ),
  structuredContent: z.exactOptional(z.unknown()),
  isError: z.exactOptional(z.boolean()),
})

export type ToolResult = z.output<typeof toolResultSchema>

const resolutionBase = "https://panel.invalid"

export function isHttpUrl(value: string): boolean {
  try {
    const { protocol } = new URL(value, resolutionBase)
    return protocol === "http:" || protocol === "https:"
  } catch {
    return false
  }
}

const dataPanel = z.custom<DataPanel>(
  (value: unknown) =>
    isRecord(value) &&
    !Array.isArray(value) &&
    typeof value.type === "string" &&
    isDataPanelType(value.type)
)

const payloadSchema = z.looseObject({
  title: z.string(),
  panel: dataPanel,
  data: componentSchemas.PanelData,
  datasources: z.array(z.object({ uid: z.string(), type: z.string() })),
  variables: z.record(z.string(), z.array(z.string())),
  timezone: z.exactOptional(z.string()),
  from: z.string(),
  to: z.string(),
  open_url: z.string().check(z.refine(isHttpUrl)),
})

export function payloadOf(result: ToolResult): PanelPayload | undefined {
  if (result.isError) return undefined
  const parsed = z.safeParse(payloadSchema, result.structuredContent)
  return parsed.success ? parsed.data : undefined
}

export function failureOf(result: ToolResult): string {
  const text = result.content?.find((part) => part.type === "text")?.text
  return text ?? "The panel could not be shown."
}
