import type { PageCommand } from "./send-plan"

export function followUpPlaceholder(input: {
  active: boolean
  command: PageCommand | null
  about: "dashboard" | "observation" | null
  dashboardTitle: string | undefined
  replaying: boolean
  afterFinding: boolean
  scoped: boolean
  narrow: boolean
  queued: boolean
}): string {
  const dashboard = input.dashboardTitle ?? "this dashboard"
  if (input.active) {
    return input.queued ? "Add to the queued message" : "Queue a follow-up"
  }
  if (input.command === "investigate") {
    if (input.replaying) return "Investigate inside the replay window"
    return input.about === "dashboard"
      ? `Investigate something on ${dashboard}`
      : "Describe what to investigate"
  }
  if (input.afterFinding) return "Ask about this answer"
  if (input.about === "dashboard")
    return `Ask about ${dashboard}, or describe a change`
  if (input.about === "observation") return "Ask about this observation"
  if (input.replaying) return "Ask inside the replay window"
  if (input.scoped && input.narrow) return "Ask a follow-up"
  return "Ask about your services, or describe what you need"
}
