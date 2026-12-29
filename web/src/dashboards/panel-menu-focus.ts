let focusAfterClose: "composer" | "none" | null = null

const userInput = ["pointerdown", "keydown"] as const

export function returnFocusToComposerUntilInput() {
  focusAfterClose = "composer"
  function stop() {
    if (focusAfterClose === "composer") focusAfterClose = null
    for (const type of userInput) document.removeEventListener(type, stop, true)
  }
  for (const type of userInput) document.addEventListener(type, stop, true)
}

export function leaveFocusToOpenedView() {
  focusAfterClose = "none"
}

export function takeFocusAfterClose() {
  const next = focusAfterClose
  focusAfterClose = null
  return next
}
