export function titleCutCrumb(start: EventTarget, nav: HTMLElement) {
  let element = start instanceof HTMLElement ? start : null
  while (element !== null && element !== nav) {
    if (element.scrollWidth > element.clientWidth) {
      if (!element.hasAttribute("title") && element.textContent) {
        element.title = element.textContent
      }
      return
    }
    element = element.parentElement
  }
}
