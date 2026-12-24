import { baseOf, routerPath } from "@/lib/workspace-base"

const urlPattern = /https?:\/\/[^\s<>()[\]]+/g
const codePattern = /```[\s\S]*?```|`[^`\n]*`/g
const idPattern =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
const mostCards = 3

function parsed(raw: string): URL | null {
  try {
    return new URL(raw)
  } catch {
    return null
  }
}

export type ThreadLink = { id: string; path: string }

export function threadLinksIn(
  body: string,
  origin: string,
  workspaceBase: string
): ThreadLink[] {
  const links = new Map<string, ThreadLink>()
  for (const [raw] of body.replace(codePattern, " ").matchAll(urlPattern)) {
    const url = parsed(raw.replace(/[.,;:!?]+$/, ""))
    if (url === null || url.origin !== origin) continue
    if (url.pathname.startsWith("//")) continue
    if (baseOf(url.pathname) !== workspaceBase) continue
    const id = url.searchParams.get("thread")
    if (id !== null && idPattern.test(id)) {
      links.set(id.toLowerCase(), {
        id: id.toLowerCase(),
        path: routerPath(url.href, workspaceBase),
      })
    }
    if (links.size === mostCards) break
  }
  return [...links.values()]
}
