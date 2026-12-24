import { maxPromptLength } from "@/prompts/rules"

export type AskKind = "investigate"

export type AskSearch = { prompt?: string; dashboard?: string; kind?: AskKind }

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

export function parseAskSearch(search: Record<string, unknown>): AskSearch {
  const value = search.prompt
  if (typeof value !== "string" && typeof value !== "number") return {}
  const prompt = String(value).trim()
  if (prompt === "") return {}
  const dashboard =
    typeof search.dashboard === "string" && uuid.test(search.dashboard)
      ? search.dashboard
      : undefined
  const kind = search.kind === "investigate" ? search.kind : undefined
  return {
    prompt: Array.from(prompt).slice(0, maxPromptLength).join(""),
    ...(dashboard === undefined ? {} : { dashboard }),
    ...(kind === undefined ? {} : { kind }),
  }
}
