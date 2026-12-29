export const traceLineAttribute = "data-trace-line"

export function traceLineOf(id: string): HTMLElement | null {
  return document.querySelector<HTMLElement>(
    `[${traceLineAttribute}="${CSS.escape(id)}"]`
  )
}

export function goToTraceLine(id: string): void {
  requestAnimationFrame(() => {
    const line = traceLineOf(id)
    line?.scrollIntoView({ block: "center" })
    line?.focus({ preventScroll: true })
  })
}
