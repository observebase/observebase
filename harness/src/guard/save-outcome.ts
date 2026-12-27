import { isRecord } from "../narrow"
import * as text from "./text"
import type { CallResult } from "./types"

export const saveResult = "save_result"

export type StreakKind = "generic" | "length" | "restricted"

type SaveOutcome =
  | {
      kind: "accepted"
      as:
        | "built"
        | "card"
        | "saved"
        | "finding"
        | "suggested"
        | "proposed"
        | "drafted"
    }
  | { kind: "rejected"; streak: StreakKind }
  | { kind: "neutral" }

function errorCode(content: string): string {
  try {
    const parsed: unknown = JSON.parse(content)
    const code = isRecord(parsed) ? parsed["code"] : undefined
    return typeof code === "string" ? code : ""
  } catch {
    return ""
  }
}

export function saveOutcomeOf(tool: string, result: CallResult): SaveOutcome {
  if (result.isError) {
    if (result.settled !== null) {
      return { kind: "neutral" }
    }
    switch (errorCode(result.content)) {
      case text.codeRestrictedAnswer:
        return { kind: "rejected", streak: "restricted" }
      case text.codeFindingTooLong:
        return { kind: "rejected", streak: "length" }
    }
    return { kind: "rejected", streak: "generic" }
  }
  switch (result.settled) {
    case null:
      return { kind: "accepted", as: tool === saveResult ? "card" : "built" }
    case "finding":
    case "suggested":
    case "proposed":
    case "drafted":
    case "saved":
      return { kind: "accepted", as: result.settled }
  }
  return { kind: "neutral" }
}
