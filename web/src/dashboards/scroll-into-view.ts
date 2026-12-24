export function scrollBehavior(): ScrollBehavior {
  return window.matchMedia("(prefers-reduced-motion: reduce)").matches
    ? "auto"
    : "smooth"
}

export function scrollPaneIntoView(id: string) {
  requestAnimationFrame(() =>
    document
      .getElementById(id)
      ?.scrollIntoView({ block: "nearest", behavior: scrollBehavior() })
  )
}

export function scrollPanelIntoView(
  id: string,
  behavior: ScrollBehavior = "auto"
) {
  document
    .querySelector(`[data-panel-id="${CSS.escape(id)}"]`)
    ?.scrollIntoView({ block: "nearest", behavior })
}
