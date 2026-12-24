import {
  dataPanelTypes,
  findPanel,
  type Dashboard,
  type Panel,
  type SpecValidator,
} from "@/spec"

import { isEditablePanel, type EditablePanel } from "./draft"
import { jsonSyntaxError } from "@/lib/json-error"
import { isRecord } from "@/lib/parse"

export const missingPanelMessage =
  "This panel is not in the version you are editing."

type IssueScope = "dashboard" | "panel"

export type JsonIssue = {
  path: string
  message: string
  scope: IssueScope
  line?: number
}
export type ParsedPanel =
  { ok: true; panel: EditablePanel } | { ok: false; issues: JsonIssue[] }

export function formatPanel(panel: EditablePanel): string {
  return JSON.stringify(panel, null, 2)
}

export function withPanel(
  spec: Dashboard,
  panelId: string,
  panel: EditablePanel
): Dashboard | null {
  const entry = findPanel(spec, panelId)
  if (!entry) return null
  const copy = structuredClone(spec)
  const [, , top, , child] = entry.pointer.split("/")
  if (child === undefined) {
    copy.panels[Number(top)] = panel
  } else {
    const row = copy.panels[Number(top)]
    if (row === undefined) throw new Error(`no panel at ${entry.pointer}`)
    if (row.type === "row" && row.panels) row.panels[Number(child)] = panel
  }
  return copy
}

function listAt(value: unknown, key: string): unknown[] | undefined {
  if (!isRecord(value)) return undefined
  const list = value[key]
  return Array.isArray(list) ? list : undefined
}

function withPanelJson(
  spec: Dashboard,
  pointer: string,
  panel: Record<string, unknown>
): unknown {
  const copy: unknown = structuredClone(spec)
  const [, , top, , child] = pointer.split("/")
  const panels = listAt(copy, "panels")
  if (panels === undefined) return null
  if (child === undefined) {
    panels[Number(top)] = panel
    return copy
  }
  const row = panels[Number(top)]
  if (row === undefined) throw new Error(`no panel at ${pointer}`)
  const children = listAt(row, "panels")
  if (children !== undefined) children[Number(child)] = panel
  return copy
}

type PanelKind = "data" | "text" | "dashlist" | "news"

function kindOf(type: unknown): PanelKind | null {
  if (type === "text" || type === "dashlist" || type === "news") return type
  return typeof type === "string" &&
    dataPanelTypes.some((dataType) => dataType === type)
    ? "data"
    : null
}

function typeIssue(
  value: Record<string, unknown>,
  current: Panel
): JsonIssue | null {
  if (value.type === "row" || value.type === "placeholder") {
    return {
      path: "/type",
      message: "Choose a data panel type or text.",
      scope: "panel",
    }
  }
  const next = kindOf(value.type)
  if (next === null) {
    return {
      path: "/type",
      message:
        typeof value.type === "string"
          ? `"${value.type}" is not a panel type.`
          : "The panel needs a type.",
      scope: "panel",
    }
  }
  if (next !== kindOf(current.type)) {
    return {
      path: "/type",
      message:
        "Use the panel type picker in the editor to change a data panel's type.",
      scope: "panel",
    }
  }
  return null
}

function scopedIssue(
  pointer: string,
  issue: { path: string; message: string }
): JsonIssue {
  if (issue.path === pointer) return { ...issue, path: "", scope: "panel" }
  if (issue.path.startsWith(pointer + "/")) {
    return {
      ...issue,
      path: issue.path.slice(pointer.length),
      scope: "panel",
    }
  }
  return { ...issue, scope: "dashboard" }
}

export function parsePanelJson(
  text: string,
  spec: Dashboard,
  panelId: string,
  validate: SpecValidator
): ParsedPanel {
  let value: unknown
  try {
    value = JSON.parse(text)
  } catch {
    const problem = jsonSyntaxError(text)
    return {
      ok: false,
      issues: [
        problem === null
          ? { path: "", message: "This is not valid JSON.", scope: "panel" }
          : {
              path: "",
              message: `${problem.message} (column ${problem.column})`,
              scope: "panel",
              line: problem.line,
            },
      ],
    }
  }
  if (!isRecord(value)) {
    return {
      ok: false,
      issues: [
        {
          path: "",
          message: "The panel must be a JSON object.",
          scope: "panel",
        },
      ],
    }
  }
  if (value.id !== panelId) {
    return {
      ok: false,
      issues: [
        {
          path: "/id",
          message: `The panel id must stay "${panelId}".`,
          scope: "panel",
        },
      ],
    }
  }
  const entry = findPanel(spec, panelId)
  const placed = entry && withPanelJson(spec, entry.pointer, value)
  if (!entry || !placed) {
    return {
      ok: false,
      issues: [{ path: "", message: missingPanelMessage, scope: "dashboard" }],
    }
  }
  const crossing = typeIssue(value, entry.panel)
  if (crossing) return { ok: false, issues: [crossing] }

  const result = validate(placed)
  if (result.valid) {
    const panel = findPanel(result.spec, panelId)?.panel
    if (panel !== undefined && isEditablePanel(panel))
      return { ok: true, panel }
    return {
      ok: false,
      issues: [{ path: "", message: missingPanelMessage, scope: "dashboard" }],
    }
  }
  return {
    ok: false,
    issues: result.issues.map((issue) => scopedIssue(entry.pointer, issue)),
  }
}
