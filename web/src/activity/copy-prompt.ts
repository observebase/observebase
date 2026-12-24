export function commentsListCommand(dashboardId: string): string {
  return `observebase threads list ${dashboardId}`
}

const hiddenCharacters =
  /[\p{Cc}\u061C\u200E\u200F\u202A-\u202E\u2066-\u2069]/gu

function plainTitle(title: string): string {
  const cleaned = title
    .replace(/\s+/g, " ")
    .replace(hiddenCharacters, "")
    .replace(/ {2,}/g, " ")
    .trim()
  return cleaned === "" ? "Untitled dashboard" : cleaned
}

export function claudeCodePrompt(input: {
  dashboardId: string
  title: string
  url: string
}): string {
  return [
    `Work through the open comments on the Observebase dashboard "${plainTitle(input.title)}" (${input.url}).`,
    `List them with the Observebase MCP tool list_threads, or run: ${commentsListCommand(input.dashboardId)}`,
    "For each one, change the dashboard with update_dashboard, reply in its thread with post_message, and resolve it with resolve_thread, passing the version you saved.",
  ].join("\n")
}
