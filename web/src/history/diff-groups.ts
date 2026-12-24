export type DiffChange = {
  op: "add" | "remove" | "replace" | "reorder"
  path: string
  from?: unknown
  to?: unknown
}

type MovedPanel = {
  from: string
  to: string
  label: "Moved" | "Moved and changed"
}

export type GroupedChange = {
  op: DiffChange["op"]
  field: string
  from?: unknown
  to?: unknown
  inWords?: true
  moved?: MovedPanel
}

export type DiffGroup = {
  key: string
  kind: "dashboard" | "panel" | "variable"
  label: string
  changes: GroupedChange[]
}

export type TitleMaps = {
  from: Map<string, string>
  to: Map<string, string>
}

function unescapePointer(token: string): string {
  return token.replaceAll("~1", "/").replaceAll("~0", "~")
}

function pointerTokens(path: string): string[] {
  return path.split("/").slice(1).map(unescapePointer)
}

function innermostPanel(
  tokens: string[]
): { id: string; rest: string[] } | undefined {
  let i = 0
  let id: string | undefined
  while (tokens[i] === "panels" && tokens[i + 1] !== undefined) {
    id = tokens[i + 1]
    i += 2
  }
  return id === undefined ? undefined : { id, rest: tokens.slice(i) }
}

const reorderLabels: Record<string, string> = {
  panels: "panel order",
  queries: "query order",
  overrides: "override order",
}

function overrideField(rest: string[]): string | undefined {
  const [area, override] = rest
  const separator = override?.indexOf(":") ?? -1
  if (area !== "overrides" || override === undefined || separator < 0)
    return undefined
  const kind = override.slice(0, separator)
  const value = JSON.stringify(override.slice(separator + 1))
  const field = rest.slice(2).join(".")
  return `override ${kind} ${value}${field === "" ? "" : ` > ${field}`}`
}

function panelField(op: DiffChange["op"], rest: string[]): string {
  const [only] = rest
  const reorder =
    op === "reorder" &&
    rest.length === 1 &&
    only !== undefined &&
    Object.hasOwn(reorderLabels, only)
      ? reorderLabels[only]
      : undefined
  if (reorder !== undefined) return reorder
  return overrideField(rest) ?? rest.join(".")
}

function collectTitles(panels: unknown, titles: Map<string, string>) {
  if (!Array.isArray(panels)) return
  const list: unknown[] = panels
  for (const panel of list) {
    if (typeof panel !== "object" || panel === null) continue
    const id = "id" in panel ? panel.id : undefined
    const title = "title" in panel ? panel.title : undefined
    if (typeof id === "string") {
      titles.set(id, typeof title === "string" ? title : id)
    }
    collectTitles("panels" in panel ? panel.panels : undefined, titles)
  }
}

export function panelTitles(spec: unknown): Map<string, string> {
  const titles = new Map<string, string>()
  if (typeof spec !== "object" || spec === null) return titles
  collectTitles("panels" in spec ? spec.panels : undefined, titles)
  return titles
}

type GridPart = "x" | "y" | "w" | "h"

type Layout = {
  from: Partial<Record<GridPart, number>>
  to: Partial<Record<GridPart, number>>
  touched: Set<GridPart>
  change: GroupedChange
}

const gridParts: readonly GridPart[] = ["x", "y", "w", "h"]

function isGridPart(value: string | undefined): value is GridPart {
  return gridParts.some((part) => part === value)
}

function gridValues(
  value: unknown,
  part: string | undefined
): Partial<Record<GridPart, number>> {
  if (part !== undefined) {
    return isGridPart(part) && typeof value === "number"
      ? { [part]: value }
      : {}
  }
  if (typeof value !== "object" || value === null) return {}
  const entries: [string, unknown][] = Object.entries(value)
  return Object.fromEntries(
    entries.filter(
      (entry): entry is [GridPart, number] =>
        isGridPart(entry[0]) && typeof entry[1] === "number"
    )
  )
}

function recordLayout(
  layout: Layout,
  part: string | undefined,
  change: DiffChange
) {
  for (const touched of part === undefined ? gridParts : [part]) {
    if (isGridPart(touched)) layout.touched.add(touched)
  }
  Object.assign(layout.from, gridValues(change.from, part))
  Object.assign(layout.to, gridValues(change.to, part))
}

function gridText(values: Partial<Record<GridPart, number>>): string {
  const { x, y, w, h } = values
  return [
    x === undefined ? null : `column ${x + 1}`,
    y === undefined ? null : `row ${y + 1}`,
    w === undefined ? null : `${w} ${w === 1 ? "column" : "columns"} wide`,
    h === undefined ? null : `${h} ${h === 1 ? "row" : "rows"} high`,
  ]
    .filter((part) => part !== null)
    .join(", ")
    .replace(/^./, (first) => first.toUpperCase())
}

function describeLayout(layout: Layout) {
  const changed = gridParts.filter(
    (part) =>
      layout.touched.has(part) &&
      (layout.from[part] !== layout.to[part] || layout.from[part] === undefined)
  )
  const moved = changed.some((part) => part === "x" || part === "y")
  const resized = changed.some((part) => part === "w" || part === "h")
  const pick = (values: Layout["from"]) =>
    Object.fromEntries(changed.map((part) => [part, values[part]]))
  layout.change.field =
    moved && resized ? "position and size" : moved ? "position" : "size"
  layout.change.from = gridText(pick(layout.from))
  layout.change.to = gridText(pick(layout.to))
}

function narrowScreens(value: unknown): string {
  return value === false
    ? "Keeps its size"
    : "Widens to fit when it is too narrow"
}

