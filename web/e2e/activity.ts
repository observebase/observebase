import { readFileSync } from "node:fs"
import { join } from "node:path"

import type { Spec } from "./api"

const repoRoot = join(import.meta.dirname, "..", "..")

function readJson(...segments: string[]): unknown {
  return JSON.parse(
    readFileSync(join(repoRoot, ...segments), { encoding: "utf8" })
  )
}

export function fixturePrompt(file: string): string {
  return (readJson("e2e", "fixtures", "llm", file) as { prompt: string }).prompt
}

export function agentSpec(): Spec {
  return (
    readJson("e2e", "fixtures", "api", "dashboard-valid.json") as {
      spec: Spec
    }
  ).spec
}
