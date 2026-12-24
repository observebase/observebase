function firstById(
  root: Element,
  selector: string,
  attribute: string
): Map<string, Element> {
  const found = new Map<string, Element>()
  for (const element of root.querySelectorAll(selector)) {
    const id = element.getAttribute(attribute)
    if (id !== null && !found.has(id)) found.set(id, element)
  }
  return found
}

export function drawnColumns(root: Element): Map<string, Element> {
  return firstById(root, "[role=columnheader][col-id]", "col-id")
}

export function drawnRows(root: Element): Map<string, Element> {
  return firstById(root, "[role=row][row-id]", "row-id")
}

const rowSelector = ".ag-row"
const sizedCellSelector = ".ag-cell-auto-height"
const cellContentSelector = ".ag-cell-value > *"

export function sizedElements(root: Element): NodeListOf<Element> {
  return root.querySelectorAll(
    `${rowSelector}, ${sizedCellSelector}, ${sizedCellSelector} ${cellContentSelector}`
  )
}

export function rowsMeasured(root: Element): boolean {
  const rows = root.querySelectorAll<HTMLElement>(rowSelector)
  if (rows.length === 0) return false
  for (const row of rows) {
    for (const cell of row.querySelectorAll<HTMLElement>(sizedCellSelector)) {
      const content = cell.querySelector<HTMLElement>(cellContentSelector)
      if (content === null) return false
      const tallest = Math.max(cell.offsetHeight, content.offsetHeight)
      if (tallest > row.offsetHeight) return false
    }
  }
  return true
}