function responsiveChange(change: DiffChange): GroupedChange {
  return {
    op: "replace",
    field: "on narrow screens",
    from: narrowScreens(change.from),
    to: narrowScreens(change.to),
    inWords: true,
  }
}

type Placed = { rowId: string | null; value: unknown }

function childPanels(value: unknown): unknown[] {
  if (typeof value !== "object" || value === null || !("panels" in value)) {
    return []
  }
  const panels: unknown = value.panels
  return Array.isArray(panels) ? panels : []
}

function panelId(value: unknown): string | undefined {
  if (typeof value !== "object" || value === null || !("id" in value)) {
    return undefined
  }
  return typeof value.id === "string" ? value.id : undefined
}

function placeWholePanels(
  changes: DiffChange[],
  op: "add" | "remove"
): Map<string, Placed> {
  const placed = new Map<string, Placed>()
  for (const change of changes) {
    if (change.op !== op) continue
    const tokens = pointerTokens(change.path)
    const panel = innermostPanel(tokens)
    if (panel === undefined || panel.rest.length !== 0) continue
    const value = op === "add" ? change.to : change.from
    placed.set(panel.id, { rowId: tokens.at(-3) ?? null, value })
    for (const child of childPanels(value)) {
      const id = panelId(child)
      if (id !== undefined) placed.set(id, { rowId: panel.id, value: child })
    }
  }
  return placed
}

function withoutPosition(value: unknown): string {
  if (typeof value !== "object" || value === null) return JSON.stringify(value)
  return JSON.stringify(
    Object.entries(value).filter(([key]) => key !== "gridPos")
  )
}

function rowText(rowId: string | null, titles: Map<string, string>): string {
  return rowId === null ? "No row" : `Row "${titles.get(rowId) ?? rowId}"`
}

function movedPanels(
  changes: DiffChange[],
  titles: TitleMaps
): Map<string, GroupedChange> {
  const removed = placeWholePanels(changes, "remove")
  const added = placeWholePanels(changes, "add")
  const moved = new Map<string, GroupedChange>()
  for (const [id, before] of removed) {
    const after = added.get(id)
    if (after === undefined) continue
    moved.set(id, {
      op: "replace",
      field: "",
      from: before.value,
      to: after.value,
      moved: {
        from: rowText(before.rowId, titles.from),
        to: rowText(after.rowId, titles.to),
        label:
          withoutPosition(before.value) === withoutPosition(after.value)
            ? "Moved"
            : "Moved and changed",
      },
    })
  }
  return moved
}

export function groupChanges(
  changes: DiffChange[],
  titles: TitleMaps
): DiffGroup[] {
  const dashboard: DiffGroup = {
    key: "dashboard",
    kind: "dashboard",
    label: "Dashboard settings",
    changes: [],
  }
  const panels = new Map<string, DiffGroup>()
  const variables = new Map<string, DiffGroup>()
  const layouts = new Map<DiffGroup, Layout>()
  const moved = movedPanels(changes, titles)

  function panelGroup(id: string): DiffGroup {
    let group = panels.get(id)
    if (!group) {
      const title = titles.to.get(id) ?? titles.from.get(id) ?? id
      group = {
        key: `panel:${id}`,
        kind: "panel",
        label: `Panel "${title}"`,
        changes: [],
      }
      panels.set(id, group)
    }
    return group
  }

  for (const change of changes) {
    const { op, path } = change
    const payload = { from: change.from, to: change.to }
    const tokens = pointerTokens(path)
    const [head, name, ...rest] = tokens
    const panel = innermostPanel(tokens)

    if (path === "") {
      dashboard.changes.push({ op, field: "whole dashboard", ...payload })
    } else if (op === "reorder" && tokens.length === 1 && head === "panels") {
      dashboard.changes.push({ op, field: "panel order", ...payload })
    } else if (
      op === "reorder" &&
      tokens.length === 1 &&
      head === "variables"
    ) {
      dashboard.changes.push({ op, field: "variable order", ...payload })
    } else if (panel !== undefined) {
      const move = moved.get(panel.id)
      if (move !== undefined && panel.rest.length === 0) {
        const group = panelGroup(panel.id)
        if (!group.changes.includes(move)) group.changes.push(move)
        continue
      }
      const group = panelGroup(panel.id)
      const [area, part] = panel.rest
      if (area === "gridPos" && panel.rest.length <= 2) {
        let layout = layouts.get(group)
        if (!layout) {
          layout = {
            from: {},
            to: {},
            touched: new Set(),
            change: { op: "replace", field: "", inWords: true },
          }
          layouts.set(group, layout)
          group.changes.push(layout.change)
        }
        recordLayout(layout, part, change)
      } else if (area === "responsive" && panel.rest.length === 1) {
        group.changes.push(responsiveChange(change))
      } else {
        group.changes.push({
          op,
          field: panelField(op, panel.rest),
          ...payload,
        })
      }
    } else if (head === "variables" && name !== undefined) {
      let group = variables.get(name)
      if (!group) {
        group = {
          key: `variable:${name}`,
          kind: "variable",
          label: `Variable "${name}"`,
          changes: [],
        }
        variables.set(name, group)
      }
      group.changes.push({ op, field: rest.join("."), ...payload })
    } else {
      dashboard.changes.push({ op, field: tokens.join("."), ...payload })
    }
  }

  for (const layout of layouts.values()) describeLayout(layout)

  const inToOrder = [...titles.to.keys()].flatMap((id) => panels.get(id) ?? [])
  const removed = [...panels.entries()]
    .filter(([id]) => !titles.to.has(id))
    .map(([, group]) => group)

  return [
    ...(dashboard.changes.length > 0 ? [dashboard] : []),
    ...inToOrder,
    ...removed,
    ...variables.values(),
  ]
}
