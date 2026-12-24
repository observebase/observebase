const prefix = "/w/"
const slugPattern = /^[a-z0-9]+(-[a-z0-9]+)*$/
const maxSlugLength = 63

export function baseOf(pathname: string): string {
  if (!pathname.startsWith(prefix)) return ""
  const slug = pathname.slice(prefix.length).split("/", 1)[0] ?? ""
  return slug.length <= maxSlugLength && slugPattern.test(slug)
    ? prefix + slug
    : ""
}

export function apiBaseOf(workspaceBase: string): string {
  return `${workspaceBase}/api/v1`
}

export function slugOf(workspaceBase: string): string | null {
  return workspaceBase === "" ? null : workspaceBase.slice(prefix.length)
}

export const base = baseOf(location.pathname)

const slug = base.slice(prefix.length)

export const apiBase = apiBaseOf(base)

export function workspaceKey(name: string, workspaceSlug = slug): string {
  return workspaceSlug === "" ? name : `${name}:${workspaceSlug}`
}

export function appPath(path: string, workspaceBase = base): string {
  return baseOf(path) === "" ? workspaceBase + path : path
}

export function appUrl(path: string): string {
  return location.origin + appPath(path)
}

export function leavesBase(path: string, workspaceBase = base): boolean {
  const target = baseOf(path)
  return target !== "" && target !== workspaceBase
}

function rootRelative(href: string): boolean {
  return (
    href.startsWith("/") && !href.startsWith("//") && !href.startsWith("/\\")
  )
}

export function inWorkspace(href: string, workspaceBase = base): string {
  if (!rootRelative(href) || baseOf(href) !== "") return href
  return workspaceBase + href
}

export function routerPath(address: string, workspaceBase = base): string {
  const url = new URL(address, location.origin)
  const path = url.pathname + url.search
  if (workspaceBase === "" || baseOf(url.pathname) !== workspaceBase) {
    return path
  }
  return path.slice(workspaceBase.length) || "/"
}
