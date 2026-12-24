import { sentence, type ProblemTexts } from "@/api/errors"
import { noModelText } from "@/lib/copy"

import type { CustomAgentDraft } from "./queries"

export const maxDescribeLength = 2000

export const describeProblems: ProblemTexts = {
  codes: {
    agent_unavailable: (error) =>
      error.status === 503
        ? `${noModelText}, so Observer cannot draft an agent.`
        : sentence(error.message),
  },
}

const changedText: Record<CustomAgentDraft["changed"][number], string> = {
  name: "name",
  instructions: "brief",
  datasources: "datasources",
  folders: "folders",
  tools: "tools",
  tell: "who to tell",
  model: "model",
  triggers: "triggers",
  budget: "budget",
}

export function changedLine(draft: Pick<CustomAgentDraft, "changed">): string {
  return draft.changed.length === 0
    ? ""
    : `Changed: ${draft.changed.map((field) => changedText[field]).join(", ")}`
}

export function requestProblem(request: string): string | null {
  const trimmed = request.trim()
  if (trimmed === "") return "Say what the agent should watch first."
  if (Array.from(trimmed).length > maxDescribeLength) {
    return `Use at most ${maxDescribeLength} characters.`
  }
  return null
}

export const redraftTruncatedText =
  "Only your latest request was used; the earlier ones were too long to send together."

export function redraftText(requests: readonly string[]): {
  text: string
  truncated: boolean
} {
  const all = requests.join("\n")
  return requestProblem(all) === null
    ? { text: all, truncated: false }
    : { text: requests.at(-1) ?? "", truncated: requests.length > 1 }
}

export const versionConflictCode = "version_conflict"
