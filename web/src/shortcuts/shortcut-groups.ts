import { modChordLabel } from "@/lib/shortcuts"
import { sidebarChordKey } from "@/shell/sidebar-shortcut"

import { dashboardShortcuts, type ShortcutAction } from "./chords"

export type ShortcutPlace = "dashboard" | "logs" | "traces" | "trace" | "other"

const dashboardRouteId = "/_authed/d/$dashboardId/{-$slug}"
const placeRoutePrefixes = [
  ["logs", "/_authed/_shell/logs/$"],
  ["traces", "/_authed/_shell/traces/$"],
  ["trace", "/_authed/_shell/t/$"],
] as const

export function shortcutPlace(routeIds: readonly string[]): ShortcutPlace {
  if (routeIds.includes(dashboardRouteId)) return "dashboard"
  const found = placeRoutePrefixes.find(([, prefix]) =>
    routeIds.some((id) => id.startsWith(prefix))
  )
  return found?.[0] ?? "other"
}

export type ShortcutRow = { keys: readonly string[]; description: string }
type ShortcutGroup = { title: string | null; rows: ShortcutRow[] }

const everywhere: ReadonlySet<ShortcutAction> = new Set(["inbox", "help"])

function placeGroup(
  userAgent: string,
  place: Exclude<ShortcutPlace, "other">
): ShortcutGroup {
  const run = [`${modChordLabel(userAgent, "")}Enter`]
  const switchMode = {
    keys: [modChordLabel(userAgent, "I")],
    description: "Switch between writing a question and a query",
  }
  switch (place) {
    case "dashboard":
      return {
        title: "On a dashboard",
        rows: [
          ...dashboardShortcuts.filter(
            (shortcut) => !everywhere.has(shortcut.action)
          ),
          {
            keys: [modChordLabel(userAgent, "O")],
            description: "Change how chart hover is shared",
          },
        ],
      }
    case "logs":
      return {
        title: "On the logs page",
        rows: [
          { keys: ["/"], description: "Focus the query" },
          { keys: run, description: "Run the query" },
          switchMode,
          { keys: ["Ctrl Space"], description: "Complete the word" },
          {
            keys: ["j / k"],
            description: "Move to the next or previous line",
          },
          { keys: ["Enter"], description: "Open the line" },
          { keys: ["Escape"], description: "Close the line" },
        ],
      }
    case "traces":
      return {
        title: "In the trace search",
        rows: [
          { keys: run, description: "Run the search" },
          switchMode,
          {
            keys: ["j / k"],
            description: "Move to the next or previous trace",
          },
          { keys: ["Enter"], description: "Open the trace" },
        ],
      }
    case "trace":
      return {
        title: "On a trace",
        rows: [
          { keys: ["/"], description: "Find in the trace" },
          {
            keys: ["j / k"],
            description: "Move to the next or previous span",
          },
          { keys: ["Enter"], description: "Open or close the span" },
          { keys: ["Escape"], description: "Close the span" },
          {
            keys: ["← / →"],
            description: "Collapse or expand the span's children",
          },
        ],
      }
  }
}

export function shortcutGroups(
  userAgent: string,
  place: ShortcutPlace
): ShortcutGroup[] {
  const app: ShortcutRow[] = [
    ...dashboardShortcuts.filter((shortcut) => everywhere.has(shortcut.action)),
    {
      keys: [modChordLabel(userAgent, "K")],
      description: "Open the command palette",
    },
  ]
  if (place !== "dashboard") {
    app.push({
      keys: [modChordLabel(userAgent, sidebarChordKey)],
      description: "Collapse or expand the sidebar",
    })
  }
  return place === "other"
    ? [{ title: null, rows: app }]
    : [{ title: "Everywhere", rows: app }, placeGroup(userAgent, place)]
}
