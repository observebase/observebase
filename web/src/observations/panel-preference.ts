const hiddenKey = "observebase-observation-panel-hidden"

export function panelHiddenByChoice(): boolean {
  try {
    return localStorage.getItem(hiddenKey) === "1"
  } catch {
    return false
  }
}

export function rememberPanelHidden(hidden: boolean) {
  try {
    if (hidden) localStorage.setItem(hiddenKey, "1")
    else localStorage.removeItem(hiddenKey)
  } catch {
    return
  }
}
