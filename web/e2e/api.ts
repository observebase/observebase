import { randomUUID } from "node:crypto"
import { readFileSync } from "node:fs"
import { join } from "node:path"

import type { APIRequestContext, APIResponse } from "@playwright/test"

export type Spec = Record<string, unknown> & {
  title: string
  panels: Array<Record<string, unknown>>
}

const baseURL = process.env.OBSERVEBASE_E2E_BASE_URL ?? "http://localhost:18080"

export const mutationHeaders = {
  Origin: baseURL,
  "Content-Type": "application/json",
}

export function loadSpec(name: string): Spec {
  const text = readFileSync(join(import.meta.dirname, "data", `${name}.json`), {
    encoding: "utf8",
  })
  return JSON.parse(text) as Spec
}

export function uniqueTitle(base: string): string {
  return `${base} ${Date.now().toString(36)}${randomUUID().slice(0, 4)}`
}

async function expectStatus(
  response: APIResponse,
  expected: number,
  what: string
): Promise<unknown> {
  const text = await response.text()
  if (response.status() !== expected) {
    throw new Error(
      `${what}: expected ${expected}, got ${response.status()}: ${text}`
    )
  }
  return JSON.parse(text)
}

export async function createDashboard(
  request: APIRequestContext,
  spec: Spec,
  summary?: string
): Promise<{ id: string; version: number }> {
  const response = await request.post("/api/v1/dashboards", {
    headers: mutationHeaders,
    data: { spec, summary },
  })
  const body = (await expectStatus(response, 201, "create dashboard")) as {
    dashboard: { id: string }
    version: { version: number }
  }
  return { id: body.dashboard.id, version: body.version.version }
}
