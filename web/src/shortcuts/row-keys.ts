export function rowStep(event: KeyboardEvent): 1 | -1 | 0 {
  if (event.ctrlKey || event.metaKey || event.altKey) return 0
  return event.key === "j" ? 1 : event.key === "k" ? -1 : 0
}

export function pageHasFocus(target: EventTarget | null): boolean {
  return (
    target === document.body ||
    (target instanceof Element && target.matches("main, main h1"))
  )
}
