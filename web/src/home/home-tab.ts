export type HomeRouteSearch = { tab?: "observe" }

export function homeSearch(tab: unknown): HomeRouteSearch {
  return tab === "observe" ? { tab } : {}
}

export function homeRedirect(searchStr: string): string | null {
  const params = new URLSearchParams(searchStr)
  if (![...params.keys()].every((key) => key === "tab")) {
    return `/ask${searchStr}`
  }
  return params.get("tab") === "import" ? "/import" : null
}
