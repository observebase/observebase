import { base } from "@/lib/workspace-base"

const claudeNoteMarker = "For Observebase dashboards"

const claudeNote = `${claudeNoteMarker}: first read open comments with the observebase list_threads tool, fix them with update_dashboard, then reply in its thread with post_message and resolve it with resolve_thread, passing the version that fixed it.`

export function claudeSnippet(mcpUrl: string): string {
  return [
    `claude mcp add --transport http --scope project observebase ${mcpUrl} \\`,
    `  --header 'Authorization: Bearer \${OBSERVEBASE_TOKEN}'`,
    `grep -qF '${claudeNoteMarker}' CLAUDE.md 2>/dev/null || echo '${claudeNote}' >> CLAUDE.md`,
  ].join("\n")
}

export function openCodeSnippet(mcpUrl: string): string {
  return [
    `"mcp": {`,
    `  "observebase": {`,
    `    "type": "remote",`,
    `    "url": "${mcpUrl}",`,
    `    "oauth": false,`,
    `    "headers": { "Authorization": "Bearer {env:OBSERVEBASE_TOKEN}" }`,
    `  }`,
    `}`,
  ].join("\n")
}

export function cliSnippet(publicUrl: string, workspaceBase = base): string {
  return `export OBSERVEBASE_SERVER=${publicUrl}${workspaceBase}\nobserve "checkout health by pod, last 6h"`
}
